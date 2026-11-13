#!/usr/bin/env python3
"""MySQL pool-size sweep (results/round2/pool_summary.json) -> results/pool_size_sweep.png.

Two panels sharing the x axis (pool size per task, 2 tasks, server max_connections 61):
left, where the store time goes (waiting for a pool connection vs the rest);
right, the share of requests that failed with MySQL error 1040.
"""
import json

import matplotlib.pyplot as plt

d = json.load(open("results/round2/pool_summary.json"))
sizes = [5, 20, 30, 40]
ink, ink2, muted, grid, surface = "#1f1e1c", "#52514e", "#8a8984", "#e4e3df", "#fcfcfb"
plt.rcParams.update({"font.size": 10.5, "axes.edgecolor": muted, "axes.labelcolor": ink2, "xtick.color": ink2,
                     "ytick.color": ink2, "axes.spines.top": False, "axes.spines.right": False,
                     "figure.facecolor": surface, "axes.facecolor": surface, "savefig.facecolor": surface})
fig, (a, b) = plt.subplots(1, 2, figsize=(9, 3.6), gridspec_kw={"width_ratios": [1.5, 1]})
xs = range(len(sizes))
labels = [f"{s}\n({2 * s} conns)" for s in sizes]
wait = [d[str(s)]["store_avg"] * d[str(s)]["wait_share"] / 100 for s in sizes]
rest = [d[str(s)]["store_avg"] - w for s, w in zip(sizes, wait)]
a.bar(xs, wait, 0.55, color="#2a78d6", label="waiting for a pool connection")
a.bar(xs, rest, 0.55, bottom=wait, color="#b9d3f2", edgecolor=surface, linewidth=2, label="inside MySQL / the task")
for x, s in zip(xs, sizes):
    a.text(x, d[str(s)]["store_avg"] + 2, f"{d[str(s)]['store_avg']:.0f} ms", ha="center", va="bottom", fontsize=9.5, color=ink)
a.set_xticks(list(xs), labels)
a.set_xlabel("pool size per task")
a.set_ylabel("avg time in the store per request (ms)")
a.set_ylim(0, 135)
a.legend(frameon=False, loc="upper right", fontsize=9)
a.set_title("Where the store time goes", loc="left", fontsize=11, color=ink)
fail = [100 - d[str(s)]["success"] for s in sizes]
b.bar(xs, fail, 0.55, color="#eb6834")
for x, f in zip(xs, fail):
    b.text(x, f + 0.8, f"{f:.1f}%", ha="center", va="bottom", fontsize=9.5, color=ink)
b.text(-0.35, 26, "2 × 30 connections no longer\nfit in max_connections 61\n(RDS keeps some for itself)", fontsize=8.5, color=ink2, va="top", ha="left")
b.set_xticks(list(xs), [str(s) for s in sizes])
b.set_xlabel("pool size per task")
b.set_ylabel("requests failed, 503 (%)")
b.set_ylim(0, 28)
b.set_title("Error 1040: Too many connections", loc="left", fontsize=11, color=ink)
for ax in (a, b):
    ax.grid(True, axis="y", color=grid, lw=0.8)
    ax.set_axisbelow(True)
fig.tight_layout()
fig.savefig("results/pool_size_sweep.png", dpi=200)
print("wrote results/pool_size_sweep.png")
