import matplotlib; matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib.patches import FancyBboxPatch, FancyArrowPatch

fig, ax = plt.subplots(figsize=(12.5, 8.4)); ax.set_xlim(0, 132); ax.set_ylim(0, 88); ax.axis("off")
GOLD, BLUE, GREEN, PURP = "#a07800", "#2b5d80", "#3a7d44", "#6b3a80"

def box(x, y, w, h, title, sub="", fc="#e8f1f8", ec=BLUE):
    ax.add_patch(FancyBboxPatch((x, y), w, h, boxstyle="round,pad=0.3,rounding_size=1.2", fc=fc, ec=ec, lw=1.6))
    ax.text(x+w/2, y+h-2.6, title, ha="center", va="center", fontsize=11, fontweight="bold")
    if sub: ax.text(x+w/2, y+(h-4.5)/2, sub, ha="center", va="center", fontsize=8.5, color="#333", linespacing=1.4)

def arrow(p, q, color, style="-|>", ls="-", rad=0.0):
    ax.add_patch(FancyArrowPatch(p, q, arrowstyle=style, mutation_scale=14, lw=1.6, color=color, ls=ls,
                                 connectionstyle=f"arc3,rad={rad}", shrinkA=0, shrinkB=0))

def mark(x, y, n, color):
    ax.text(x, y, str(n), ha="center", va="center", fontsize=9, fontweight="bold", color="white",
            bbox=dict(boxstyle="circle,pad=0.3", fc=color, ec="white", lw=1.2), zorder=5)

ax.text(66, 85.5, "TIDE: replicated control plane and gateway for simulated LLM inference", ha="center", fontsize=13.5, fontweight="bold")

# control plane
ax.add_patch(FancyBboxPatch((28, 55), 90, 25, boxstyle="round,pad=0.3,rounding_size=1.5", fc="#fdf6e3", ec=GOLD, lw=1.6, ls="--"))
ax.text(73, 77.6, "Control plane: 3 schedulers in one Raft group (hashicorp/raft)", ha="center", fontsize=10, fontweight="bold", color=GOLD)
box(32, 58, 18, 15, "scheduler s2", "follower", fc="#fffaf0", ec=GOLD)
box(58, 58, 18, 15, "scheduler s3", "follower", fc="#fffaf0", ec=GOLD)
box(90, 58, 24, 15, "scheduler s1", "LEADER: reconcile loop,\nnode failure detector", fc="#fff1b8", ec=GOLD)
arrow((50.6, 65.5), (57.4, 65.5), GOLD, style="<|-|>")
arrow((76.6, 65.5), (89.4, 65.5), GOLD, style="<|-|>"); mark(83, 68.5, 6, GOLD)

# data plane
box(2, 22, 20, 17, "Load generator", "replays trace window,\nwrites per-request CSV\n(TTFT, ITL, outcome)", fc="#eef6ec", ec=GREEN)
box(32, 17, 26, 26, "Gateway", "catalog cache:\nrefresh 500 ms, usable ≤ 2 s\n\npolicy: random | least_inflight\nstreams SSE, never retries")
box(94, 35, 22, 13, "Node agent A", "replica r1, generation g\nadmission + KV budget", fc="#f3e8f8", ec=PURP)
box(94, 15, 22, 13, "Node agent B", "replica r2, generation g\nadmission + KV budget", fc="#f3e8f8", ec=PURP)

arrow((22.3, 30.5), (31.7, 30.5), GREEN, style="<|-|>"); mark(27, 33.5, 1, GREEN)
arrow((54, 43.3), (95, 57.7), GOLD, ls="--"); mark(72, 52.5, 2, GOLD)
arrow((58.3, 36), (93.7, 41.5), BLUE); arrow((58.3, 24), (93.7, 21.5), BLUE)
mark(76, 38.8, 3, BLUE); mark(76, 22.8, 3, BLUE)
arrow((99, 48.3), (99, 57.7), PURP); mark(96.3, 53, 4, PURP)
arrow((109, 57.7), (109, 48.3), PURP); mark(111.8, 53, 5, PURP)
arrow((116.3, 23), (114.3, 64), PURP, style="<|-|>", rad=0.45); mark(124.5, 43, "4·5", PURP)

# legend
ax.add_patch(FancyBboxPatch((2, 1.5), 128, 11, boxstyle="round,pad=0.3,rounding_size=1", fc="#f7f7f7", ec="#bbb", lw=1))
items = [(1, GREEN, "Client request: POST /v1/generate, tokens stream back over SSE"),
         (2, GOLD, "Catalog: GET /v1/catalog on the leader every 500 ms (linearizable read)"),
         (3, BLUE, "Route: POST /v1/replicas/{id}/generate with X-Tide-Generation"),
         (4, PURP, "Heartbeat: agent → leader, POST /v1/heartbeat every 2 s"),
         (5, PURP, "Dispatch: leader → agent, PUT /v1/replicas/{id} (bind, start, stop)"),
         (6, GOLD, "Raft: log replication and leader election among s1, s2, s3")]
for i, (n, c, t) in enumerate(items):
    x = 5 + (i // 3) * 64; y = 10.3 - (i % 3) * 3.4
    mark(x, y, n, c); ax.text(x + 2.4, y, t, fontsize=8.6, va="center")
ax.text(66, -1.2, "7 processes on 7 EC2 instances. Safety does not depend on the gateway: the agent rejects any route or command that carries a stale generation.",
        ha="center", fontsize=8.3, color="#444")
fig.savefig("/Users/zhangjian/vscode/distribute_system/final-project/figures/architecture.png", dpi=170, bbox_inches="tight", facecolor="white")
