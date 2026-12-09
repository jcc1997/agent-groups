#!/usr/bin/env bash
# Build the S2 Pi adapter (Go stdlib only; local pi install is spawned at runtime).
set -euo pipefail
cd "$(dirname "$0")"
go build -trimpath -buildvcs=false -o adapter .
echo "built: $(pwd)/adapter"
