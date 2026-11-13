#!/usr/bin/env python3
"""Chart for the 100-session connection pool experiment (results/pool/*.json).

  /usr/local/bin/python3.12 pool_chart.py   -> results/pool_100_sessions.png

For each configuration: average time inside the store (X-Store-Ms) and the
rest of the client response time (network, ALB, the Go service), as two
stacked segments, so the bar height is the client average.
"""
import json
import statistics as st

import matplotlib.pyplot as plt

RUNS = [
    ("memory\n1 task", "results/pool/memory_c100.json"),
    ("MySQL\n2 × 20 conns", "results/pool/mysql_c100.json"),
    ("DynamoDB\nSDK default (10 idle)", "results/pool/dynamodb_c100_idle10.json"),
    ("DynamoDB\n100 idle conns", "results/pool/dynamodb_c100.json"),
]


def main():
    ink, ink2, muted, grid, surface = "#1f1e1c", "#52514e", "#8a8984", "#e4e3df", "#fcfcfb"
    store_c, rest_c = "#2a78d6", "#b9d3f2"
    plt.rcParams.update({"font.size": 10.5, "axes.edgecolor": muted, "axes.labelcolor": ink2, "xtick.color": ink2,
                         "ytick.color": ink2, "axes.spines.top": False, "axes.spines.right": False,
                         "figure.facecolor": surface, "axes.facecolor": surface, "savefig.facecolor": surface})
    labels, store, total = [], [], []
    for label, path in RUNS:
        recs = json.load(open(path))
        labels.append(label)
        store.append(st.mean(r["store_ms"] or 0 for r in recs))
        total.append(st.mean(r["response_time"] for r in recs))
    fig, ax = plt.subplots(figsize=(7.5, 4.0))
    xs = range(len(labels))
    ax.bar(xs, store, 0.55, color=store_c, label="time inside the store (X-Store-Ms)")
    ax.bar(xs, [t - s for t, s in zip(total, store)], 0.55, bottom=store, color=rest_c,
           edgecolor=surface, linewidth=2, label="rest: network, ALB, service")
    for x, s, t in zip(xs, store, total):
        ax.text(x, t + 4, f"{t:.0f} ms", ha="center", va="bottom", fontsize=9.5, color=ink)
        if s > 12:
            ax.text(x, s / 2, f"{s:.0f}", ha="center", va="center", fontsize=9, color="white")
    ax.set_xticks(list(xs), labels)
    ax.set_ylabel("average client response time (ms)")
    ax.set_ylim(0, max(total) * 1.15)
    ax.grid(True, axis="y", color=grid, lw=0.8)
    ax.set_axisbelow(True)
    ax.legend(frameon=False, loc="upper left")
    ax.set_title("100 concurrent sessions, 1,300 operations per run", loc="left", fontsize=11, color=ink)
    fig.tight_layout()
    fig.savefig("results/pool_100_sessions.png", dpi=200)
    print("wrote results/pool_100_sessions.png", [f"{s:.1f}/{t:.1f}" for s, t in zip(store, total)])


if __name__ == "__main__":
    main()
