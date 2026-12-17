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
  ""|*[!A-Za-z0-9._-]*) echo "invalid version label: $VERSION" >&2; exit 1 ;;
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

echo "deployed $VERSION; https://43-153-79-19.sslip.io"
