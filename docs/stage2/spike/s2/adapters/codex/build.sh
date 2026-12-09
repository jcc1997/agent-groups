#!/bin/sh
# Build the S2 Codex adapter (Go standard library only).
set -eu
cd "$(dirname "$0")"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o adapter .
echo "built $(pwd)/adapter"
