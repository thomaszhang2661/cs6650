#!/usr/bin/env python3
"""Collect the AWS side of one async run: processor progress and resource use.

SQS's ApproximateNumberOfMessages jumps around under load (readings of 286 and
2,858 five seconds apart), so the backlog is computed exactly instead:

  backlog(t) = orders accepted by t (Locust's per-request log, status 202)
             - orders completed by t (the processor's "processor stats" log line,
               written every 10 s with a running total)

Writes results/<label>_progress.csv (one row per 10 s) and
results/<label>_resources.csv (processor CPU / memory per minute, Container Insights).

  python collect_run.py --label w5 --requests results/async_w5_requests.csv \
      --start 2026-11-08T06:38 --end 2026-11-08T07:15

Needs boto3 and AWS credentials for the stack's region (default us-west-2).
"""
import argparse
import csv
import datetime as dt
import json

import boto3

LOG_GROUP = "/ecs/order-service"
CLUSTER, SERVICE = "order-service-cluster", "order-processor"


def utc(text):
    return dt.datetime.fromisoformat(text).replace(tzinfo=dt.timezone.utc)


def processor_stats(logs, start, end):
    rows = []
    for page in logs.get_paginator("filter_log_events").paginate(
            logGroupName=LOG_GROUP, logStreamNamePrefix=SERVICE, filterPattern='"processor stats"',
            startTime=int(start.timestamp() * 1000), endTime=int(end.timestamp() * 1000)):
        for e in page["events"]:
            m = json.loads(e["message"])
            rows.append((e["timestamp"] / 1000, e["logStreamName"], m["workers"], m["busy"], m["completed"]))
    return sorted(rows)


def resources(cw, start, end):
    def q(qid, metric, stat):
        return {"Id": qid, "ReturnData": True, "MetricStat": {"Period": 60, "Stat": stat, "Metric": {
            "Namespace": "ECS/ContainerInsights", "MetricName": metric,
            "Dimensions": [{"Name": "ClusterName", "Value": CLUSTER}, {"Name": "ServiceName", "Value": SERVICE}]}}}

    out = {}
    for page in cw.get_paginator("get_metric_data").paginate(
            MetricDataQueries=[q("cpu_units", "CpuUtilized", "Maximum"), q("cpu_reserved", "CpuReserved", "Maximum"),
                               q("memory_mib", "MemoryUtilized", "Maximum"), q("memory_reserved", "MemoryReserved", "Maximum")],
            StartTime=start, EndTime=end, ScanBy="TimestampAscending"):
        for r in page["MetricDataResults"]:
            for ts, v in zip(r["Timestamps"], r["Values"]):
                out.setdefault(ts.astimezone(dt.timezone.utc), {})[r["Id"]] = round(v, 1)
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--label", required=True, help="e.g. w5; names the output files")
    ap.add_argument("--requests", required=True, help="Locust per-request CSV of this run")
    ap.add_argument("--start", required=True, help="UTC, a little before the load started")
    ap.add_argument("--end", required=True, help="UTC, after the queue was empty")
    ap.add_argument("--region", default="us-west-2")
    args = ap.parse_args()
    start, end = utc(args.start), utc(args.end)

    with open(args.requests) as f:
        accepted = sorted(float(r["epoch_s"]) for r in csv.DictReader(f) if r["status"] == "202")
    stats = processor_stats(boto3.client("logs", region_name=args.region), start, end)
    if not stats:
        raise SystemExit("no processor stats lines in that window")
    # The running total restarts with each task, so use the stream (task) that
    # logged the most lines while the load was running, and count from there.
    during = [s[1] for s in stats if accepted[0] <= s[0] <= accepted[-1]]
    stream = max(set(during), key=during.count) if during else stats[-1][1]
    stats = [s for s in stats if s[1] == stream]
    base = max((s[4] for s in stats if s[0] <= accepted[0]), default=stats[0][4])

    with open(f"results/{args.label}_progress.csv", "w", newline="") as f:
        out = csv.writer(f)
        out.writerow(["utc", "seconds_since_load", "workers", "busy", "accepted", "completed", "backlog"])
        for t, _, workers, busy, done in stats:
            acc = sum(1 for a in accepted if a <= t)
            comp = max(done - base, 0)
            out.writerow([dt.datetime.fromtimestamp(t, dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S"),
                          round(t - accepted[0]), workers, busy, acc, comp, max(acc - comp, 0)])

    res = resources(boto3.client("cloudwatch", region_name=args.region), start, end)
    with open(f"results/{args.label}_resources.csv", "w", newline="") as f:
        out = csv.writer(f)
        cols = ["cpu_units", "cpu_reserved", "memory_mib", "memory_reserved"]
        out.writerow(["utc"] + cols)
        for ts in sorted(res):
            out.writerow([ts.strftime("%Y-%m-%dT%H:%M")] + [res[ts].get(c, "") for c in cols])
    print(f"{len(stats)} progress rows, {len(res)} resource rows -> results/{args.label}_*.csv")


if __name__ == "__main__":
    main()
