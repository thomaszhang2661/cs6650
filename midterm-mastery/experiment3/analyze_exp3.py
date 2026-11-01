#!/usr/bin/env python3
"""Summarize and plot Experiment 3 (step load through the ALB, with both auto scalers on).

Reads results/step_requests.csv (Locust, one row per request), results/step_metrics.csv and
results/step_metrics_scaling.csv (collect_metrics.py pull) and results/step_tasks.csv
(collect_metrics.py watch). Writes results/summary.md and figures/fig5_timeline.png.
Needs matplotlib (e.g. /usr/local/bin/python3.12 analyze_exp3.py).
"""
import csv
import datetime as dt
import os
import statistics as st
from collections import Counter, defaultdict

import matplotlib.pyplot as plt

HERE = os.path.dirname(os.path.abspath(__file__))
RES, FIG = os.path.join(HERE, "results"), os.path.join(HERE, "figures")
os.makedirs(FIG, exist_ok=True)

STEP_USERS, STEP_MIN = 4, 6  # must match the Locust run (STEP_USERS=4 STEP_TIME=360)
INK, INK2, MUTED, GRID, SURFACE = "#0b0b0b", "#52514e", "#8a8984", "#e4e3df", "#fcfcfb"
STATUS = {"200": ("#0ca30c", "200 delivered"), "503": ("#fab219", "503 gateway full"),
          "504": ("#d03b3b", "504 backend transfer failed")}
BACKEND, GATEWAY = "#2a78d6", "#eb6834"  # categorical slots 1 and 2

plt.rcParams.update({
    "font.size": 10, "axes.edgecolor": MUTED, "axes.labelcolor": INK2, "xtick.color": INK2,
    "ytick.color": INK2, "axes.spines.top": False, "axes.spines.right": False,
    "figure.facecolor": SURFACE, "axes.facecolor": SURFACE, "savefig.facecolor": SURFACE,
})


def load(name):
    with open(os.path.join(RES, name)) as f:
        return list(csv.DictReader(f))


def parse_utc(text):
    return dt.datetime.fromisoformat(text).replace(tzinfo=dt.timezone.utc).timestamp()


requests = load("step_requests.csv")
t0 = float(requests[0]["epoch_s"])
end = max(float(r["epoch_s"]) for r in requests)
per_min = defaultdict(Counter)
for r in requests:
    per_min[int((float(r["epoch_s"]) - t0) // 60)][r["status"]] += 1

metrics = []
for r in load("step_metrics.csv"):
    x = (parse_utc(r["utc"]) - t0) / 60 + 0.5  # CloudWatch minute bins, plotted at their centre
    if -1 <= x <= (end - t0) / 60 + 1:
        metrics.append((x, {k: float(v) for k, v in r.items() if k != "utc" and v != ""}))

tasks = defaultdict(list)
for r in load("step_tasks.csv"):
    tasks[r["service"]].append(((parse_utc(r["utc"]) - t0) / 60, int(r["running"])))

scaling = [((parse_utc(r["utc"]) - t0) / 60, r["service"], r["description"]) for r in load("step_metrics_scaling.csv")]


def step_of(minute):
    return int(minute // STEP_MIN)


# ---------- summary table, one row per load step ----------
steps = sorted({step_of(m) for m in per_min})
lines = ["| users | minutes | requests | 200 | 503 | 504 | backend tasks (end) | backend CPU avg | "
         "backend CPU max | Overloaded / min | RETY handled / min | ALB requests / target / min |",
         "|---|---|---|---|---|---|---|---|---|---|---|---|"]
for s in steps:
    c = sum((per_min[m] for m in per_min if step_of(m) == s), Counter())
    n = sum(c.values())
    ms = [v for x, v in metrics if step_of(x) == s]
    mean = lambda k: st.mean(v[k] for v in ms if k in v) if any(k in v for v in ms) else float("nan")
    be = [n_ for x, n_ in tasks["backend"] if step_of(x) == s]
    lines.append(
        f"| {(s + 1) * STEP_USERS} | {s * STEP_MIN}-{(s + 1) * STEP_MIN} | {n} | {c['200'] / n:.0%} | "
        f"{c['503'] / n:.0%} | {c['504'] / n:.0%} | {be[-1] if be else '-'} | {mean('backend_cpu_avg'):.0f}% | "
        f"{mean('backend_cpu_max'):.0f}% | {mean('overloaded'):,.0f} | {mean('retys_handled'):,.0f} | "
        f"{mean('alb_requests_per_target'):.0f} |")
lines.append("")
lines.append("Scaling activities: " + ("; ".join(f"{s} at minute {x:.1f}: {d}" for x, s, d in scaling) or "none"))
with open(os.path.join(RES, "summary.md"), "w") as f:
    f.write("\n".join(lines) + "\n")
print("\n".join(lines))

# ---------- Figure 5: one timeline, five panels sharing the time axis ----------
fig, axes = plt.subplots(5, 1, figsize=(7.6, 11), sharex=True,
                         gridspec_kw={"height_ratios": [1.3, 1, 0.7, 1, 1]})
xmax = len(steps) * STEP_MIN


def frame(ax, title):
    ax.set_title(title, loc="left", color=INK, fontsize=10.5)
    ax.grid(True, axis="y", color=GRID, lw=0.8)
    ax.set_axisbelow(True)
    for s in range(1, len(steps)):
        ax.axvline(s * STEP_MIN, color=MUTED, lw=0.8, ls=":")
    for x, _, _ in scaling:
        ax.axvline(x, color=BACKEND, lw=1.2, alpha=0.5)


# A: what users got
ax = axes[0]
bottom = [0] * len(per_min)
mins = sorted(per_min)
for code, (color, label) in STATUS.items():
    vals = [per_min[m][code] for m in mins]
    ax.bar([m + 0.5 for m in mins], vals, width=0.9, bottom=bottom, color=color, label=label,
           edgecolor=SURFACE, linewidth=0.6)
    bottom = [b + v for b, v in zip(bottom, vals)]
for s in steps:
    ax.text(s * STEP_MIN + 0.3, max(bottom) * 1.02, f"{(s + 1) * STEP_USERS} users", color=INK2, fontsize=8.5)
ax.set_ylim(0, max(bottom) * 1.15)
ax.set_ylabel("downloads / min")
ax.legend(frameon=False, loc="upper left", bbox_to_anchor=(0, 0.84), fontsize=8.5)
frame(ax, "What users got: most downloads fail at every load level")

# B: the backend auto scaler's signal
ax = axes[1]
xs = [x for x, v in metrics if "backend_cpu_avg" in v]
ax.plot(xs, [v["backend_cpu_avg"] for x, v in metrics if "backend_cpu_avg" in v], color=BACKEND, lw=2,
        label="average over tasks (what the scaler uses)")
ax.plot(xs, [v["backend_cpu_max"] for x, v in metrics if "backend_cpu_max" in v], color=BACKEND, lw=1.2,
        ls="--", label="busiest task")
ax.axhline(60, color=INK2, lw=1, ls=(0, (4, 3)))
ax.text(xmax - 0.2, 61, "target 60%", ha="right", va="bottom", color=INK2, fontsize=8.5)
ax.set_ylim(0, 105)
ax.set_ylabel("backend CPU %")
ax.legend(frameon=False, loc="lower right", fontsize=8.5)
frame(ax, "Backend CPU crosses its target, so the backend scales out")

# C: task counts
ax = axes[2]
for svc, color in (("backend", BACKEND), ("gateway", GATEWAY)):
    pts = tasks[svc]
    ax.step([x for x, _ in pts], [n for _, n in pts], where="post", color=color, lw=2, label=f"{svc} tasks")
ax.set_ylim(0, 4.8)
ax.set_yticks([0, 2, 4])
ax.set_ylabel("running tasks")
ax.legend(frameon=False, loc="lower right", fontsize=8.5, ncol=2)
frame(ax, "Backend hits its maximum of 4 within 10 minutes; the gateway never scales")

# D: real overload, from the backend log
ax = axes[3]
ax.bar([x for x, v in metrics if "overloaded" in v], [v["overloaded"] / 1000 for x, v in metrics if "overloaded" in v],
       width=0.9, color=BACKEND, edgecolor=SURFACE, linewidth=0.6)
ax.set_ylabel("thousands / min")
frame(ax, "Datagrams the backend queues dropped: no lower with 4 tasks than with 2")

# E: the gateway auto scaler's signal
ax = axes[4]
ax.plot([x for x, v in metrics if "alb_requests_per_target" in v],
        [v["alb_requests_per_target"] for x, v in metrics if "alb_requests_per_target" in v], color=GATEWAY, lw=2)
ax.axhline(100, color=INK2, lw=1, ls=(0, (4, 3)))
ax.text(xmax - 0.2, 101, "target 100", ha="right", va="bottom", color=INK2, fontsize=8.5)
ax.set_ylim(0, 120)
ax.set_ylabel("requests / target")
frame(ax, "Gateway signal counts requests, not failures: never reaches its target")

axes[-1].set_xlim(0, xmax)
axes[-1].set_xticks(range(0, xmax + 1, STEP_MIN))
axes[-1].set_xlabel("minutes since the load started (dotted: +4 users; blue: backend scale-out)")
fig.tight_layout()
fig.savefig(os.path.join(FIG, "fig5_timeline.png"), dpi=200)
print("figure written to", FIG)
