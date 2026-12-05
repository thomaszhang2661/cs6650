#!/usr/bin/env python3
"""Fetch a ChaosArena run, save the raw JSON under runs/, and print a summary.

    python3 scripts/run_report.py <run_id> [--events]
"""
import json
import pathlib
import sys
import urllib.request

CA = "http://chaosarena-alb-1300766788.us-west-2.elb.amazonaws.com"

run_id = sys.argv[1]
show_events = "--events" in sys.argv
with urllib.request.urlopen(f"{CA}/runs/{run_id}", timeout=30) as r:
    d = json.load(r)

out = pathlib.Path(__file__).resolve().parent.parent / "runs"
out.mkdir(exist_ok=True)
# Keep the report but drop the email before saving it into the repo.
d.pop("email", None)
(out / f"{run_id}.json").write_text(json.dumps(d, indent=2))

print(f"{d['status']}  score={d.get('score')}  early_exit={d.get('early_exit')}")
for s in d.get("scenarios", []):
    m = s.get("metrics") or {}
    line = f"  {s['name']:<36} {s['status']:<8} {s.get('points_awarded')!s:>5}"
    if m:
        line += f"  p95={m.get('p95_ms')} p99={m.get('p99_ms')} err={m.get('error_rate')}"
    if s.get("extra"):
        line += f"  extra={json.dumps(s['extra'])}"
    print(line)
    if show_events or s["status"] not in ("PASSED", "PASS"):
        for e in s.get("events", []):
            if show_events or e.get("type") in ("VIOLATION", "ERROR", "FAIL"):
                print(f"      {e.get('t_ms'):>7} {e.get('type'):<10} {e.get('detail')}")
