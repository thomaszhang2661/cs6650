#!/usr/bin/env bash
# Start both 5-node clusters as local processes (no Docker needed).
#   leader-follower: http://127.0.0.1:9000 (leader) .. 9004
#   leaderless:      http://127.0.0.1:9100 .. 9104
# Usage: scripts/local-cluster.sh start|stop
set -euo pipefail
cd "$(dirname "$0")/.."
BIN=bin/kvstore
LOGS=${LOGS:-/tmp/kvstore-logs}
case "${1:-start}" in
start)
  (cd src && GOWORK=off go build -o ../$BIN .)
  mkdir -p "$LOGS"
  LF=$(for i in 0 1 2 3 4; do printf "http://127.0.0.1:900%d," $i; done); LF=${LF%,}
  LL=$(for i in 0 1 2 3 4; do printf "http://127.0.0.1:910%d," $i; done); LL=${LL%,}
  for i in 0 1 2 3 4; do
    MODE=leader-follower NODE_ID=$i LEADER_ID=0 PEERS=$LF PORT=900$i $BIN >"$LOGS/lf$i.log" 2>&1 &
    MODE=leaderless      NODE_ID=$i            PEERS=$LL PORT=910$i $BIN >"$LOGS/ll$i.log" 2>&1 &
  done
  sleep 1
  curl -sf http://127.0.0.1:9000/health && curl -sf http://127.0.0.1:9100/health
  echo "LF_NODES=$LF"; echo "LL_NODES=$LL" ;;
stop)
  pkill -f "$BIN" || true ;;
esac
