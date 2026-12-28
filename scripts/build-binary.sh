#!/usr/bin/env bash
# Build one agent-groups binary with the shared reproducible flags
# (scripts/lib/gobuild.sh). GOOS/GOARCH come from the environment and default
# to the host for local builds; release builds pass linux/amd64 explicitly.
#
# Usage: [GOOS=...] [GOARCH=...] scripts/build-binary.sh <version> <output>
set -euo pipefail

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib/gobuild.sh
. "$SCRIPT_DIR/lib/gobuild.sh"

if [ $# -ne 2 ]; then
  echo "usage: scripts/build-binary.sh <version> <output>" >&2
  exit 2
fi
VERSION="$1"
OUT="$2"

cd "$SCRIPT_DIR/.."
GOOS="${GOOS:-$(go env GOOS)}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
ag_go_build "$GOOS" "$GOARCH" "$VERSION" "$OUT"
echo "built $OUT (GOOS=$GOOS GOARCH=$GOARCH CGO_ENABLED=0 version=$VERSION)"
