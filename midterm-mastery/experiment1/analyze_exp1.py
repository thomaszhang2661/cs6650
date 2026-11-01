#!/usr/bin/env python3
"""Summarize and plot Experiment 1 (results/grid.csv and results/workers.csv).

Writes results/summary.md and three figures into figures/.
Needs matplotlib (e.g. /usr/local/bin/python3.12 analyze_exp1.py).
"""
import csv
import os
import statistics as st
from collections import defaultdict

import matplotlib.pyplot as plt
from matplotlib.colors import LinearSegmentedColormap

HERE = os.path.dirname(os.path.abspath(__file__))
RES, FIG = os.path.join(HERE, "results"), os.path.join(HERE, "figures")
os.makedirs(FIG, exist_ok=True)

SIZES = ["4K", "64K", "512K", "4M"]
LOSSES = [0, 1, 5, 10]
INK, INK2, MUTED, GRID, SURFACE = "#0b0b0b", "#52514e", "#8a8984", "#e4e3df", "#fcfcfb"
SERIES = {2: "#eb6834", 8: "#2a78d6", 32: "#1baf7a"}  # categorical slots 2, 1, 3
SEQ = LinearSegmentedColormap.from_list("seq", ["#f0efec", "#cde2fb", "#86b6ef", "#3987e5", "#1c5cab", "#0d366b"])

plt.rcParams.update({
    "font.size": 11, "axes.edgecolor": MUTED, "axes.labelcolor": INK2, "xtick.color": INK2,
    "ytick.color": INK2, "axes.spines.top": False, "axes.spines.right": False,
    "figure.facecolor": SURFACE, "axes.facecolor": SURFACE, "savefig.facecolor": SURFACE,
})


def load(name):
    path = os.path.join(RES, name)
    if not os.path.exists(path):
        return []
    with open(path) as f:
        return list(csv.DictReader(f))


def rounds_of(row):
    return [int(x) for x in row["missing_per_round"].split()]


def recovered_per_round(row):
    """Chunks recovered in each RETY round while the queue was saturated (more missing than it holds)."""
    seq = rounds_of(row) + ([int(row["missing_final"])] if int(row["missing_final"]) >= 0 else [])
    return [a - b for a, b in zip(seq, seq[1:]) if a > 200]


def cells(rows):
    out = defaultdict(list)
    for r in rows:
        out[(int(r["workers"]), int(r["send_loss"]), r["size"])].append(r)
    return out


grid = load("grid.csv")
workers_rows = load("workers.csv")
allc = cells(grid + workers_rows)


def p_model_a(p, n):
    return (1 - (p / 100) ** 6) ** n


# ---------- summary table ----------
lines = ["| workers | send-loss | size | N | expected missing pN | runs | success | model A | "
         "median s | RETY sent | Overloaded | kernel drops | recovered/round (saturated) |",
         "|---|---|---|---|---|---|---|---|---|---|---|---|---|"]
for (w, p, size), rs in sorted(allc.items(), key=lambda k: (k[0][0], SIZES.index(k[0][2]), k[0][1])):
    n = int(rs[0]["chunks"])
    ok = sum(int(r["ok"]) for r in rs)
    sent = st.mean(sum(rounds_of(r)) for r in rs)
    rec = [x for r in rs for x in recovered_per_round(r)]
    lines.append(
        f"| {w} | {p}% | {size} | {n} | {p * n / 100:.0f} | {len(rs)} | {ok}/{len(rs)} | "
        f"{p_model_a(p, n):.1%} | {st.median(float(r['seconds']) for r in rs):.1f} | {sent:.0f} | "
        f"{st.mean(int(r['overload_drops']) for r in rs):.0f} | "
        f"{sum(int(r['kernel_drops']) for r in rs)} | {f'{st.mean(rec):.0f}' if rec else '-'} |")
with open(os.path.join(RES, "summary.md"), "w") as f:
    f.write("\n".join(lines) + "\n")
print("\n".join(lines))

# ---------- Figure 1: success-rate heatmap, workers = 8 ----------
fig, ax = plt.subplots(figsize=(6.4, 4.2))
mat = [[st.mean(int(r["ok"]) for r in allc.get((8, p, s), [{"ok": "0"}])) for p in LOSSES] for s in SIZES]
ax.imshow(mat, cmap=SEQ, vmin=0, vmax=1, aspect="auto")
for i, s in enumerate(SIZES):
    for j, p in enumerate(LOSSES):
        rs = allc.get((8, p, s), [])
        if not rs:
            continue
        n = int(rs[0]["chunks"])
        ok = sum(int(r["ok"]) for r in rs)
        dark = mat[i][j] > 0.55
        ax.text(j, i - 0.12, f"{ok}/{len(rs)}", ha="center", va="center", fontsize=13,
                fontweight="bold", color=SURFACE if dark else INK)
        ax.text(j, i + 0.22, f"pN = {p * n / 100:.0f}", ha="center", va="center", fontsize=9,
                color=SURFACE if dark else INK2)
ax.set_xticks(range(len(LOSSES)), [f"{p}%" for p in LOSSES])
ax.set_yticks(range(len(SIZES)), [f"{s}B  (N={-(-int(s[:-1]) * (1024 if s[-1] == 'K' else 1048576) // 64)})" for s in SIZES])
ax.set_xlabel("send-loss")
ax.set_title("Downloads that succeeded (workers = 8)", loc="left", color=INK, fontsize=12)
for side in ax.spines.values():
    side.set_visible(False)
ax.tick_params(length=0)
fig.tight_layout()
fig.savefig(os.path.join(FIG, "fig1_success_heatmap.png"), dpi=200)

# ---------- Figure 2: success vs expected missing chunks, one line per workers ----------
fig, ax = plt.subplots(figsize=(6.8, 4.2))
for w in sorted({k[0] for k in allc}):
    pts = sorted((k[1] * int(v[0]["chunks"]) / 100, st.mean(int(r["ok"]) for r in v))
                 for k, v in allc.items() if k[0] == w and k[1] > 0)
    if not pts:
        continue
    xs, ys = zip(*pts)
    ax.plot(xs, ys, "-o", color=SERIES.get(w, INK2), lw=2, ms=7,
            markeredgecolor=SURFACE, markeredgewidth=1.5, label=f"workers = {w} (queue {4 * w})")
ax.set_xscale("log")
ax.set_xlabel("expected missing chunks after OPEN  (p × N, log scale)")
ax.set_ylabel("success rate")
ax.set_ylim(-0.04, 1.04)
ax.yaxis.set_major_formatter(plt.FuncFormatter(lambda v, _: f"{v:.0%}"))
ax.grid(True, color=GRID, lw=0.8)
ax.set_axisbelow(True)
ax.legend(frameon=False, loc="lower left")
ax.set_title("More workers move the cliff to the right", loc="left", color=INK, fontsize=12)
fig.tight_layout()
fig.savefig(os.path.join(FIG, "fig2_success_vs_pN.png"), dpi=200)

# ---------- Figure 3: missing chunks per round, measured vs model A ----------
fig, ax = plt.subplots(figsize=(6.8, 4.2))
example = allc.get((8, 5, "512K"), [])
if example:
    for idx, r in enumerate(example):
        seq = rounds_of(r) + [max(int(r["missing_final"]), 0)]
        ax.plot(range(len(seq)), seq, "-", color=SERIES[8], lw=1.2, alpha=0.35,
                label="measured, each run (512 KB, 5%, workers = 8)" if idx == 0 else None)
    first = st.mean(rounds_of(r)[0] for r in example)
    model = [first * (0.05 ** k) for k in range(6)]
    ax.plot(range(6), model, "--o", color=SERIES[2], lw=2, ms=7, markeredgecolor=SURFACE,
            markeredgewidth=1.5, label="model A: each round leaves p of the rest")
    ax.annotate("linear: ~C chunks per round", xy=(2.2, st.mean(rounds_of(r)[2] for r in example if len(rounds_of(r)) > 2)),
                xytext=(2.6, first * 0.85), color=INK2, fontsize=10,
                arrowprops=dict(arrowstyle="-", color=MUTED, lw=0.8))
ax.set_xticks(range(6), ["after\nOPEN", "1", "2", "3", "4", "after\nround 5"])
ax.set_xlabel("RETY round")
ax.set_ylabel("chunks still missing")
ax.grid(True, axis="y", color=GRID, lw=0.8)
ax.set_axisbelow(True)
ax.legend(frameon=False, loc="upper right")
ax.set_title("Retries recover a fixed number per round, not a fraction", loc="left", color=INK, fontsize=12)
fig.tight_layout()
fig.savefig(os.path.join(FIG, "fig3_missing_per_round.png"), dpi=200)
print("figures written to", FIG)
