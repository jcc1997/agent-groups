#!/usr/bin/env bash
# Single release build entry (called by `make release` and release.yml).
#
# Outputs (deterministic for a given version/commit/toolchain):
#   bin/agent-groups              linux/amd64 Hub binary with embedded web
#   bin/agent-groups.sha256       sha256sum-compatible checksum file
#   dist/node/<version>/...       hub-hosted node binaries + manifest.json
#   dist/build-info.json          version/commit/go target/flags/checksums
#
# All Go builds go through scripts/lib/gobuild.sh (same flags as local
# `make build` and `scripts/build-binary.sh`). No timestamps are embedded in
# the binary or the metadata, so the same inputs always produce the same bytes.
set -euo pipefail

ROOT="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

# shellcheck source=lib/sha256.sh
. "$ROOT/scripts/lib/sha256.sh"
# shellcheck source=lib/gobuild.sh
. "$ROOT/scripts/lib/gobuild.sh"

if [ $# -ne 1 ]; then
  echo "usage: scripts/build-release.sh <version-label>" >&2
  exit 2
fi
VERSION="$1"
case "$VERSION" in
  ""|"."|".."|*[!A-Za-z0-9._-]*)
    echo "invalid version label: $VERSION" >&2
    exit 1
    ;;
esac

COMMIT="${AG_BUILD_COMMIT:-}"
if [ -z "$COMMIT" ]; then
  COMMIT="$(git rev-parse --verify HEAD 2>/dev/null || true)"
fi
if [ -n "$COMMIT" ]; then
  case "$COMMIT" in
    *[!0-9a-f]*)
      echo "invalid AG_BUILD_COMMIT: $COMMIT" >&2
      exit 1
      ;;
  esac
  if [ "${#COMMIT}" -ne 40 ]; then
    echo "invalid AG_BUILD_COMMIT (want 40 hex characters): $COMMIT" >&2
    exit 1
  fi
fi

OUT="bin/agent-groups"
GOOS=linux GOARCH=amd64 ./scripts/build-binary.sh "$VERSION" "$OUT"

SHA="$(sha256_file "$OUT")"
SIZE="$(wc -c < "$OUT" | tr -d '[:space:]')"
printf '%s  %s\n' "$SHA" "$OUT" > "$OUT.sha256"

./scripts/build-node-dist.sh "$VERSION"

GO_VERSION="$(go env GOVERSION)"
LDFLAGS="$(ag_build_ldflags "$VERSION")"
ND_DIR="dist/node/$VERSION"
ND_MANIFEST="$ND_DIR/manifest.json"
ND_SHA="$(sha256_file "$ND_MANIFEST")"
if [ -n "$COMMIT" ]; then
  COMMIT_JSON="\"$COMMIT\""
else
  COMMIT_JSON="null"
fi

mkdir -p dist
# Deterministic metadata: no build timestamp; same inputs -> same file.
cat > dist/build-info.json <<EOF
{
  "version": "$VERSION",
  "commit": $COMMIT_JSON,
  "go_version": "$GO_VERSION",
  "target": {
    "goos": "linux",
    "goarch": "amd64",
    "cgo_enabled": false
  },
  "go_build_flags": [
    "-trimpath",
    "-buildvcs=false",
    "-ldflags",
    "$LDFLAGS"
  ],
  "binary": {
    "file": "$OUT",
    "sha256": "$SHA",
    "size": $SIZE
  },
  "node_dist": {
    "dir": "$ND_DIR",
    "manifest": "$ND_MANIFEST",
    "manifest_sha256": "$ND_SHA"
  }
}
EOF

echo "release ready: version=$VERSION commit=${COMMIT:-unknown} sha256=$SHA"
