#!/bin/bash
# Native E3 dry run, DESIGN.md §12: 2 replicas (one per node), r_E3 = 0.125,
# requests scheduled in the first 240 s (-limit 172), fault at t = 60 s,
# order a b c a b c a b c, seed 42+rep. a = leader kill / least_inflight,
# b = agent node-a kill / least_inflight, c = agent node-a kill / random.
set -u
E=/private/tmp/claude-501/s/163301878061/scratchpad/e3
SRC=/private/tmp/claude-501/s/163301878061/scratchpad/e1/src
CFG=$E/tide.yaml; RATE=0.125; LIMIT=172; FAULT_AT=60
cd "$SRC"
log() { echo "[$(date -u +%H:%M:%S)] $*"; }
now_ms() { python3 -c 'import time; print(int(time.time()*1000))'; }
stop_all() {
  for f in "$E"/*.pid; do [ -f "$f" ] && kill "$(cat "$f")" 2>/dev/null; done; sleep 2
  for f in "$E"/*.pid; do [ -f "$f" ] && kill -9 "$(cat "$f")" 2>/dev/null; rm -f "$f"; done
}
trap stop_all EXIT
port_of() { case $1 in s1) echo 8101;; s2) echo 8102;; s3) echo 8103;; esac; }
leader_id() {
  for id in s1 s2 s3; do
    curl -sf -m 1 "http://127.0.0.1:$(port_of $id)/v1/state" | python3 -c \
      'import json,sys; sys.exit(0 if json.load(sys.stdin)["raft"]["role"]=="leader" else 1)' 2>/dev/null && { echo $id; return; }
  done
}
start_sched() { "$E/bin/scheduler" -config "$CFG" -id $1 >> "$LOGD/$1.log" 2>&1 & echo $! > "$E/$1.pid"; }
start_agent() { "$E/bin/agent" -config "$CFG" -node $1 >> "$LOGD/$1.log" 2>&1 & echo $! > "$E/$1.pid"; }

for rep in 1 2 3; do
  for spec in "leader least_inflight" "agent least_inflight" "agent random"; do
    set -- $spec; fault=$1; policy=$2; seed=$((42 + rep))
    run="e3-$policy-r2-1x-$fault-rep$rep"; out="$E/results/$run.csv"
    [ -f "$out" ] && { log "skip $run"; continue; }
    stop_all; rm -rf "$E/raft"; LOGD="$E/logs/$run"; mkdir -p "$LOGD"
    for id in s1 s2 s3; do start_sched $id; done
    for nd in node-a node-b; do start_agent $nd; done
    "$E/bin/gateway" -config "$CFG" -policy $policy -seed $seed > "$LOGD/gateway.log" 2>&1 & echo $! > "$E/gateway.pid"
    L=""; for _ in $(seq 1 120); do L=$(leader_id); [ -n "$L" ] && break; sleep 0.5; done
    [ -z "$L" ] && { log "no leader for $run"; exit 1; }
    curl -sf -m 5 -X POST -H 'Content-Type: application/json' -d '{"replicas": 2}' "http://127.0.0.1:$(port_of $L)/v1/desired" >/dev/null
    k=0; for _ in $(seq 1 120); do
      k=$(curl -sf -m 2 "http://127.0.0.1:$(port_of $L)/v1/catalog" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["replicas"]))' 2>/dev/null || echo 0)
      [ "$k" -ge 2 ] && break; sleep 0.5
    done
    [ "$k" -ge 2 ] || { log "only $k ready for $run"; exit 1; }
    nodes=$(curl -sf -m 2 "http://127.0.0.1:$(port_of $L)/v1/catalog" | python3 -c 'import json,sys; print(" ".join(sorted(r["node_id"] for r in json.load(sys.stdin)["replicas"])))')
    [ "$nodes" = "node-a node-b" ] || log "warning: replicas not one per node: $nodes"
    sleep 10
    ev="$E/results/$run.events.jsonl"; ck="$E/results/$run.checker.jsonl"; rm -f "$ev"
    "$E/bin/checker" -config "$CFG" -out "$ck" > "$LOGD/checker.log" 2>&1 & ckpid=$!
    log "run $run (leader $L, seed $seed)"
    "$E/bin/replay" -config "$CFG" -rate $RATE -limit $LIMIT -out "$out" -run-id "$run" -metrics-addr "" \
      -label experiment=e3 -label "policy=$policy" -label replicas=2 -label rate_name=1x \
      -label "rep=$rep" -label "seed=$seed" -label "fault=$fault" > "$LOGD/replay.log" 2>&1 & rpid=$!
    sleep $FAULT_AT
    if [ $fault = leader ]; then who=$(leader_id); else who=node-a; fi
    kill -9 "$(cat "$E/$who.pid")"; t=$(now_ms); rm -f "$E/$who.pid"
    printf '{"event":"kill","kind":"%s","target":"%s","wall_ts":%s}\n' $fault $who $t >> "$ev"
    log "killed $fault $who at $t"
    wait $rpid || log "replay exited non-zero for $run"
    kill $ckpid 2>/dev/null; wait $ckpid 2>/dev/null
    python3 - "$out.meta.json" "$t" <<'PY'
import json, sys
p, t = sys.argv[1], sys.argv[2]
m = json.load(open(p)); m.setdefault("labels", {})["fault_unix_ms"] = t
json.dump(m, open(p, "w"), indent=2)
PY
    # Bring the killed process back and check it rejoins.
    t2=$(now_ms)
    case $who in s*) start_sched $who ;; *) start_agent $who ;; esac
    printf '{"event":"restart","kind":"%s","target":"%s","wall_ts":%s}\n' $fault $who $t2 >> "$ev"
    sleep 8
    if [ $fault = leader ]; then
      role=$(curl -sf -m 2 "http://127.0.0.1:$(port_of $who)/v1/state" | python3 -c 'import json,sys; print(json.load(sys.stdin)["raft"]["role"])')
      log "restarted $who: role=$role"
    else
      L=$(leader_id)
      st=$(curl -sf -m 2 "http://127.0.0.1:$(port_of $L)/v1/state" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(" ".join(n+"="+v["status"] for n,v in sorted(d["state"]["nodes"].items())))' 2>/dev/null)
      log "restarted $who: $st"
    fi
    "$E/bin/checker" -analyze "$ck" -events "$ev" -replicas 2 > "$E/results/$run.recovery.json" 2>"$LOGD/analyze.err" || log "checker reports violations for $run"
    log "finished $run: $(cat "$E/results/$run.recovery.json")"
  done
done
stop_all; trap - EXIT
python3 analysis/summarize.py "$E/results" --out "$E/summary"
log "e3 done"
