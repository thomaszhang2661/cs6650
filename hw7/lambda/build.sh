#!/usr/bin/env bash
# Build the Lambda for the provided.al2 custom runtime: a static Linux binary
# named bootstrap. Terraform zips build/bootstrap and uploads it.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p build
GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags lambda.norpc -trimpath -ldflags="-s -w" -o build/bootstrap .
echo "built $(pwd)/build/bootstrap"
