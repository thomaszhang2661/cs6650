#!/usr/bin/env python3
"""Record SQS queue depth every few seconds, and summarize a run.

CloudWatch's ApproximateNumberOfMessagesVisible has one-minute resolution (and
lags a few minutes); this reads the queue's own attributes every INTERVAL
seconds, which pins down the peak depth and when the queue is empty again.
Take the CloudWatch screenshots as well; this is for exact numbers.

  # start before Locust, stop (Ctrl-C) once the queue has drained
  python queue_watch.py watch --queue order-processing-queue --out results/w5_queue.csv
  # peak depth, when it peaked, time from first message until the queue is empty again
  python queue_watch.py summarize results/w5_queue.csv

Needs boto3 and AWS credentials for the stack's region (default us-west-2).
"""
import argparse
import csv
import datetime as dt
import sys
import time


def watch(args):
    import boto3

    sqs = boto3.client("sqs", region_name=args.region)
    url = sqs.get_queue_url(QueueName=args.queue)["QueueUrl"]
    names = ["ApproximateNumberOfMessages", "ApproximateNumberOfMessagesNotVisible"]
    with open(args.out, "a", newline="") as f:
        out = csv.writer(f)
        if f.tell() == 0:
            out.writerow(["utc", "visible", "in_flight"])
        print(f"polling {args.queue} every {args.interval}s, Ctrl-C to stop", file=sys.stderr)
        try:
            while True:
                a = sqs.get_queue_attributes(QueueUrl=url, AttributeNames=names)["Attributes"]
                now = dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S")
                row = [now, int(a[names[0]]), int(a[names[1]])]
                out.writerow(row)
                f.flush()
                print(*row, file=sys.stderr)
                time.sleep(args.interval)
        except KeyboardInterrupt:
            pass


def summarize(args):
    with open(args.csv) as f:
        rows = [(dt.datetime.fromisoformat(r["utc"]), int(r["visible"]), int(r["in_flight"]))
                for r in csv.DictReader(f)]
    busy = [r for r in rows if r[1] + r[2] > 0]
    if not busy:
        print("the queue never held a message")
        return
    peak = max(rows, key=lambda r: r[1])
    start = busy[0][0]
    after = [r for r in rows if r[0] > peak[0] and r[1] + r[2] == 0]
    print(f"first message seen   {start:%H:%M:%S}")
    print(f"peak visible depth   {peak[1]} at {peak[0]:%H:%M:%S} (+{(peak[0] - start).total_seconds():.0f} s)")
    if after:
        print(f"empty again          {after[0][0]:%H:%M:%S} (+{(after[0][0] - start).total_seconds():.0f} s from first message, "
              f"+{(after[0][0] - peak[0]).total_seconds():.0f} s from the peak)")
    else:
        last = rows[-1]
        print(f"not empty yet        {last[1]} visible + {last[2]} in flight at {last[0]:%H:%M:%S}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--region", default="us-west-2")
    sub = ap.add_subparsers(dest="mode", required=True)
    w = sub.add_parser("watch")
    w.add_argument("--queue", default="order-processing-queue")
    w.add_argument("--out", required=True)
    w.add_argument("--interval", type=float, default=5)
    s = sub.add_parser("summarize")
    s.add_argument("csv")
    args = ap.parse_args()
    watch(args) if args.mode == "watch" else summarize(args)


if __name__ == "__main__":
    main()
