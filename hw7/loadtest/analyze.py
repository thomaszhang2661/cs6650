#!/usr/bin/env python3
"""Summarize the HW7 Part II runs and plot the backlog per worker count.

Reads results/sync_*_requests.csv, results/async_w*_requests.csv and the
results/w*_progress.csv / w*_resources.csv written by collect_run.py.
Writes results/summary.md and results/backlog.png.
Needs matplotlib (e.g. /usr/local/bin/python3.12 analyze.py).
"""
import csv
import glob
import os
import re
import statistics as st
from collections import Counter

import matplotlib.pyplot as plt

RES = "results"
INK, INK2, MUTED, GRID, SURFACE = "#0b0b0b", "#52514e", "#8a8984", "#e4e3df", "#fcfcfb"
SERIES = {1: "#2a78d6", 5: "#eb6834", 20: "#1baf7a", 100: "#8a5cd6"}  # fixed categorical order

plt.rcParams.update({
    "font.size": 11, "axes.edgecolor": MUTED, "axes.labelcolor": INK2, "xtick.color": INK2,
    "ytick.color": INK2, "axes.spines.top": False, "axes.spines.right": False,
    "figure.facecolor": SURFACE, "axes.facecolor": SURFACE, "savefig.facecolor": SURFACE,
})


def load(path):
    with open(path) as f:
        return list(csv.DictReader(f))


def pct(values, p):
    values = sorted(values)
    return values[min(len(values) - 1, int(p / 100 * len(values)))]


# ---------- load tests ----------
lines = ["## Load tests", "",
         "| Test | Requests | Status codes | Accepted/s | p50 ms | p95 ms | max ms |",
         "|---|---|---|---|---|---|---|"]
for name in ["sync_normal", "sync_flash"] + sorted(
        (os.path.basename(p)[:-len("_requests.csv")] for p in glob.glob(f"{RES}/async_w*_requests.csv")),
        key=lambda n: int(re.search(r"w(\d+)", n).group(1))):
    path = f"{RES}/{name}_requests.csv"
    if not os.path.exists(path):
        continue
    rows = load(path)
    ok = [r for r in rows if r["status"] in ("200", "202")]
    t0 = min(float(r["epoch_s"]) for r in rows)
    t1 = max(float(r["epoch_s"]) + int(r["ms"]) / 1000 for r in rows)
    ms = [int(r["ms"]) for r in ok]
    codes = ", ".join(f"{k}: {v}" for k, v in sorted(Counter(r["status"] for r in rows).items()))
    lines.append(f"| {name} | {len(rows)} | {codes} | {len(ok) / (t1 - t0):.2f} | {st.median(ms):,.0f} | "
                 f"{pct(ms, 95):,.0f} | {max(ms):,} |")

# ---------- worker scaling ----------
lines += ["", "## Worker scaling (async, 20 users, 60 s)", "",
          "| Workers | Accepted | Peak backlog | Peak at (s) | Measured rate (orders/s) | Theory (w/3) | "
          "Empty after (s from load start) | Processor CPU max (of 256 units) | Memory max (MiB of 512) |",
          "|---|---|---|---|---|---|---|---|---|"]
fig, ax = plt.subplots(figsize=(8, 4.6))
for path in sorted(glob.glob(f"{RES}/w*_progress.csv"), key=lambda p: int(re.search(r"w(\d+)_", p).group(1))):
    w = int(re.search(r"w(\d+)_", path).group(1))
    rows = [r for r in load(path) if int(r["seconds_since_load"]) >= 0]
    xs = [int(r["seconds_since_load"]) / 60 for r in rows]
    backlog = [int(r["backlog"]) for r in rows]
    peak = max(range(len(rows)), key=lambda i: backlog[i])
    # processing rate from the peak onward, when every worker has work
    # processing rate while every worker has work: from the peak until the queue is empty
    after = rows[peak:]
    empty = next((int(r["seconds_since_load"]) for r in after if int(r["backlog"]) == 0), None)
    busy = [r for r in after if int(r["backlog"]) > 0] or after
    span = int(busy[-1]["seconds_since_load"]) - int(busy[0]["seconds_since_load"])
    rate = (int(busy[-1]["completed"]) - int(busy[0]["completed"])) / span if span else float("nan")
    res = load(path.replace("_progress", "_resources"))
    cpu = max((float(r["cpu_units"]) for r in res if r["cpu_units"]), default=float("nan"))
    mem = max((float(r["memory_mib"]) for r in res if r["memory_mib"]), default=float("nan"))
    lines.append(f"| {w} | {rows[-1]['accepted']} | {backlog[peak]:,} | {rows[peak]['seconds_since_load']} | "
                 f"{rate:.2f} | {w / 3:.2f} | {empty if empty is not None else 'not empty in window'} | "
                 f"{cpu:.1f} | {mem:.0f} |")
    ax.plot(xs, backlog, color=SERIES.get(w, INK2), lw=2, label=f"{w} worker{'s' if w > 1 else ''}")
ax.set_xlabel("minutes since the load started (load runs for the first minute)")
ax.set_ylabel("orders waiting (accepted − completed)")
ax.grid(True, color=GRID, lw=0.8)
ax.set_axisbelow(True)
ax.set_ylim(bottom=0)
ax.set_xlim(left=0)
ax.legend(frameon=False)
ax.set_title("Queue backlog after a 60 s flash sale, by processor worker count", loc="left", color=INK, fontsize=12)
fig.tight_layout()
fig.savefig(f"{RES}/backlog.png", dpi=200)

with open(f"{RES}/summary.md", "w") as f:
    f.write("\n".join(lines) + "\n")
print("\n".join(lines))
