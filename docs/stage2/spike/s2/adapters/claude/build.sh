#!/usr/bin/env bash
# Build the S2 spike adapter for Claude Code (stdlib-only Go, no network needed).
# Produces ./adapter next to this script.
set -euo pipefail
cd "$(dirname "$0")"

export CGO_ENABLED=0
go build -trimpath -buildvcs=false -o adapter .

echo "built $(pwd)/adapter"
