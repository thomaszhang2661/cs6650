#!/usr/bin/env python3
"""Sustained 3-minute runs (results/sustained/summary.json) -> results/sustained_scaling.png.

Two panels, one row per configuration: throughput (ops/s) and client latency
(p50 bar, p95 tick). Two units, so two axes in two panels, never one dual axis.
"""
import json

import matplotlib.pyplot as plt

d = json.load(open("results/sustained/summary.json"))
order = ["mysql", "mysql_4tasks", "mysql_4tasks_lor", "dynamodb", "dynamodb_4tasks", "memory"]
labels = ["MySQL · 2 tasks × 20", "MySQL · 4 tasks × 14", "MySQL · 4 × 14, LOR routing",
          "DynamoDB · 2 tasks", "DynamoDB · 4 tasks", "memory · 1 task"]
color = {"mysql": "#2a78d6", "dyn": "#eb6834", "mem": "#8a8984"}
cols = [color["mysql"]] * 3 + [color["dyn"]] * 2 + [color["mem"]]
ink, ink2, muted, grid, surface = "#1f1e1c", "#52514e", "#8a8984", "#e4e3df", "#fcfcfb"
plt.rcParams.update({"font.size": 10.5, "axes.edgecolor": muted, "axes.labelcolor": ink2, "xtick.color": ink2,
                     "ytick.color": ink2, "axes.spines.top": False, "axes.spines.right": False,
                     "figure.facecolor": surface, "axes.facecolor": surface, "savefig.facecolor": surface})
fig, (a, b) = plt.subplots(1, 2, figsize=(10, 3.8), sharey=True, gridspec_kw={"width_ratios": [1, 1.1]})
ys = list(range(len(order)))[::-1]
thr = [d[k]["ops_per_s"] for k in order]
a.barh(ys, thr, 0.6, color=cols)
for y, t in zip(ys, thr):
    a.text(t + 25, y, f"{t:,}", va="center", fontsize=9.5, color=ink)
a.set_yticks(ys, labels)
a.set_xlim(0, 2000)
a.set_xlabel("throughput (operations/s, 100 sessions)")
a.set_title("Throughput", loc="left", fontsize=11, color=ink)
p50 = [d[k]["p50"] for k in order]
p95 = [d[k]["p95"] for k in order]
b.barh(ys, p50, 0.6, color=cols, label="p50")
b.scatter(p95, ys, marker="|", s=300, color=ink, linewidths=2, zorder=3, label="p95")
for y, m, p in zip(ys, p50, p95):
    b.text(p + 8, y, f"{m:.0f} / {p:.0f}", va="center", fontsize=9, color=ink2)
b.set_xlim(0, 460)
b.set_xlabel("client response time (ms): p50 bar, p95 tick")
b.set_title("Latency", loc="left", fontsize=11, color=ink)
for ax in (a, b):
    ax.grid(True, axis="x", color=grid, lw=0.8)
    ax.set_axisbelow(True)
fig.tight_layout()
fig.savefig("results/sustained_scaling.png", dpi=200)
print("wrote results/sustained_scaling.png")
