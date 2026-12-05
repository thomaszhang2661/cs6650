#!/bin/bash
# Build the linux binary, upload it to S3, and (with --restart) do a rolling
# restart of every instance over SSH so the ALB always has one healthy target.
#
#   BUCKET=<bucket> scripts/deploy.sh            # upload only (first deploy)
#   BUCKET=<bucket> scripts/deploy.sh --restart  # upload + rolling restart
set -euo pipefail
cd "$(dirname "$0")/.."
: "${BUCKET:?set BUCKET}"
KEY=${KEY:-$HOME/.ssh/hw2-key.pem}

mkdir -p bin
(cd src && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../bin/albumstore .)
aws s3 cp bin/albumstore "s3://$BUCKET/build/albumstore"

if [[ "${1:-}" == "--restart" ]]; then
  for ip in $(terraform -chdir=terraform output -json instance_ips | tr -d '[]"' | tr ',' ' '); do
    echo "== $ip"
    ssh -i "$KEY" -o StrictHostKeyChecking=no -o ConnectTimeout=10 "ec2-user@$ip" \
      "sudo aws s3 cp s3://$BUCKET/build/albumstore /opt/albumstore/albumstore.new && \
       sudo mv /opt/albumstore/albumstore.new /opt/albumstore/albumstore && \
       sudo chmod +x /opt/albumstore/albumstore && sudo systemctl restart albumstore"
    # wait until this instance answers before touching the next one
    for _ in $(seq 1 30); do
      ssh -i "$KEY" -o StrictHostKeyChecking=no "ec2-user@$ip" "curl -sf localhost:8080/health" && break
      sleep 1
    done
    sleep 12 # let the ALB mark it healthy again (2 checks x 5 s)
  done
fi
