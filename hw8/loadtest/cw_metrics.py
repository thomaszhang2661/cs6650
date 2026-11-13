#!/usr/bin/env python3
"""Pull the database-side CloudWatch metrics for a test window into a CSV.

  python cw_metrics.py --start 2026-11-13T07:00 --end 2026-11-13T07:30 --out results/cloudwatch.csv

One row per minute (UTC):
  RDS        CPUUtilization, DatabaseConnections (max), Read/WriteIOPS, Read/WriteLatency (ms)
  DynamoDB   SuccessfulRequestLatency (ms) for GetItem/PutItem/UpdateItem,
             ConsumedRead/WriteCapacityUnits, ThrottledRequests, UserErrors
  ECS        CPUUtilization of cart-mysql and cart-dynamodb
  ALB        TargetResponseTime (ms) per target group

Needs boto3 and AWS credentials (default region us-west-2). Names match the
Terraform defaults (prefix "cart").
"""
import argparse
import csv
import datetime as dt

import boto3


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--start", required=True)
    ap.add_argument("--end", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--region", default="us-west-2")
    ap.add_argument("--rds", default="cart-mysql")
    ap.add_argument("--table", default="shopping-carts")
    ap.add_argument("--cluster", default="cart-cluster")
    args = ap.parse_args()
    utc = lambda s: dt.datetime.fromisoformat(s).replace(tzinfo=dt.timezone.utc)
    start, end = utc(args.start), utc(args.end)

    elbv2 = boto3.client("elbv2", region_name=args.region)
    try:  # the ALB columns need the live ALB (its ARN is in the metric dimensions)
        alb = elbv2.describe_load_balancers(Names=["cart-alb"])["LoadBalancers"][0]["LoadBalancerArn"].split(":loadbalancer/")[1]
        tgs = {k: elbv2.describe_target_groups(Names=[f"cart-{k}"])["TargetGroups"][0]["TargetGroupArn"].split(":")[-1]
               for k in ("mysql", "dynamodb", "memory")}
    except elbv2.exceptions.LoadBalancerNotFoundException:
        alb, tgs = None, {}
        print("ALB not found (destroyed?): skipping the ALB columns")

    queries = []

    def q(qid, ns, metric, dims, stat, scale=1.0):
        queries.append((qid, scale, {"Id": qid, "ReturnData": True, "MetricStat": {
            "Metric": {"Namespace": ns, "MetricName": metric, "Dimensions": [{"Name": k, "Value": v} for k, v in dims.items()]},
            "Period": 60, "Stat": stat}}))

    rds = {"DBInstanceIdentifier": args.rds}
    q("rds_cpu", "AWS/RDS", "CPUUtilization", rds, "Maximum")
    q("rds_connections", "AWS/RDS", "DatabaseConnections", rds, "Maximum")
    q("rds_read_iops", "AWS/RDS", "ReadIOPS", rds, "Average")
    q("rds_write_iops", "AWS/RDS", "WriteIOPS", rds, "Average")
    q("rds_read_latency_ms", "AWS/RDS", "ReadLatency", rds, "Average", 1000)
    q("rds_write_latency_ms", "AWS/RDS", "WriteLatency", rds, "Average", 1000)
    q("rds_cpu_credit_balance", "AWS/RDS", "CPUCreditBalance", rds, "Minimum")
    for op in ("GetItem", "PutItem", "UpdateItem"):
        q(f"ddb_{op.lower()}_ms", "AWS/DynamoDB", "SuccessfulRequestLatency", {"TableName": args.table, "Operation": op}, "Average")
    q("ddb_read_cu", "AWS/DynamoDB", "ConsumedReadCapacityUnits", {"TableName": args.table}, "Sum")
    q("ddb_write_cu", "AWS/DynamoDB", "ConsumedWriteCapacityUnits", {"TableName": args.table}, "Sum")
    q("ddb_gsi_write_cu", "AWS/DynamoDB", "ConsumedWriteCapacityUnits",
      {"TableName": args.table, "GlobalSecondaryIndexName": "customer-index"}, "Sum")
    q("ddb_throttled", "AWS/DynamoDB", "ThrottledRequests", {"TableName": args.table, "Operation": "UpdateItem"}, "Sum")
    q("ddb_user_errors", "AWS/DynamoDB", "UserErrors", {}, "Sum")
    for svc in ("mysql", "dynamodb", "memory"):
        q(f"ecs_{svc}_cpu", "AWS/ECS", "CPUUtilization", {"ClusterName": args.cluster, "ServiceName": f"cart-{svc}"}, "Maximum")
        if alb:
            q(f"alb_{svc}_ms", "AWS/ApplicationELB", "TargetResponseTime", {"LoadBalancer": alb, "TargetGroup": tgs[svc]}, "Average", 1000)

    cw = boto3.client("cloudwatch", region_name=args.region)
    rows, scale = {}, {qid: s for qid, s, _ in queries}
    for page in cw.get_paginator("get_metric_data").paginate(
            MetricDataQueries=[m for _, _, m in queries], StartTime=start, EndTime=end, ScanBy="TimestampAscending"):
        for r in page["MetricDataResults"]:
            for ts, v in zip(r["Timestamps"], r["Values"]):
                rows.setdefault(ts.astimezone(dt.timezone.utc), {})[r["Id"]] = round(v * scale[r["Id"]], 3)
    cols = [qid for qid, _, _ in queries]
    with open(args.out, "w", newline="") as f:
        w = csv.writer(f)
        w.writerow(["utc"] + cols)
        for ts in sorted(rows):
            w.writerow([ts.strftime("%Y-%m-%dT%H:%M")] + [rows[ts].get(c, "") for c in cols])
    print(f"{len(rows)} minutes -> {args.out}")


if __name__ == "__main__":
    main()
