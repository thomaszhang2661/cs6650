#!/usr/bin/env python3
"""Experiment 3: collect the AWS side of a load test, per minute, into CSVs.

Three modes (the third also serves Experiment 1 on AWS):

  watch   poll the ECS services every 15 s while Locust runs (the cluster has no
          Container Insights, so there is no task-count metric to read afterwards)
            python collect_metrics.py watch --out results/step_tasks.csv
  pull    after the run, read CloudWatch for [start, end] at 1-minute resolution
            python collect_metrics.py pull --start 2026-11-01T07:00 --end 2026-11-01T07:35 \
                --out results/step_metrics.csv
  rounds  per download, missing chunks before each RETY round (from the gateway log)
            python collect_metrics.py rounds --start ... --end ... --out ../experiment1/results/aws_rounds.csv

`pull` writes one row per minute with:
  alb_requests, alb_requests_per_target   what the gateway auto scaler sees
  alb_5xx                                 503/504 the gateways returned
  gateway_cpu_avg, backend_cpu_avg/max    what the backend auto scaler sees
  nlb_new_udp_flows, nlb_udp_bytes        what the NLB can see (no request count)
  overloaded, retys_handled, opens_handled  counted from the backend log
and saves the auto scaling activities (when desired counts changed, and why) next to it.

Needs boto3 and AWS credentials for the region the stack runs in (default us-west-2).
"""
import argparse
import csv
import datetime as dt
import time

import boto3

CLUSTER, SERVICES = "file-transfer", ("gateway", "backend")
BACKEND_LOG = "/ecs/file-transfer-backend"
LOG_COUNTS = {  # column -> substring of the backend's DEBUG line
    "overloaded": "Overloaded: dropped incoming",
    "retys_handled": "Processing RETY",
    "opens_handled": "Processing OPEN",
}


def utc(text):
    return dt.datetime.fromisoformat(text).replace(tzinfo=dt.timezone.utc)


def lb_dimension(elbv2, name):
    """'app/name/id' style suffix of a load balancer ARN, as CloudWatch wants it."""
    arn = elbv2.describe_load_balancers(Names=[name])["LoadBalancers"][0]["LoadBalancerArn"]
    return arn.split(":loadbalancer/")[1]


def tg_dimension(elbv2, name):
    arn = elbv2.describe_target_groups(Names=[name])["TargetGroups"][0]["TargetGroupArn"]
    return arn.split(":")[-1]


def watch(args):
    ecs = boto3.client("ecs", region_name=args.region)
    with open(args.out, "a", newline="") as f:
        out = csv.writer(f)
        if f.tell() == 0:
            out.writerow(["utc", "service", "desired", "running", "pending"])
        print(f"polling every {args.every}s, Ctrl-C to stop")
        try:
            while True:
                now = dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S")
                for s in ecs.describe_services(cluster=CLUSTER, services=list(SERVICES))["services"]:
                    out.writerow([now, s["serviceName"], s["desiredCount"], s["runningCount"], s["pendingCount"]])
                f.flush()
                time.sleep(args.every)
        except KeyboardInterrupt:
            pass


def metric_queries(alb, gw_tg, nlb, be_tg):
    def q(qid, ns, metric, dims, stat):
        return {"Id": qid, "ReturnData": True, "MetricStat": {
            "Metric": {"Namespace": ns, "MetricName": metric,
                       "Dimensions": [{"Name": k, "Value": v} for k, v in dims.items()]},
            "Period": 60, "Stat": stat}}

    ecs_dims = lambda svc: {"ClusterName": CLUSTER, "ServiceName": svc}
    return [
        q("alb_requests", "AWS/ApplicationELB", "RequestCount", {"LoadBalancer": alb}, "Sum"),
        q("alb_requests_per_target", "AWS/ApplicationELB", "RequestCountPerTarget",
          {"TargetGroup": gw_tg, "LoadBalancer": alb}, "Sum"),
        q("alb_5xx", "AWS/ApplicationELB", "HTTPCode_Target_5XX_Count", {"LoadBalancer": alb}, "Sum"),
        q("gateway_cpu_avg", "AWS/ECS", "CPUUtilization", ecs_dims("gateway"), "Average"),
        q("backend_cpu_avg", "AWS/ECS", "CPUUtilization", ecs_dims("backend"), "Average"),
        q("backend_cpu_max", "AWS/ECS", "CPUUtilization", ecs_dims("backend"), "Maximum"),
        q("nlb_new_udp_flows", "AWS/NetworkELB", "NewFlowCount_UDP", {"LoadBalancer": nlb}, "Sum"),
        q("nlb_udp_bytes", "AWS/NetworkELB", "ProcessedBytes_UDP", {"LoadBalancer": nlb}, "Sum"),
    ]


def log_counts(logs, start, end):
    """Backend log lines per minute for each LOG_COUNTS pattern, via Logs Insights."""
    fields = ", ".join(f"sum(strcontains(@message, '{pat}')) as {col}" for col, pat in LOG_COUNTS.items())
    query = f"stats {fields} by bin(1m) as minute"
    qid = logs.start_query(logGroupName=BACKEND_LOG, startTime=int(start.timestamp()),
                           endTime=int(end.timestamp()), queryString=query, limit=10000)["queryId"]
    while True:
        res = logs.get_query_results(queryId=qid)
        if res["status"] in ("Complete", "Failed", "Cancelled", "Timeout"):
            break
        time.sleep(1)
    if res["status"] != "Complete":
        raise RuntimeError(f"Logs Insights query {res['status']}")
    out = {}
    for row in res["results"]:
        cells = {c["field"]: c["value"] for c in row}
        minute = utc(cells["minute"][:16].replace(" ", "T"))
        out[minute] = {col: int(float(cells.get(col, 0))) for col in LOG_COUNTS}
    return out


def pull(args):
    start, end = utc(args.start), utc(args.end)
    elbv2 = boto3.client("elbv2", region_name=args.region)
    cw = boto3.client("cloudwatch", region_name=args.region)
    queries = metric_queries(lb_dimension(elbv2, "file-transfer-gateway"), tg_dimension(elbv2, "file-transfer-gateway"),
                             lb_dimension(elbv2, "file-transfer-backend"), tg_dimension(elbv2, "file-transfer-backend"))
    rows = {}
    for page in cw.get_paginator("get_metric_data").paginate(
            MetricDataQueries=queries, StartTime=start, EndTime=end, ScanBy="TimestampAscending"):
        for r in page["MetricDataResults"]:
            for ts, value in zip(r["Timestamps"], r["Values"]):
                rows.setdefault(ts.astimezone(dt.timezone.utc), {})[r["Id"]] = round(value, 2)
    for minute, counts in log_counts(boto3.client("logs", region_name=args.region), start, end).items():
        rows.setdefault(minute, {}).update(counts)

    cols = [q["Id"] for q in queries] + list(LOG_COUNTS)
    with open(args.out, "w", newline="") as f:
        out = csv.writer(f)
        out.writerow(["utc"] + cols)
        for ts in sorted(rows):
            out.writerow([ts.strftime("%Y-%m-%dT%H:%M")] + [rows[ts].get(c, "") for c in cols])
    print(f"{len(rows)} minutes -> {args.out}")

    aas = boto3.client("application-autoscaling", region_name=args.region)
    acts = aas.describe_scaling_activities(ServiceNamespace="ecs")["ScalingActivities"]
    path = args.out.replace(".csv", "_scaling.csv")
    with open(path, "w", newline="") as f:
        out = csv.writer(f)
        out.writerow(["utc", "service", "status", "description", "cause"])
        for a in sorted(acts, key=lambda a: a["StartTime"]):
            if start <= a["StartTime"] <= end:
                out.writerow([a["StartTime"].astimezone(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S"),
                              a["ResourceId"].split("/")[-1], a["StatusCode"], a["Description"], a["Cause"]])
    print(f"scaling activities -> {path}")


def rounds(args):
    """Per download: missing chunks before each RETY round, from the gateway log.

    The gateway's client logs "Missing chunks [...], retrying" per round and gin logs one line
    per request when it ends; with one download at a time per gateway task (Experiment 1 on
    AWS) the lines between two gin lines of the same log stream belong to one download.
    """
    logs = boto3.client("logs", region_name=args.region)
    start, end = utc(args.start), utc(args.end)
    pending, rows = {}, []
    for page in logs.get_paginator("filter_log_events").paginate(
            logGroupName="/ecs/file-transfer-gateway", startTime=int(start.timestamp() * 1000),
            endTime=int(end.timestamp() * 1000)):
        for e in page["events"]:
            msg, stream = e["message"], e["logStreamName"]
            if msg.startswith("Missing chunks ["):
                pending.setdefault(stream, []).append(len(msg[len("Missing chunks ["):msg.index("]")].split()))
            elif "[GIN]" in msg and "/files?name=" in msg:
                parts = [p.strip() for p in msg.split("|")]
                rows.append([dt.datetime.fromtimestamp(e["timestamp"] / 1000, dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S"),
                             msg.split("name=")[1].split('"')[0], parts[1], parts[2],
                             " ".join(map(str, pending.pop(stream, [])))])
    with open(args.out, "w", newline="") as f:
        out = csv.writer(f)
        out.writerow(["utc_end", "file", "status", "latency", "missing_per_round"])
        out.writerows(sorted(rows))
    print(f"{len(rows)} downloads -> {args.out}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--region", default="us-west-2")
    sub = ap.add_subparsers(dest="mode", required=True)
    r = sub.add_parser("rounds")
    r.add_argument("--start", required=True)
    r.add_argument("--end", required=True)
    r.add_argument("--out", required=True)
    w = sub.add_parser("watch")
    w.add_argument("--out", required=True)
    w.add_argument("--every", type=int, default=15)
    p = sub.add_parser("pull")
    p.add_argument("--start", required=True, help="UTC, e.g. 2026-11-01T07:00")
    p.add_argument("--end", required=True)
    p.add_argument("--out", required=True)
    args = ap.parse_args()
    {"watch": watch, "pull": pull, "rounds": rounds}[args.mode](args)


if __name__ == "__main__":
    main()
