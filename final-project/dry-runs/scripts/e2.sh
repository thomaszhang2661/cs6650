#!/bin/bash
# Native E2 dry run, DESIGN.md §12: least_inflight, fresh cluster every run,
# all of 2x r_E1 first then 8x; within a rate replicas 2 4 2 4 2 4; seed 42+rep.
set -u
E=/private/tmp/claude-501/s/163301878061/scratchpad/e2
SRC=/private/tmp/claude-501/s/163301878061/scratchpad/e1/src
CFG=$E/tide.yaml
cd "$SRC"
log() { echo "[$(date -u +%H:%M:%S)] $*"; }
stop_all() {
  for f in "$E"/*.pid; do [ -f "$f" ] && kill "$(cat "$f")" 2>/dev/null; done; sleep 2
  for f in "$E"/*.pid; do [ -f "$f" ] && kill -9 "$(cat "$f")" 2>/dev/null; rm -f "$f"; done
}
trap stop_all EXIT
leader() {
  for p in 8101 8102 8103; do
    curl -sf -m 1 "http://127.0.0.1:$p/v1/state" | python3 -c \
      'import json,sys; sys.exit(0 if json.load(sys.stdin)["raft"]["role"]=="leader" else 1)' 2>/dev/null && { echo $p; return; }
  done
}
for spec in "2x 0.25" "8x 1"; do
  set -- $spec; rname=$1; rate=$2
  for rep in 1 2 3; do
    for n in 2 4; do
      seed=$((42 + rep)); run="e2-least_inflight-r$n-$rname-none-rep$rep"; out="$E/results/$run.csv"
      [ -f "$out" ] && { log "skip $run"; continue; }
      stop_all; rm -rf "$E/raft"; mkdir -p "$E/logs/$run"
      for id in s1 s2 s3; do "$E/bin/scheduler" -config "$CFG" -id $id > "$E/logs/$run/$id.log" 2>&1 & echo $! > "$E/$id.pid"; done
      for nd in node-a node-b; do "$E/bin/agent" -config "$CFG" -node $nd > "$E/logs/$run/$nd.log" 2>&1 & echo $! > "$E/$nd.pid"; done
      "$E/bin/gateway" -config "$CFG" -policy least_inflight -seed $seed > "$E/logs/$run/gateway.log" 2>&1 & echo $! > "$E/gateway.pid"
      L=""; for _ in $(seq 1 120); do L=$(leader); [ -n "$L" ] && break; sleep 0.5; done
      [ -z "$L" ] && { log "no leader for $run"; exit 1; }
      curl -sf -m 5 -X POST -H 'Content-Type: application/json' -d "{\"replicas\": $n}" "http://127.0.0.1:$L/v1/desired" >/dev/null
      t0=$(python3 -c 'import time;print(time.time())')
      k=0; for _ in $(seq 1 120); do
        k=$(curl -sf -m 2 "http://127.0.0.1:$L/v1/catalog" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["replicas"]))' 2>/dev/null || echo 0)
        [ "$k" -ge "$n" ] && break; sleep 0.5
      done
      [ "$k" -ge "$n" ] || { log "only $k of $n ready for $run"; exit 1; }
      ready_s=$(python3 -c "import time;print(round(time.time()-$t0,1))")
      curl -sf -m 2 "http://127.0.0.1:$L/v1/catalog" > "$E/logs/$run/catalog-at-start.json"
      log "run $run (leader :$L, $k ready after ${ready_s}s, rate $rate, seed $seed)"
      sleep 10
      "$E/bin/replay" -config "$CFG" -rate "$rate" -out "$out" -run-id "$run" -metrics-addr "" \
        -label experiment=e2 -label policy=least_inflight -label "replicas=$n" -label "rate_name=$rname" \
        -label "rep=$rep" -label "seed=$seed" -label fault=none -label "ready_replicas=$k" > "$E/logs/$run/replay.log" 2>&1 \
        || log "replay exited non-zero for $run"
      log "finished $run"
    done
  done
done
stop_all; trap - EXIT
python3 analysis/summarize.py "$E/results" --out "$E/summary"
log "e2 done"
