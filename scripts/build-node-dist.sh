#!/usr/bin/env bash
# Build hub-hosted ag-node binaries for a release and write the manifest that
# lets the hub pick an update target:
#
#   dist/node/<version>/manifest.json
#   dist/node/<version>/agent-groups-<platform>
#
# Usage: scripts/build-node-dist.sh <version-label> [platform ...]
# Default platforms: linux-amd64 linux-arm64 darwin-amd64 darwin-arm64
#
# The hub serves these files from <dataDir>/node-dist/<version>/ (deploy.sh
# uploads dist/node/<version>/ when present). The web assets embedded in the
# binary come from the existing internal/hub/webdist/files build (`make web` /
# `make build`); run those first, or use `make node-dist VERSION=...` which
# depends on `web`.
set -euo pipefail

VERSION="${1:?usage: scripts/build-node-dist.sh <version-label> [platform ...]}"
shift || true

case "$VERSION" in
  ""|.|..|*[!A-Za-z0-9._-]*) echo "invalid version label: $VERSION" >&2; exit 1 ;;
esac

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

if [ "$#" -gt 0 ]; then
  PLATFORMS=("$@")
else
  PLATFORMS=(linux-amd64 linux-arm64 darwin-amd64 darwin-arm64)
fi

OUT="dist/node/$VERSION"
mkdir -p "$OUT"
# Remove artifacts from earlier runs so the manifest matches this build only.
rm -f -- "$OUT"/agent-groups-* "$OUT"/manifest.json

for platform in "${PLATFORMS[@]}"; do
  case "$platform" in
    linux-amd64)  goos=linux;  goarch=amd64 ;;
    linux-arm64)  goos=linux;  goarch=arm64 ;;
    darwin-amd64) goos=darwin; goarch=amd64 ;;
    darwin-arm64) goos=darwin; goarch=arm64 ;;
    *) echo "unsupported platform: $platform (want linux-amd64|linux-arm64|darwin-amd64|darwin-arm64)" >&2; exit 2 ;;
  esac
  echo "building node binary: $platform"
  GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 go build \
    -ldflags "-s -w -X main.version=$VERSION" \
    -o "$OUT/agent-groups-$platform" ./cmd/agent-groups
done

go run ./internal/nodedist/cmd/node-dist-manifest -dir "$OUT" -version "$VERSION"
echo "node distribution ready: $OUT (manifest.json + ${#PLATFORMS[@]} platform(s))"
