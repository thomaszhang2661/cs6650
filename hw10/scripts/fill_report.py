"""Fill the {{TABLE_*}} and TurboQuant placeholders in REPORT.md from summary.csv (no hand-copied numbers)."""
import pathlib
import numpy as np
import pandas as pd

root = pathlib.Path(__file__).resolve().parent.parent
aws = pd.read_csv(root / "loadtest/results/aws/summary.csv")
loc = pd.read_csv(root / "loadtest/results/local/summary.csv")
NAMES = {"lf-w5r1": "LF W5R1", "lf-w1r5": "LF W1R5", "lf-w3r3": "LF W3R3", "ll-w5r1": "Leaderless W5R1"}
ORDER = list(NAMES)


def means(env):
    out = {}
    for cfg in ORDER:
        for w in [1, 10, 50, 90]:
            d = pd.read_csv(root / f"loadtest/results/{env}/{cfg}_w{w:02d}.csv", keep_default_na=False)
            out[(cfg, w)] = ((d.end_us - d.start_us) / 1000).mean()
    return out


m = means("aws")
rows = ["| Writes | Configuration | Read p50 | Read p99 | Write p50 | Write p99 | Mean per op |", "|---|---|---|---|---|---|---|"]
for w in [1, 10, 50, 90]:
    best = min(ORDER[:3], key=lambda c: m[(c, w)])
    for cfg in ORDER:
        s = aws[(aws.config == cfg) & (aws.writes_pct == w)].iloc[0]
        mean = f"{m[(cfg, w)]:.1f} ms"
        if cfg == best:
            mean = f"**{mean}**"
        rows.append(f"| {w}% | {NAMES[cfg]} | {s.read_p50:.1f} ms | {s.read_p99:.1f} ms | {s.write_p50:.0f} ms | {s.write_p99:.0f} ms | {mean} |")
lat = "\n".join(rows) + "\n\n*Bold: the lowest mean among the three leader-follower configurations at that mix.*"

K, S, LAM = 200, 1.2, 200.0
p = (1 + np.arange(K)) ** -S
p /= p.sum()
pred = {w: (p * (1 - np.exp(-LAM * (w / 100) * p * 1.2))).sum() * 100 for w in [1, 10, 50, 90]}
meas = {w: aws[aws.writes_pct == w].gap_le_1200ms_pct.mean() for w in [1, 10, 50, 90]}
gap = "\n".join([
    "| Writes | 1% | 10% | 50% | 90% |", "|---|---|---|---|---|",
    "| predicted: reads within 1.2 s of a write to the same key | " + " | ".join(f"{pred[w]:.1f}%" for w in pred) + " |",
    "| measured (AWS, mean over the 4 configurations) | " + " | ".join(f"{meas[w]:.1f}%" for w in meas) + " |",
])

rows = ["| Writes | Configuration | Follower reads | Stale (vs acked) | In-window | In-window, % of follower reads | Diverged (R>1) |", "|---|---|---|---|---|---|---|"]
for w in [1, 10, 50, 90]:
    for cfg in ORDER:
        s = aws[(aws.config == cfg) & (aws.writes_pct == w)].iloc[0]
        div = "—" if np.isnan(s.diverged_pct) else f"{s.diverged_pct:.1f}%"
        rows.append(f"| {w}% | {NAMES[cfg]} | {s.secondary_reads} | **{s.stale_acked}** | {s.in_window_secondary} | {s.in_window_secondary_pct:.1f}% | {div} |")
stale = "\n".join(rows)

rows = ["| Writes | Configuration | In-window % (AWS / local) | Read p99 ms (AWS / local) | Write p99 ms (AWS / local) | Sleep overruns (AWS / local) |", "|---|---|---|---|---|---|"]
for w in [1, 10, 50, 90]:
    for cfg in ORDER:
        a = aws[(aws.config == cfg) & (aws.writes_pct == w)].iloc[0]
        b = loc[(loc.config == cfg) & (loc.writes_pct == w)].iloc[0]
        rows.append(f"| {w}% | {NAMES[cfg]} | {a.in_window_secondary_pct:.1f} / {b.in_window_secondary_pct:.1f} | {a.read_p99:.1f} / {b.read_p99:.1f} | {a.write_p99:.0f} / {b.write_p99:.0f} | {a.sleep_overruns} / {b.sleep_overruns} |")
env = "\n".join(rows) + f"\n\nStale reads vs acknowledged writes: **{aws.stale_acked.sum()}** of {aws.reads.sum():,} reads on AWS and **{loc.stale_acked.sum()}** of {loc.reads.sum():,} locally. Errors: {aws.errors.sum()} and {loc.errors.sum()}."

tq = (root / "TURBOQUANT.md").read_text().split("\n---\n", 1)
intro = tq[0].split("\n", 2)[2].strip()  # drop the title and author lines
body = tq[1].replace("\n## ", "\n### ")
turbo = intro + "\n\n" + body.strip()

rep = root / "REPORT.md"
s = rep.read_text()
for k, v in {"{{TABLE_LAT}}": lat, "{{TABLE_GAP}}": gap, "{{TABLE_STALE}}": stale, "{{TABLE_ENV}}": env, "<!--TURBOQUANT-->": turbo}.items():
    assert k in s, k
    s = s.replace(k, v)
rep.write_text(s)
print("filled")
