#!/usr/bin/env bash
# Deploy a built Linux agent-groups binary to the v1 host over SSH.
# Usage: scripts/deploy.sh <version-label>   (run after `make build VERSION=...`)
#
# Required: bin/agent-groups, SSH access to DEPLOY_HOST, systemd unit already
# installed on the host (deploy/agent-groups-hub.service). The script switches
# /opt/agent-groups/current atomically, snapshots the data dir, restarts the
# service, checks /api/v1/health, and rolls back the binary on failure.
set -euo pipefail

VERSION="${1:?usage: scripts/deploy.sh <version-label>}"
HOST="${DEPLOY_HOST:-43.153.79.19}"
USER="${DEPLOY_USER:-root}"
SSH_KEY="${DEPLOY_SSH_KEY:-$HOME/.ssh/deploy_key}"
REMOTE_ROOT="${DEPLOY_ROOT:-/opt/agent-groups}"
DATA_DIR="${DEPLOY_DATA_DIR:-/var/lib/agent-groups}"
BIN="${DEPLOY_BIN:-bin/agent-groups}"
HEALTH_URL="${DEPLOY_HEALTH_URL:-http://127.0.0.1:4517/api/v1/health}"

case "$VERSION" in
  ""|.|..|*[!A-Za-z0-9._-]*) echo "invalid version label: $VERSION" >&2; exit 1 ;;
esac
[ -x "$BIN" ] || { echo "built binary not found: $BIN (run make build first)" >&2; exit 1; }
[ -f "$SSH_KEY" ] || { echo "SSH key not found: $SSH_KEY" >&2; exit 1; }

SSH_OPTS=(-i "$SSH_KEY" -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=15)
TARGET="$USER@$HOST"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
RELEASE="${STAMP}-${VERSION}"
REMOTE_RELEASE="$REMOTE_ROOT/releases/$RELEASE"

echo "deploying $VERSION ($(sha256sum "$BIN" | cut -d' ' -f1)) to $TARGET:$REMOTE_RELEASE"

# Preflight: directories, data backup, release dir. Never print tokens/keys.
ssh "${SSH_OPTS[@]}" "$TARGET" "set -euo pipefail; mkdir -p '$REMOTE_ROOT/releases' '$DATA_DIR' /var/backups/agent-groups; chmod 700 '$DATA_DIR'; mkdir -p '$REMOTE_RELEASE'; if [ -n \"\$(find '$DATA_DIR' -mindepth 1 -maxdepth 1 -print -quit 2>/dev/null)\" ]; then tar -C '$(dirname "$DATA_DIR")' -czf '/var/backups/agent-groups/data-${STAMP}.tgz' '$(basename "$DATA_DIR")'; fi; (ls -1t /var/backups/agent-groups/data-*.tgz 2>/dev/null | tail -n +11 | xargs -r rm -f) || true"

scp -i "$SSH_KEY" -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=15 \
  "$BIN" "$TARGET:$REMOTE_RELEASE/agent-groups.new"

ssh "${SSH_OPTS[@]}" "$TARGET" "bash -s -- '$VERSION' '$REMOTE_ROOT' '$REMOTE_RELEASE' '$DATA_DIR' '$HEALTH_URL'" <<'REMOTE'
set -euo pipefail
VERSION="$1"
REMOTE_ROOT="$2"
RELEASE_DIR="$3"
DATA_DIR="$4"
HEALTH_URL="$5"
CURRENT="$REMOTE_ROOT/current"

prev=""
if [ -L "$CURRENT" ]; then prev="$(readlink -f "$CURRENT" || true)"; fi

chmod 755 "$RELEASE_DIR/agent-groups.new"
mv -f "$RELEASE_DIR/agent-groups.new" "$RELEASE_DIR/agent-groups"
ln -sfn "$RELEASE_DIR" "$REMOTE_ROOT/current.next"
mv -Tf "$REMOTE_ROOT/current.next" "$CURRENT"

systemctl daemon-reload
systemctl enable agent-groups-hub >/dev/null 2>&1 || true
systemctl restart agent-groups-hub

ok=0
for _ in $(seq 1 45); do
  body="$(curl -fsS --max-time 2 "$HEALTH_URL" 2>/dev/null || true)"
  if printf '%s' "$body" | grep -Fq "\"version\":\"$VERSION\""; then ok=1; break; fi
  sleep 1
done

if [ "$ok" != 1 ]; then
  echo "health check failed for $VERSION" >&2
  journalctl -u agent-groups-hub -n 30 --no-pager >&2 || true
  if [ -n "$prev" ] && [ -d "$prev" ]; then
    ln -sfn "$prev" "$CURRENT"
    systemctl restart agent-groups-hub
    echo "rolled back binary to $prev" >&2
  fi
  exit 1
fi
echo "health OK: version=$VERSION"

# Keep current + previous + three newer releases.
(ls -1dt "$REMOTE_ROOT/releases"/* 2>/dev/null | tail -n +6 | while read -r d; do
  if [ "$d" != "$prev" ]; then rm -rf "$d"; fi
done) || true
REMOTE

# Optional hub-hosted node distribution: when dist/node/<version>/manifest.json
# was built for this release (scripts/build-node-dist.sh / `make node-dist`),
# upload it to <DATA_DIR>/node-dist/<version>/ so nodes can self-update from
# the hub. Absent dist/ keeps the previous binary-only deploy behavior.
NODE_DIST_ROOT="${DEPLOY_NODE_DIST_ROOT:-dist/node}"
DIST_DIR="$NODE_DIST_ROOT/$VERSION"
if [ -f "$DIST_DIR/manifest.json" ]; then
  echo "uploading node-dist $VERSION to $TARGET:$DATA_DIR/node-dist/$VERSION"
  ARCHIVE_PATH="$(mktemp "${TMPDIR:-/tmp}/ag-node-dist.XXXXXX")"
  trap 'rm -f "$ARCHIVE_PATH"' EXIT
  tar -C "$DIST_DIR" -czf "$ARCHIVE_PATH" .
  REMOTE_ARCHIVE="/tmp/agent-groups-node-dist-${RELEASE}.tgz"
  scp -i "$SSH_KEY" -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=15 \
    "$ARCHIVE_PATH" "$TARGET:$REMOTE_ARCHIVE"
  ssh "${SSH_OPTS[@]}" "$TARGET" "bash -s -- '$VERSION' '$DATA_DIR' '$REMOTE_ARCHIVE'" <<'NODEDIST'
set -euo pipefail
VERSION="$1"
DATA_DIR="$2"
ARCHIVE="$3"
DEST="$DATA_DIR/node-dist"
STAGE="$DEST/.staging-$VERSION-$$"
OLD="$DEST/.old-$VERSION-$$"
trap 'rm -f "$ARCHIVE"; rm -rf "$STAGE"' EXIT
mkdir -p "$DEST"
chmod 700 "$DEST"
rm -rf "$STAGE" "$OLD"
mkdir -p "$STAGE"
tar -xzf "$ARCHIVE" -C "$STAGE"
chmod 755 "$STAGE"/agent-groups-* 2>/dev/null || true
chmod 644 "$STAGE/manifest.json"
# Replace only this version dir; other published versions remain available.
if [ -d "$DEST/$VERSION" ]; then mv "$DEST/$VERSION" "$OLD"; fi
if ! mv "$STAGE" "$DEST/$VERSION"; then
  if [ -d "$OLD" ]; then mv "$OLD" "$DEST/$VERSION"; fi
  echo "failed to publish node-dist $VERSION; previous tree restored" >&2
  exit 1
fi
rm -rf "$OLD"
test -f "$DEST/$VERSION/manifest.json"
echo "node-dist installed: $DEST/$VERSION"
NODEDIST
  rm -f "$ARCHIVE_PATH"
  trap - EXIT
else
  echo "node-dist for $VERSION not found under $NODE_DIST_ROOT (skipping node update artifacts)"
fi

echo "deployed $VERSION; https://43-153-79-19.sslip.io"
