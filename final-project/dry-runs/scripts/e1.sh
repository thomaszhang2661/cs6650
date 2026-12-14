#!/bin/bash
# Native (no Docker) E1 dry run, DESIGN.md §12: 2 replicas, rate r_E1 = 0.125,
# order R L R L R L, seed 42 + rep with rep = 1, 2, 3. One fresh cluster for the
# first run; between runs only the gateway restarts, after both agents are idle.
set -u
E=/private/tmp/claude-501/s/163301878061/scratchpad/e1
CFG=$E/tide.yaml
RATE=0.125
cd "$E/src"
log() { echo "[$(date -u +%H:%M:%S)] $*"; }

kill_pid() { [ -f "$E/$1.pid" ] && { kill "$(cat "$E/$1.pid")" 2>/dev/null; sleep 1; kill -9 "$(cat "$E/$1.pid")" 2>/dev/null; rm -f "$E/$1.pid"; }; }
stop_all() { for p in gateway node-a node-b s1 s2 s3; do kill_pid $p; done; }
trap stop_all EXIT

leader() {
  for p in 8101 8102 8103; do
    curl -sf -m 1 "http://127.0.0.1:$p/v1/state" | python3 -c \
      'import json,sys; sys.exit(0 if json.load(sys.stdin)["raft"]["role"]=="leader" else 1)' 2>/dev/null && { echo $p; return; }
  done
}
agents_active() {  # total active sequences on both agents
  for p in 8201 8202; do curl -sf -m 2 "http://127.0.0.1:$p/v1/replicas"; echo; done |
    python3 -c 'import json,sys; print(sum(r["active"] for l in sys.stdin if l.strip() for r in json.loads(l)))'
}
start_gateway() {  # POLICY SEED RUN
  "$E/bin/gateway" -config "$CFG" -policy "$1" -seed "$2" > "$E/logs/$3.gateway.log" 2>&1 & echo $! > "$E/gateway.pid"
}

# ---- fresh cluster, once ----
stop_all; rm -rf "$E/raft"
for id in s1 s2 s3; do "$E/bin/scheduler" -config "$CFG" -id $id > "$E/logs/$id.log" 2>&1 & echo $! > "$E/$id.pid"; done
for n in node-a node-b; do "$E/bin/agent" -config "$CFG" -node $n > "$E/logs/$n.log" 2>&1 & echo $! > "$E/$n.pid"; done
L=""; for _ in $(seq 1 120); do L=$(leader); [ -n "$L" ] && break; sleep 0.5; done
[ -z "$L" ] && { log "no leader"; exit 1; }
curl -sf -m 5 -X POST -H 'Content-Type: application/json' -d '{"replicas": 2}' "http://127.0.0.1:$L/v1/desired" >/dev/null
n=0; for _ in $(seq 1 120); do
  n=$(curl -sf -m 2 "http://127.0.0.1:$L/v1/catalog" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["replicas"]))' 2>/dev/null || echo 0)
  [ "$n" -ge 2 ] && break; sleep 0.5
done
[ "$n" -ge 2 ] || { log "only $n replicas ready"; exit 1; }
curl -sf -m 2 "http://127.0.0.1:$L/v1/catalog" > "$E/results/catalog-at-start.json"
log "fresh cluster ready (leader :$L), idle 10 s"
sleep 10

for rep in 1 2 3; do
  for policy in random least_inflight; do
    seed=$((42 + rep))
    run="e1-$policy-r2-1x-none-rep$rep"
    out="$E/results/$run.csv"
    [ -f "$out" ] && { log "skip $run"; continue; }
    kill_pid gateway
    a=1; for _ in $(seq 1 120); do a=$(agents_active); [ "$a" = 0 ] && break; sleep 0.5; done
    [ "$a" = 0 ] || log "warning: agents still have $a active sequences"
    start_gateway "$policy" "$seed" "$run"
    sleep 1.5   # > catalog_refresh_ms, so the gateway has the catalog
    log "run $run (seed $seed)"
    "$E/bin/replay" -config "$CFG" -rate "$RATE" -out "$out" -run-id "$run" -metrics-addr "" \
      -label experiment=e1 -label "policy=$policy" -label replicas=2 -label rate_name=1x \
      -label "rep=$rep" -label "seed=$seed" -label fault=none > "$E/logs/$run.replay.log" 2>&1 \
      || log "replay exited non-zero for $run"
    log "finished $run"
  done
done
stop_all; trap - EXIT
python3 analysis/summarize.py "$E/results" --out "$E/summary"
log "e1 done"
