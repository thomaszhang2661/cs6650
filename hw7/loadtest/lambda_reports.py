#!/usr/bin/env python3
"""Pull the Lambda's REPORT lines from CloudWatch Logs into a CSV.

A REPORT line with "Init Duration" is a cold start: the invocation that
created that execution environment.

  python lambda_reports.py --start 2026-11-08T07:40 --end 2026-11-08T08:00 --out results/lambda_reports.csv

Needs boto3 and AWS credentials for the stack's region (default us-west-2).
"""
import argparse
import csv
import datetime as dt
import re

import boto3

FIELDS = {"duration_ms": r"Duration: ([\d.]+) ms", "billed_ms": r"Billed Duration: (\d+) ms",
          "max_memory_mb": r"Max Memory Used: (\d+) MB", "init_ms": r"Init Duration: ([\d.]+) ms"}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--function", default="order-lambda")
    ap.add_argument("--start", required=True, help="UTC, e.g. 2026-11-08T07:40")
    ap.add_argument("--end", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--region", default="us-west-2")
    args = ap.parse_args()
    start = dt.datetime.fromisoformat(args.start).replace(tzinfo=dt.timezone.utc)
    end = dt.datetime.fromisoformat(args.end).replace(tzinfo=dt.timezone.utc)

    logs = boto3.client("logs", region_name=args.region)
    rows = []
    for page in logs.get_paginator("filter_log_events").paginate(
            logGroupName=f"/aws/lambda/{args.function}", filterPattern="REPORT",
            startTime=int(start.timestamp() * 1000), endTime=int(end.timestamp() * 1000)):
        for e in page["events"]:
            row = {"utc": dt.datetime.fromtimestamp(e["timestamp"] / 1000, dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S"),
                   "environment": e["logStreamName"].split("]")[-1][:8]}
            for k, pattern in FIELDS.items():
                m = re.search(pattern, e["message"])
                row[k] = m.group(1) if m else ""
            row["cold_start"] = int(bool(row["init_ms"]))
            rows.append(row)
    rows.sort(key=lambda r: r["utc"])
    with open(args.out, "w", newline="") as f:
        w = csv.DictWriter(f, fieldnames=["utc", "environment", "cold_start", "init_ms", "duration_ms",
                                          "billed_ms", "max_memory_mb"])
        w.writeheader()
        w.writerows(rows)
    cold = [r for r in rows if r["cold_start"]]
    print(f"{len(rows)} invocations, {len(cold)} cold starts")
    for r in rows:
        print(r["utc"], r["environment"], "COLD" if r["cold_start"] else "warm", r["init_ms"] or "-",
              r["duration_ms"], r["billed_ms"])


if __name__ == "__main__":
    main()
