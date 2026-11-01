#!/usr/bin/env python3
"""Experiment 2: how much backend work one download costs, computed from Experiment 1's runs.

No new runs: every OPEN or RETY the backend handles calls source.Fetch once and re-chunks
the whole file, so (opens_handled + retys_handled) is the number of full-file reads.
RETYs the client sent but the queue dropped never reach Fetch and are not counted.

Writes results/amplification.md and figures/fig4_goodput_ratio.png.
Needs matplotlib (e.g. /usr/local/bin/python3.12 analyze_exp2.py).
"""
import csv
import os
import statistics as st
from collections import defaultdict

import matplotlib.pyplot as plt

HERE = os.path.dirname(os.path.abspath(__file__))
EXP1 = os.path.join(HERE, "..", "experiment1", "results")
RES, FIG = os.path.join(HERE, "results"), os.path.join(HERE, "figures")
os.makedirs(RES, exist_ok=True)
os.makedirs(FIG, exist_ok=True)

SIZES = ["4K", "64K", "512K", "4M"]
UNITS = {"K": 1024, "M": 1024 * 1024}
INK, INK2, MUTED, GRID, SURFACE = "#0b0b0b", "#52514e", "#8a8984", "#e4e3df", "#fcfcfb"
SERIES = {2: "#eb6834", 8: "#2a78d6", 32: "#1baf7a"}  # same slots as Experiment 1
FAILED_Y = {2: 3e-5, 8: 2e-5, 32: 1.3e-5}  # failed cells (ratio 0) sit in a band, one row per series

plt.rcParams.update({
    "font.size": 11, "axes.edgecolor": MUTED, "axes.labelcolor": INK2, "xtick.color": INK2,
    "ytick.color": INK2, "axes.spines.top": False, "axes.spines.right": False,
    "figure.facecolor": SURFACE, "axes.facecolor": SURFACE, "savefig.facecolor": SURFACE,
})


def size_bytes(label):
    return int(label[:-1]) * UNITS[label[-1]]


def fmt_bytes(b):
    if b >= 1e9:
        return f"{b / 1e9:.1f} GB"
    if b >= 1e6:
        return f"{b / 1e6:.1f} MB"
    return f"{b / 1e3:.0f} KB"


cells = defaultdict(list)
for name in ("grid.csv", "workers.csv"):
    with open(os.path.join(EXP1, name)) as f:
        for r in csv.DictReader(f):
            cells[(int(r["workers"]), int(r["send_loss"]), r["size"])].append(r)

rows = []
for (w, p, size), rs in cells.items():
    n_bytes = size_bytes(size)
    fetches = [int(r["opens_handled"]) + int(r["retys_handled"]) for r in rs]
    sent = [sum(int(x) for x in r["missing_per_round"].split()) for r in rs]
    ok = sum(int(r["ok"]) for r in rs)
    read, delivered = sum(fetches) * n_bytes, ok * n_bytes
    rows.append({
        "w": w, "p": p, "size": size, "pN": p * int(rs[0]["chunks"]) / 100, "runs": len(rs), "ok": ok,
        "sent": st.mean(sent), "handled": st.mean(fetches) - 1, "fetches": st.mean(fetches),
        "read": read / len(rs), "delivered": delivered / len(rs), "ratio": delivered / read,
    })
rows.sort(key=lambda r: (r["w"], SIZES.index(r["size"]), r["p"]))

# ---------- table ----------
lines = ["| workers | send-loss | size | runs | success | RETY sent (client) | RETY handled | "
         "full-file reads | read per download | delivered per download | goodput ratio |",
         "|---|---|---|---|---|---|---|---|---|---|---|"]
for r in rows:
    lines.append(
        f"| {r['w']} | {r['p']}% | {r['size']} | {r['runs']} | {r['ok']}/{r['runs']} | {r['sent']:.0f} | "
        f"{r['handled']:.0f} | {r['fetches']:.0f} | {fmt_bytes(r['read'])} | {fmt_bytes(r['delivered'])} | "
        f"{r['ratio']:.2%} |")
with open(os.path.join(RES, "amplification.md"), "w") as f:
    f.write("\n".join(lines) + "\n")
print("\n".join(lines))

# ---------- Figure 4: goodput ratio vs expected missing chunks (log-log) ----------
fig, ax = plt.subplots(figsize=(6.8, 4.4))
ax.axhspan(1e-5, 4.5e-5, color=GRID, alpha=0.6, lw=0)
ax.text(0.5, 5e-5, "failed: nothing delivered", color=INK2, fontsize=9, va="bottom")
for w in sorted({r["w"] for r in rows}):
    pts = [(r["pN"], r["ratio"]) for r in rows if r["w"] == w and r["p"] > 0]
    pts.sort()
    color = SERIES.get(w, INK2)
    # connect only consecutive successful cells; a failed cell is not a measured ratio
    run = []
    for x, y in pts + [(None, 0)]:
        if y > 0:
            run.append((x, y))
            continue
        if len(run) > 1:
            ax.plot(*zip(*run), "-", color=color, lw=2)
        run = []
    ok_pts = [(x, y) for x, y in pts if y > 0]
    bad_pts = [x for x, y in pts if y == 0]
    if ok_pts:
        ax.plot(*zip(*ok_pts), "o", color=color, ms=7, markeredgecolor=SURFACE, markeredgewidth=1.5,
                label=f"workers = {w}")
    if bad_pts:
        ax.plot(bad_pts, [FAILED_Y[w]] * len(bad_pts), "o", ms=7, markerfacecolor=SURFACE,
                markeredgecolor=color, markeredgewidth=1.8)
for (w, p, size), dx, dy in [((8, 1, "512K"), 1.15, 1.5), ((32, 1, "4M"), 1.15, 1.6), ((8, 1, "64K"), 1.15, 1.4)]:
    r = next(r for r in rows if (r["w"], r["p"], r["size"]) == (w, p, size))
    ax.annotate(f"{size}B / {p}%, w{w}: read {fmt_bytes(r['read'])}\nto deliver {fmt_bytes(r['delivered'])}",
                xy=(r["pN"], r["ratio"]), xytext=(r["pN"] * dx, r["ratio"] * dy),
                color=INK2, fontsize=8.5, va="bottom")
ax.set_xscale("log")
ax.set_yscale("log")
ax.set_ylim(1e-5, 1.5)
ax.set_xlabel("expected missing chunks after OPEN  (p × N, log scale)")
ax.set_ylabel("bytes delivered / bytes read  (log scale)")
ax.set_yticks([1e-4, 1e-3, 1e-2, 1e-1, 1], ["0.01%", "0.1%", "1%", "10%", "100%"])
ax.minorticks_off()
ax.grid(True, color=GRID, lw=0.8)
ax.set_axisbelow(True)
ax.legend(frameon=False, loc="upper right")
ax.set_title("Each retry re-reads the whole file", loc="left", color=INK, fontsize=12)
fig.tight_layout()
fig.savefig(os.path.join(FIG, "fig4_goodput_ratio.png"), dpi=200)
print("figure written to", FIG)
