#!/usr/bin/env python3
"""Experiment 1 on AWS: the same size/loss cells, one download at a time, through the ALB.

The stack runs with backend_send_loss set in terraform.tfvars, so the loss is fixed for the
whole run; this script only varies the file size. Downloads go one after another so the
backend never sees two clients at once, as in the local runs; each RETY now costs an S3 GET.

  python3 run_exp1_aws.py --host http://<alb dns name> --loss 1 \
      --sizes 64K,512K,4M --reps 10 --out results/aws.csv

Rows: send_loss, size, rep, ok, status, seconds, bytes, utc_start. The per-run RETY and
Overloaded counts come from the backend log afterwards (experiment3/collect_metrics.py pull).
"""
import argparse
import csv
import datetime as dt
import os
import time
import urllib.error
import urllib.request

UNITS = {"K": 1024, "M": 1024 * 1024}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", required=True)
    ap.add_argument("--loss", type=int, required=True, help="backend_send_loss the stack was deployed with")
    ap.add_argument("--sizes", default="64K,512K,4M")
    ap.add_argument("--reps", type=int, default=10)
    ap.add_argument("--out", default="results/aws.csv")
    args = ap.parse_args()

    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    new = not os.path.exists(args.out)
    with open(args.out, "a", newline="") as f:
        out = csv.writer(f)
        if new:
            out.writerow(["send_loss", "size", "rep", "ok", "status", "seconds", "bytes", "utc_start"])
        for label in [s.strip() for s in args.sizes.split(",")]:
            size = int(label[:-1]) * UNITS[label[-1]]
            for rep in range(1, args.reps + 1):
                started = dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S")
                t0 = time.time()
                try:
                    with urllib.request.urlopen(f"{args.host}/files?name=f{label.lower()}.bin", timeout=120) as r:
                        status, body = r.status, r.read()
                except urllib.error.HTTPError as e:
                    status, body = e.code, e.read()
                seconds = time.time() - t0
                ok = int(status == 200 and len(body) == size)
                out.writerow([args.loss, label, rep, ok, status, round(seconds, 3), len(body), started])
                f.flush()
                print(f"{label} rep={rep}: {status} {seconds:.1f}s {len(body)} bytes", flush=True)


if __name__ == "__main__":
    main()
