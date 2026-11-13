#!/usr/bin/env python3
"""STEP III Part 0-1: verify, merge and compare the two required test files.

  python combine.py results/mysql_test_results.json results/dynamodb_test_results.json \
      --out results/combined_results.json

Checks that each file has exactly 150 operations (50 create_cart, 50 add_items,
50 get_cart), writes combined_results.json (every record plus a "database"
field), and computes every table in the comparison only from that combined
file: results/comparison.md and results/latency_by_operation.png.
Needs matplotlib for the chart (e.g. /usr/local/bin/python3.12 combine.py ...).
"""
import argparse
import json
import statistics as st
import sys
from collections import Counter

OPS = ["create_cart", "add_items", "get_cart"]
REQUIRED = ["operation", "response_time", "success", "status_code", "timestamp"]


def verify(path):
    with open(path) as f:
        recs = json.load(f)
    counts = Counter(r["operation"] for r in recs)
    problems = []
    if len(recs) != 150:
        problems.append(f"{len(recs)} operations, expected 150")
    for op in OPS:
        if counts[op] != 50:
            problems.append(f"{counts[op]} {op}, expected 50")
    for i, r in enumerate(recs):
        missing = [k for k in REQUIRED if k not in r]
        if missing:
            problems.append(f"record {i} lacks {missing}")
            break
    print(f"{path}: {len(recs)} operations, " + ", ".join(f"{op} {counts[op]}" for op in OPS)
          + (" -> OK" if not problems else " -> " + "; ".join(problems)))
    return recs, problems


def pct(values, p):
    values = sorted(values)
    k = (len(values) - 1) * p / 100
    lo, hi = int(k), min(int(k) + 1, len(values) - 1)
    return values[lo] + (values[hi] - values[lo]) * (k - lo)


def winner(a, b, lower_better=True):
    if a == b:
        return "tie", "–"
    better_a = a < b if lower_better else a > b
    w, lo, hi = ("MySQL", a, b) if better_a else ("DynamoDB", b, a)
    if lower_better:
        return w, f"{hi - lo:.1f} ms ({(hi - lo) / hi * 100:.0f}% lower)"
    return w, f"{hi - lo:.1f} pp"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("mysql")
    ap.add_argument("dynamodb")
    ap.add_argument("--out", default="results/combined_results.json")
    args = ap.parse_args()

    mysql, p1 = verify(args.mysql)
    dynamo, p2 = verify(args.dynamodb)
    if p1 or p2:
        sys.exit("data check failed: fix the test files before comparing")
    combined = [dict(r, database="mysql") for r in mysql] + [dict(r, database="dynamodb") for r in dynamo]
    with open(args.out, "w") as f:
        json.dump(combined, f, indent=1)
    print(f"wrote {args.out}: {len(combined)} records")

    # Everything below reads only the combined file, as the assignment requires.
    with open(args.out) as f:
        data = json.load(f)
    by = {db: [r for r in data if r["database"] == db] for db in ("mysql", "dynamodb")}
    ms = {db: [r["response_time"] for r in rs] for db, rs in by.items()}

    lines = [f"Source: `{args.out}` ({len(data)} records: 150 MySQL + 150 DynamoDB).", "",
             "| Metric | MySQL | DynamoDB | Winner | Margin |", "|---|---|---|---|---|"]
    for name, f in [("Avg", st.mean), ("P50", lambda v: pct(v, 50)), ("P95", lambda v: pct(v, 95)),
                    ("P99", lambda v: pct(v, 99))]:
        a, b = f(ms["mysql"]), f(ms["dynamodb"])
        w, m = winner(a, b)
        lines.append(f"| {name} Response Time (ms) | {a:.1f} | {b:.1f} | {w} | {m} |")
    sr = {db: 100 * sum(r["success"] for r in rs) / len(rs) for db, rs in by.items()}
    w, m = winner(sr["mysql"], sr["dynamodb"], lower_better=False)
    lines.append(f"| Success Rate (%) | {sr['mysql']:.1f} | {sr['dynamodb']:.1f} | {w} | {m} |")
    lines.append(f"| Total Operations | {len(by['mysql'])} | {len(by['dynamodb'])} | | |")

    lines += ["", "| Operation | MySQL Avg (ms) | DynamoDB Avg (ms) | Faster By | MySQL store avg (ms) | DynamoDB store avg (ms) |",
              "|---|---|---|---|---|---|"]
    for op in OPS:
        a = st.mean(r["response_time"] for r in by["mysql"] if r["operation"] == op)
        b = st.mean(r["response_time"] for r in by["dynamodb"] if r["operation"] == op)
        sa = [r["store_ms"] for r in by["mysql"] if r["operation"] == op and r.get("store_ms") is not None]
        sb = [r["store_ms"] for r in by["dynamodb"] if r["operation"] == op and r.get("store_ms") is not None]
        faster = f"MySQL by {b - a:.1f} ms" if a < b else f"DynamoDB by {a - b:.1f} ms"
        lines.append(f"| {op.upper()} | {a:.1f} | {b:.1f} | {faster} | "
                     f"{st.mean(sa) if sa else float('nan'):.2f} | {st.mean(sb) if sb else float('nan'):.2f} |")

    with open("results/comparison.md", "w") as f:
        f.write("\n".join(lines) + "\n")
    print("\n".join(lines))

    try:
        chart(by)
    except ImportError:
        print("matplotlib not available: skipped the chart")


def chart(by):
    import matplotlib.pyplot as plt

    ink2, muted, grid, surface = "#52514e", "#8a8984", "#e4e3df", "#fcfcfb"
    colors = {"mysql": "#2a78d6", "dynamodb": "#eb6834"}
    plt.rcParams.update({"font.size": 11, "axes.edgecolor": muted, "axes.labelcolor": ink2, "xtick.color": ink2,
                         "ytick.color": ink2, "axes.spines.top": False, "axes.spines.right": False,
                         "figure.facecolor": surface, "axes.facecolor": surface, "savefig.facecolor": surface})
    fig, ax = plt.subplots(figsize=(7.5, 4.2))
    width = 0.36
    for k, db in enumerate(("mysql", "dynamodb")):
        avgs = [st.mean(r["response_time"] for r in by[db] if r["operation"] == op) for op in OPS]
        p95s = [pct([r["response_time"] for r in by[db] if r["operation"] == op], 95) for op in OPS]
        xs = [i + (k - 0.5) * width for i in range(len(OPS))]
        ax.bar(xs, avgs, width * 0.92, color=colors[db], label=f"{'MySQL' if db == 'mysql' else 'DynamoDB'} average")
        ax.scatter(xs, p95s, marker="_", s=260, color=ink2, zorder=3, label="p95" if k else None)
        for x, v in zip(xs, avgs):
            ax.text(x, v, f"{v:.1f}", ha="center", va="bottom", fontsize=9, color=ink2)
    ax.set_xticks(range(len(OPS)), ["create cart", "add items", "get cart"])
    ax.set_ylabel("client response time (ms)")
    ax.grid(True, axis="y", color=grid, lw=0.8)
    ax.set_axisbelow(True)
    ax.legend(frameon=False)
    ax.set_title("Response time by operation (150 operations each, combined_results.json)", loc="left", fontsize=11)
    fig.tight_layout()
    fig.savefig("results/latency_by_operation.png", dpi=200)
    print("wrote results/latency_by_operation.png")


if __name__ == "__main__":
    main()
