#!/bin/bash
# Native (no Docker) pilot: DESIGN.md §12. 2 replicas, random, seed 42,
# fresh cluster per rate, same steps as one() in scripts/run_matrix.sh.
set -u
P=/private/tmp/claude-501/s/163301878061/scratchpad/pilot
REPO=/private/tmp/claude-501/s/163301878061/scratchpad/mergecheck
CFG=$P/tide.yaml
RATES=${RATES:-"0.0625 0.125 0.25 0.5 1"}
cd "$REPO"
log() { echo "[$(date -u +%H:%M:%S)] $*"; }

stop_all() {
  for f in "$P"/*.pid; do [ -f "$f" ] && kill "$(cat "$f")" 2>/dev/null; done
  sleep 2
  for f in "$P"/*.pid; do [ -f "$f" ] && kill -9 "$(cat "$f")" 2>/dev/null; rm -f "$f"; done
}
trap stop_all EXIT

leader() {
  for p in 8101 8102 8103; do
    curl -sf -m 1 "http://127.0.0.1:$p/v1/state" | python3 -c \
      'import json,sys; sys.exit(0 if json.load(sys.stdin)["raft"]["role"]=="leader" else 1)' 2>/dev/null && { echo $p; return; }
  done
}

for r in $RATES; do
  run="pilot-random-r2-$r-none-rep0"
  out="$P/results/$run.csv"
  [ -f "$out" ] && { log "skip $run"; continue; }
  stop_all
  rm -rf "$P/raft"
  mkdir -p "$P/logs/$run"
  for id in s1 s2 s3; do
    "$P/bin/scheduler" -config "$CFG" -id $id > "$P/logs/$run/$id.log" 2>&1 & echo $! > "$P/$id.pid"
  done
  for n in node-a node-b; do
    "$P/bin/agent" -config "$CFG" -node $n > "$P/logs/$run/$n.log" 2>&1 & echo $! > "$P/$n.pid"
  done
  "$P/bin/gateway" -config "$CFG" -policy random -seed 42 > "$P/logs/$run/gateway.log" 2>&1 & echo $! > "$P/gateway.pid"

  L=""; for _ in $(seq 1 120); do L=$(leader); [ -n "$L" ] && break; sleep 0.5; done
  [ -z "$L" ] && { log "no leader for $run"; exit 1; }
  curl -sf -m 5 -X POST -H 'Content-Type: application/json' -d '{"replicas": 2}' "http://127.0.0.1:$L/v1/desired" >/dev/null
  n=0; for _ in $(seq 1 240); do
    n=$(curl -sf -m 2 "http://127.0.0.1:$L/v1/catalog" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["replicas"]))' 2>/dev/null || echo 0)
    [ "$n" -ge 2 ] && break; sleep 0.5
  done
  [ "$n" -ge 2 ] || { log "only $n replicas ready for $run"; exit 1; }
  sleep 1.5
  log "run $run (leader :$L)"
  "$P/bin/replay" -config "$CFG" -rate "$r" -out "$out" -run-id "$run" -metrics-addr "" \
    -label experiment=pilot -label policy=random -label replicas=2 -label "rate_name=$r" \
    -label rep=0 -label seed=42 -label fault=none > "$P/logs/$run/replay.log" 2>&1 \
    || log "replay exited non-zero for $run"
  log "finished $run"
done
stop_all
trap - EXIT
python3 analysis/summarize.py "$P/results" --out "$P/summary"
log "pilot done"
