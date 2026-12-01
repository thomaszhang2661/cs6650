#!/usr/bin/env bash
# Run the 16 load tests: {LF W5R1, LF W1R5, LF W3R3, Leaderless W5R1} x {1,10,50,90}% writes.
# Usage: LF_NODES=... LL_NODES=... OUT=loadtest/results/local scripts/run-all.sh
set -euo pipefail
cd "$(dirname "$0")/.."
: "${LF_NODES:?}" "${LL_NODES:?}"
OUT=${OUT:-loadtest/results/local}
DURATION=${DURATION:-60s}
RATE=${RATE:-200}
KVLOAD=${KVLOAD:-bin/kvload}
mkdir -p "$OUT"
for ratio in ${RATIOS:-0.01 0.10 0.50 0.90}; do
  pct=$(printf "%02d" "$(echo "$ratio*100/1" | bc)")
  for cfg in ${CONFIGS:-lf-w5r1 lf-w1r5 lf-w3r3 ll-w5r1}; do
    mode=${cfg%%-*}; wr=${cfg#*-}; w=${wr:1:1}; r=${wr:3:1}
    nodes=$LF_NODES; [ "$mode" = ll ] && nodes=$LL_NODES
    echo "== $cfg writes=$ratio"
    "$KVLOAD" -mode "$mode" -nodes "$nodes" -w "$w" -r "$r" -write-ratio "$ratio" \
      -rate "$RATE" -duration "$DURATION" -keys 200 -zipf-s 1.2 -seed 42 \
      -out "$OUT/${cfg}_w${pct}.csv" | tee "$OUT/${cfg}_w${pct}.txt"
    # per-node counters for this run (reset by kvload at the start), incl. host-noise diagnostics
    for u in ${nodes//,/ }; do curl -s "$u/stats"; done > "$OUT/${cfg}_w${pct}.stats.jsonl"
  done
done
