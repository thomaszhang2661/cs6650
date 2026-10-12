import csv
import json
import statistics as st
from collections import defaultdict

import matplotlib.pyplot as plt

BASE = 162881  # bytes in one copy of Hamlet

# Single machine: read + count time per run, grouped by size multiple.
local = defaultdict(list)
with open("local-results.csv") as f:
    for row in csv.DictReader(f):
        x = int(row["bytes"]) // BASE
        local[x].append(float(row["read_ms"]) + float(row["count_ms"]))

# ECS: one JSON object per run, grouped by size multiple.
ecs = defaultdict(list)
with open("ecs-size.jsonl") as f:
    for line in f:
        r = json.loads(line)
        x = sum(r["split"]["sizes"]) // BASE
        ecs[x].append(r)

sizes = sorted(set(local) & set(ecs))
mb = [x * BASE / 1e6 for x in sizes]
labels = [f"x{x}" for x in sizes]


def med(x, key):
    return st.median(r[key] for r in ecs[x])


local_med = [st.median(local[x]) for x in sizes]
ecs_med = [med(x, "total_ms") for x in sizes]

# Figure 1: runtime vs input size.
plt.figure(figsize=(7, 4.5))
plt.plot(mb, local_med, "o-", label="Single machine (laptop, 1 core)")
plt.plot(mb, ecs_med, "s-", label="MapReduce on ECS (3 mappers x 0.25 vCPU)")
plt.xscale("log")
plt.yscale("log")
plt.xlabel("Input size (MB)")
plt.ylabel("Runtime (ms, median of 5 runs)")
plt.title("Runtime vs input size")
plt.legend()
plt.grid(True, which="both", alpha=0.3)
plt.tight_layout()
plt.savefig("fig1_runtime_vs_size.png", dpi=150)

# Figure 2: where the ECS time goes.
split = [med(x, "split_ms") for x in sizes]
mapm = [med(x, "map_ms") for x in sizes]
red = [med(x, "reduce_ms") for x in sizes]
plt.figure(figsize=(7, 4.5))
plt.bar(labels, split, label="split")
plt.bar(labels, mapm, bottom=split, label="map (3 in parallel)")
plt.bar(labels, red, bottom=[a + b for a, b in zip(split, mapm)], label="reduce")
plt.xlabel("Input size (multiples of Hamlet)")
plt.ylabel("Time (ms, median)")
plt.title("ECS runtime breakdown by phase")
plt.legend()
plt.tight_layout()
plt.savefig("fig2_phase_breakdown.png", dpi=150)

# Figure 3: load balance across mappers at the largest size.
big = ecs[sizes[-1]]
n = len(big[0]["maps"])
idx = [f"mapper {i}" for i in range(n)]
mb_chunk = [big[0]["maps"][i]["bytes"] / 1e6 for i in range(n)]
words = [big[0]["maps"][i]["words"] / 1e6 for i in range(n)]
read = [st.median(r["maps"][i]["read_ms"] for r in big) for i in range(n)]
comp = [st.median(r["maps"][i]["compute_ms"] for r in big) for i in range(n)]
write = [st.median(r["maps"][i]["write_ms"] for r in big) for i in range(n)]

fig, ax = plt.subplots(1, 3, figsize=(11, 3.8))
ax[0].bar(idx, mb_chunk)
ax[0].set_title("Chunk size (MB)")
ax[1].bar(idx, words)
ax[1].set_title("Words (millions)")
ax[2].bar(idx, read, label="read S3")
ax[2].bar(idx, comp, bottom=read, label="compute")
ax[2].bar(idx, write, bottom=[a + b for a, b in zip(read, comp)], label="write S3")
ax[2].set_title("Server-side time (ms, median)")
ax[2].legend(fontsize=8)
fig.suptitle(f"Load balance across mappers (input x{sizes[-1]})")
fig.tight_layout()
fig.savefig("fig3_load_balance.png", dpi=150)

# Figure 4: slowdown ratio.
ratio = [e / l for e, l in zip(ecs_med, local_med)]
plt.figure(figsize=(7, 4.5))
plt.plot(mb, ratio, "o-")
plt.axhline(1, color="gray", linestyle="--", label="break-even")
plt.xscale("log")
plt.xlabel("Input size (MB)")
plt.ylabel("ECS time / single-machine time")
plt.title("Distributed slowdown shrinks as input grows")
plt.legend()
plt.grid(True, which="both", alpha=0.3)
plt.tight_layout()
plt.savefig("fig4_slowdown_ratio.png", dpi=150)

# Summary table for the writeup.
print(f"{'size':>6} {'MB':>7} {'local':>8} {'ecs':>8} {'ratio':>6} {'split':>7} {'map':>7} {'reduce':>7}")
for i, x in enumerate(sizes):
    print(f"{labels[i]:>6} {mb[i]:7.1f} {local_med[i]:8.0f} {ecs_med[i]:8.0f} "
          f"{ratio[i]:6.2f} {split[i]:7.0f} {mapm[i]:7.0f} {red[i]:7.0f}")