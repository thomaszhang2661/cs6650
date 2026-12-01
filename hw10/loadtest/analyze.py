"""Analyze kvload CSVs: latency, staleness, read-write intervals, and the report charts.

Usage: python analyze.py results/local [--figs ../figures/local]

Staleness is judged from the client's own log, which has every write's start
time, acknowledgement time and the version the server assigned. For each read
(start time t, version v returned) on key k:

  stale (vs acked)   some write to k was acknowledged before t and has a
                     version > v. This is a violation of read-your-acked-writes;
                     with R+W > N it should never happen.
  in-window          some successful write to k was *issued* before t and has a
                     version > v, but none of those was acked before t. The read
                     landed inside an update window and saw the older value. This
                     is allowed (the write had not returned yet) and is what the
                     update window looks like from outside.

Reads are also split by who served them: the leader / the coordinator of the
latest write vs a follower / another node, since the assignment asks for stale
reads from followers and non-coordinator nodes.
"""

import argparse
import pathlib
import re

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402
import numpy as np  # noqa: E402
import pandas as pd  # noqa: E402

CONFIGS = ["lf-w5r1", "lf-w1r5", "lf-w3r3", "ll-w5r1"]
LABELS = {
    "lf-w5r1": "Leader-follower W=5 R=1",
    "lf-w1r5": "Leader-follower W=1 R=5",
    "lf-w3r3": "Leader-follower W=3 R=3",
    "ll-w5r1": "Leaderless W=5 R=1",
}
# categorical slots 1-4 of the reference palette (light mode), fixed order
COLORS = {"lf-w5r1": "#257de0", "lf-w1r5": "#f47230", "lf-w3r3": "#00b894", "ll-w5r1": "#f2a600"}
RATIOS = ["01", "10", "50", "90"]
TEXT, TEXT2, GRID = "#191919", "#666666", "#e6e6e6"
ENV = ""  # set from the run directory name, shown in chart titles

plt.rcParams.update({
    "font.size": 9, "axes.edgecolor": GRID, "axes.labelcolor": TEXT2, "xtick.color": TEXT2,
    "ytick.color": TEXT2, "axes.titlesize": 10, "axes.titlecolor": TEXT, "axes.grid": True,
    "grid.color": GRID, "grid.linewidth": 0.6, "axes.spines.top": False, "axes.spines.right": False,
    "legend.frameon": False, "figure.dpi": 150, "savefig.bbox": "tight",
})


def load(path: pathlib.Path) -> pd.DataFrame:
    df = pd.read_csv(path, keep_default_na=False, dtype={"value": str, "err": str})
    df["lat_ms"] = (df.end_us - df.start_us) / 1000.0
    df["ver"] = df.ver_counter * 16 + df.ver_node  # (counter, node) as one sortable int
    return df


def staleness(df: pd.DataFrame, mode: str) -> pd.DataFrame:
    """Adds columns to the read rows: stale_acked, in_window, gap_ms, served_by_writer."""
    reads = df[(df.op == "r") & (df.status.isin([200, 404]))].copy()
    writes = df[(df.op == "w") & (df.status == 201)]
    reads["stale_acked"] = False
    reads["in_window"] = False
    reads["gap_ms"] = np.nan
    reads["served_by_writer"] = False
    reads["future"] = False
    reads.loc[reads.status == 404, "ver"] = 0
    prefill_max = 1 * 16 + 15  # prefill writes have counter 1 (any node)
    for key, rk in reads.groupby("key"):
        wk = writes[writes.key == key]
        if wk.empty:
            reads.loc[rk.index, "future"] = rk.ver.to_numpy() > prefill_max
            continue
        t = rk.start_us.to_numpy()
        v = rk.ver.to_numpy()
        # writes by issue time: running max version and the latest one's node
        ws = wk.sort_values("start_us")
        ws_t, ws_v = ws.start_us.to_numpy(), np.maximum.accumulate(ws.ver.to_numpy())
        i = np.searchsorted(ws_t, t, side="left") - 1  # last write issued before the read
        has = i >= 0
        issued_max = np.where(has, ws_v[np.clip(i, 0, None)], -1)
        gap = np.where(has, (t - ws_t[np.clip(i, 0, None)]) / 1000.0, np.nan)
        writer = np.where(has, ws.node.to_numpy()[np.clip(i, 0, None)], -1)
        # writes by ack time: running max version
        wa = wk.sort_values("end_us")
        wa_t, wa_v = wa.end_us.to_numpy(), np.maximum.accumulate(wa.ver.to_numpy())
        j = np.searchsorted(wa_t, t, side="left") - 1
        acked_max = np.where(j >= 0, wa_v[np.clip(j, 0, None)], -1)

        # sanity check: a version that had not even been issued when the read
        # finished can only be left over from an earlier run (must be 0)
        k = np.searchsorted(ws_t, rk.end_us.to_numpy(), side="right") - 1
        issued_by_end = np.where(k >= 0, ws_v[np.clip(k, 0, None)], -1)
        reads.loc[rk.index, "future"] = v > np.maximum(issued_by_end, prefill_max)

        stale_acked = v < acked_max
        reads.loc[rk.index, "stale_acked"] = stale_acked
        reads.loc[rk.index, "in_window"] = (~stale_acked) & (v < issued_max)
        reads.loc[rk.index, "gap_ms"] = gap
        reads.loc[rk.index, "served_by_writer"] = rk.node.to_numpy() == writer
    if mode == "lf":
        reads["primary"] = reads.node == 0  # the leader
    else:
        reads["primary"] = reads.served_by_writer  # coordinator of the latest write to the key
    return reads


def node_stats(path: pathlib.Path) -> dict:
    """Sum of the per-node /stats counters saved after the run."""
    import json
    keys = {"sleep_overruns_100ms": "sleep_overruns", "out_of_order_replicas_ignored": "out_of_order",
            "replicas_fenced_old_epoch": "fenced", "replication_failures": "repl_failures"}
    out = {v: np.nan for v in keys.values()}
    if path.exists():
        rows = [json.loads(line) for line in path.read_text().splitlines() if line.strip()]
        out = {v: int(sum(r.get(k, 0) for r in rows)) for k, v in keys.items()}
    return out


def pct(a, q):
    return float(np.percentile(a, q)) if len(a) else float("nan")


def summarize(run_dir: pathlib.Path):
    rows, data = [], {}
    for cfg in CONFIGS:
        for ratio in RATIOS:
            path = run_dir / f"{cfg}_w{ratio}.csv"
            if not path.exists():
                continue
            df = load(path)
            mode = cfg.split("-")[0]
            reads = staleness(df, mode)
            writes = df[df.op == "w"]
            span_s = (df.end_us.max() - df.start_us.min()) / 1e6
            sec = reads[~reads.primary]
            rlat, wlat = reads.lat_ms.to_numpy(), writes.lat_ms.to_numpy()
            multi = reads[reads.replicas > 1]
            rows.append({
                "config": cfg, "writes_pct": int(ratio),
                "reads": len(reads), "writes": len(writes),
                "errors": int(((df.status >= 500) | (df.err != "")).sum()),
                "throughput": round(len(df) / span_s, 1),
                "read_p50": pct(rlat, 50), "read_p95": pct(rlat, 95), "read_p99": pct(rlat, 99), "read_max": float(rlat.max()) if len(rlat) else np.nan,
                "write_p50": pct(wlat, 50), "write_p95": pct(wlat, 95), "write_p99": pct(wlat, 99), "write_max": float(wlat.max()) if len(wlat) else np.nan,
                "secondary_reads": len(sec),
                "stale_acked": int(reads.stale_acked.sum()),
                "stale_acked_secondary": int(sec.stale_acked.sum()),
                "in_window": int(reads.in_window.sum()),
                "in_window_secondary": int(sec.in_window.sum()),
                "in_window_primary": int(reads[reads.primary].in_window.sum()),
                "in_window_secondary_pct": 100.0 * sec.in_window.mean() if len(sec) else np.nan,
                "diverged_pct": 100.0 * multi.diverged.mean() if len(multi) else np.nan,
                "gap_le_1200ms_pct": 100.0 * (reads.gap_ms <= 1200).mean(),
                "gap_p50": float(np.nanmedian(reads.gap_ms)),
                "future_versions": int(reads.future.sum()),
                **node_stats(run_dir / f"{cfg}_w{ratio}.stats.jsonl"),
            })
            data[(cfg, ratio)] = (reads, writes)
    return pd.DataFrame(rows), data


def log_bins(lo, hi, n=60):
    return np.logspace(np.log10(lo), np.log10(hi), n)


def step_hist(ax, x, bins, cfg, label):
    if len(x) == 0:
        return
    h, edges = np.histogram(x, bins=bins)
    h = np.where(h > 0, 100.0 * h / len(x), np.nan)  # percent of that config's requests; empty bins not drawn
    ax.step(edges[:-1], h, where="post", linewidth=1.6, color=COLORS[cfg], label=label)


def ratio_figure(data, summary, ratio, out):
    fig, axes = plt.subplots(1, 3, figsize=(13, 3.6))
    titles = ["Read latency", "Write latency", "Read − last write on same key"]
    for ax, title in zip(axes, titles):
        ax.set_title(title, loc="left")
        ax.set_xscale("log")
        ax.set_yscale("log")
        ax.set_ylabel("% of requests (log)")
    rb, wb, gb = log_bins(0.05, 3000, 90), log_bins(0.05, 3000, 150), log_bins(0.05, 60000, 80)
    for cfg in CONFIGS:
        if (cfg, ratio) not in data:
            continue
        reads, writes = data[(cfg, ratio)]
        s = summary[(summary.config == cfg) & (summary.writes_pct == int(ratio))].iloc[0]
        step_hist(axes[0], reads.lat_ms, rb, cfg, f"{LABELS[cfg]}  p50 {s.read_p50:.1f} · p99 {s.read_p99:.1f} ms")
        step_hist(axes[1], writes.lat_ms, wb, cfg, f"{LABELS[cfg]}  p50 {s.write_p50:.0f} · p99 {s.write_p99:.0f} ms")
        step_hist(axes[2], reads.gap_ms.dropna(), gb, cfg, LABELS[cfg])
    axes[0].set_xlabel("ms (log)")
    axes[1].set_xlabel("ms (log)")
    axes[2].set_xlabel("ms since the last write to that key was issued (log)\nshaded: ≤ 1.2 s, i.e. inside one W=5 write's update window")
    axes[2].axvspan(0.05, 1200, color="#f2f2f2", zorder=0)
    axes[0].set_xlim(0.1, 3000)
    axes[1].set_xlim(0.1, 3000)
    axes[2].set_xlim(0.05, 60000)
    for ax in axes[:2]:
        ax.legend(loc="upper center", bbox_to_anchor=(0.5, -0.2), fontsize=7.5, ncol=1)
    axes[2].legend(loc="upper center", bbox_to_anchor=(0.5, -0.2), fontsize=7.5, ncol=2)
    fig.suptitle(f"{int(ratio)}% writes / {100 - int(ratio)}% reads  ·  {ENV}", x=0.01, ha="left", fontsize=12, color=TEXT)
    fig.savefig(out)
    plt.close(fig)


def tail_figure(data, out):
    """CCDF (P[latency > x]) on log-log axes: the long tail is the part that stays high on the right."""
    fig, axes = plt.subplots(2, 4, figsize=(13, 5.6), sharex="row", sharey=True)
    for c, ratio in enumerate(RATIOS):
        for r, kind in enumerate(["reads", "writes"]):
            ax = axes[r, c]
            ax.set_xscale("log")
            ax.set_yscale("log")
            if r == 0:
                ax.set_title(f"{int(ratio)}% writes", loc="left")
            if c == 0:
                ax.set_ylabel(f"{kind}: P(latency > x)")
            for cfg in CONFIGS:
                if (cfg, ratio) not in data:
                    continue
                x = np.sort((data[(cfg, ratio)][0] if r == 0 else data[(cfg, ratio)][1]).lat_ms.to_numpy())
                if len(x) == 0:
                    continue
                y = 1.0 - np.arange(len(x)) / len(x)
                ax.plot(x, y, color=COLORS[cfg], linewidth=1.6, label=LABELS[cfg])
            ax.set_xlabel("ms (log)")
            ax.set_ylim(1e-4, 1.5)
    handles, labels = axes[0, 0].get_legend_handles_labels()
    fig.legend(handles, labels, loc="lower center", ncol=4, bbox_to_anchor=(0.5, -0.04))
    fig.suptitle(f"Latency tails (complementary CDF)  ·  {ENV}", x=0.01, ha="left", fontsize=12, color=TEXT)
    fig.tight_layout(rect=(0, 0.03, 1, 0.96))
    fig.savefig(out)
    plt.close(fig)


def window_figure(summary, out):
    """In-window reads from followers / non-coordinators, % of those reads, per config and ratio."""
    fig, ax = plt.subplots(figsize=(8, 3.4))
    width = 0.2
    x = np.arange(len(RATIOS))
    for i, cfg in enumerate(CONFIGS):
        s = summary[summary.config == cfg].set_index("writes_pct").reindex([int(r) for r in RATIOS])
        bars = ax.bar(x + (i - 1.5) * (width + 0.01), s.in_window_secondary_pct, width, color=COLORS[cfg], label=LABELS[cfg])
        for b, v in zip(bars, s.in_window_secondary_pct):
            ax.text(b.get_x() + b.get_width() / 2, v, f"{v:.0f}" if v >= 1 else f"{v:.1f}", ha="center", va="bottom", fontsize=7, color=TEXT2)
    ax.set_xticks(x, [f"{int(r)}% writes" for r in RATIOS])
    ax.set_ylabel("% of follower / non-coordinator reads")
    ax.set_title(f"Reads that saw an older value while a newer write was in flight  ·  {ENV}", loc="left")
    ax.grid(axis="x", visible=False)
    ax.legend(fontsize=7.5, loc="upper left")
    fig.savefig(out)
    plt.close(fig)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("run_dir")
    ap.add_argument("--figs", default=None)
    a = ap.parse_args()
    run_dir = pathlib.Path(a.run_dir)
    global ENV
    ENV = {"aws": "AWS EC2 (us-west-2)", "local": "local cluster"}.get(run_dir.name, run_dir.name)
    figs = pathlib.Path(a.figs or run_dir / "figures")
    figs.mkdir(parents=True, exist_ok=True)
    summary, data = summarize(run_dir)
    summary.to_csv(run_dir / "summary.csv", index=False)
    with pd.option_context("display.width", 250, "display.max_columns", 40):
        print(summary.round(1).to_string(index=False))
    for ratio in RATIOS:
        if any((c, ratio) in data for c in CONFIGS):
            ratio_figure(data, summary, ratio, figs / f"latency_w{ratio}.png")
    tail_figure(data, figs / "latency_tails.png")
    window_figure(summary, figs / "in_window_reads.png")
    print("figures in", figs)


if __name__ == "__main__":
    main()
