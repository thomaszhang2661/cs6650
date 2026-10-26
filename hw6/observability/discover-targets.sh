#!/usr/bin/env bash
# Point Prometheus at every running task of the ECS service.
#
# Behind the ALB (Part III) a scrape of http://<alb>/metrics lands on a random
# task each time, mixing counters from different tasks into nonsense. So
# Prometheus scrapes each task directly by its public IP instead. This script
# looks up those IPs and writes them to targets/ecs.json, which Prometheus
# re-reads on its own (file-based service discovery).
#
# Usage (from this directory, with AWS credentials set):
#   ./discover-targets.sh           # write the targets once
#   ./discover-targets.sh --watch   # refresh every 15 s, to follow scaling events
#   ./discover-targets.sh --local   # target the app container from docker compose
#
# CLUSTER and SERVICE default to the names Terraform creates.
set -euo pipefail

CLUSTER=${CLUSTER:-product-search-cluster}
SERVICE=${SERVICE:-product-search}
PORT=${PORT:-8080}
OUT="$(dirname "$0")/targets/ecs.json"

write_targets() { # $1 = JSON; write via a temp file so Prometheus never reads half a file
  printf '%s\n' "$1" > "$OUT.tmp" && mv "$OUT.tmp" "$OUT"
}

discover() {
  local arns
  arns=$(aws ecs list-tasks --cluster "$CLUSTER" --service-name "$SERVICE" \
    --desired-status RUNNING --query 'taskArns' --output text)
  if [[ -z "$arns" || "$arns" == "None" ]]; then
    write_targets '[]'
    echo "$(date +%T) no running tasks"
    return
  fi

  # task ID and network interface of each task, one "id eni" pair per line
  local pairs
  pairs=$(aws ecs describe-tasks --cluster "$CLUSTER" --tasks $arns \
    --query "tasks[].[taskArn, attachments[0].details[?name=='networkInterfaceId'].value | [0]]" \
    --output text | awk '{ n = split($1, a, "/"); print a[n], $2 }')

  # public IP of each network interface, one "eni ip" pair per line
  local ips
  ips=$(aws ec2 describe-network-interfaces \
    --network-interface-ids $(awk '$2 != "None" { print $2 }' <<<"$pairs") \
    --query 'NetworkInterfaces[].[NetworkInterfaceId, Association.PublicIp]' --output text)

  # join on the ENI and emit one target group per task, labeled with its task ID
  local json
  json=$(awk -v port="$PORT" '
    NR == FNR { ip[$1] = $2; next }
    ($2 in ip) && ip[$2] != "None" {
      printf "%s{\"targets\":[\"%s:%s\"],\"labels\":{\"task\":\"%s\"}}", sep, ip[$2], port, substr($1, 1, 8)
      sep = ","
    }' <(echo "$ips") <(echo "$pairs"))
  write_targets "[$json]"
  echo "$(date +%T) $(grep -o '"task"' <<<"$json" | wc -l | tr -d ' ') task(s): $(grep -o '[0-9.]*:'"$PORT" <<<"$json" | tr '\n' ' ')"
}

case "${1:-}" in
  --local)
    write_targets "[{\"targets\":[\"app:$PORT\"],\"labels\":{\"task\":\"local\"}}]"
    echo "targeting the local app container"
    ;;
  --watch)
    while true; do discover || echo "$(date +%T) lookup failed, keeping previous targets"; sleep 15; done
    ;;
  *)
    discover
    ;;
esac
