#!/usr/bin/env bash
# Deploy a built Linux agent-groups binary to the v1 host over SSH.
# Usage: scripts/deploy.sh <version-label>   (run after `make build VERSION=...`)
#
# Entry boundary: routine releases go ONLY through GitHub Actions
# (.github/workflows/release.yml: ancestry -> verify -> build -> deploy).
# This local script is an emergency fallback for incidents/rollback only; it
# needs Boss authorization and must not be used for routine releases.
# See docs/engineering/release.md "发布" and docs/engineering/runbook.md §6.
#
# Required: bin/agent-groups, SSH access to DEPLOY_HOST, systemd unit already
# installed on the host (deploy/agent-groups-hub.service), and the sqlite3 CLI
# on the host (consistent pre-deploy DB backup). Flow:
#   1. preflight remote dirs + sqlite3 check; upload the binary into a new
#      release directory (production untouched)
#   2. consistent backup right before switching (scripts/backup-data.sh
#      streamed over stdin: sqlite3 online backup of hub.db + file data +
#      backup-manifest.txt, sha256 sidecar, 0700/0600 permissions, keep 10);
#      any backup failure aborts the deploy BEFORE current is switched
#   3. atomically switch current, restart, poll /api/v1/health
#   4. on health failure: if the DB schema user_version changed (migration
#      ran), do NOT auto-rollback; stop the service and print recovery steps.
#      If schema is unchanged, switch current back to the previous release,
#      restart, and verify health.
#   5. upload node-dist when dist/node/<version>/manifest.json exists
set -euo pipefail

echo "note: scripts/deploy.sh is a local emergency fallback only; routine releases use .github/workflows/release.yml"

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib/sha256.sh
. "$SCRIPT_DIR/lib/sha256.sh"

VERSION="${1:?usage: scripts/deploy.sh <version-label>}"
HOST="${DEPLOY_HOST:-43.153.79.19}"
USER="${DEPLOY_USER:-root}"
SSH_KEY="${DEPLOY_SSH_KEY:-$HOME/.ssh/deploy_key}"
REMOTE_ROOT="${DEPLOY_ROOT:-/opt/agent-groups}"
DATA_DIR="${DEPLOY_DATA_DIR:-/var/lib/agent-groups}"
BIN="${DEPLOY_BIN:-bin/agent-groups}"
HEALTH_URL="${DEPLOY_HEALTH_URL:-http://127.0.0.1:4517/api/v1/health}"
BACKUP_DIR="${DEPLOY_BACKUP_DIR:-/var/backups/agent-groups}"
SQLITE3_BIN="${DEPLOY_SQLITE3:-sqlite3}"
HEALTH_TIMEOUT="${DEPLOY_HEALTH_TIMEOUT:-45}"

case "$VERSION" in
  ""|.|..|*[!A-Za-z0-9._-]*) echo "invalid version label: $VERSION" >&2; exit 1 ;;
esac
[ -x "$BIN" ] || { echo "built binary not found: $BIN (run make build first)" >&2; exit 1; }
[ -f "$SSH_KEY" ] || { echo "SSH key not found: $SSH_KEY" >&2; exit 1; }
case "$HEALTH_TIMEOUT" in
  ''|*[!0-9]*|0) echo "invalid DEPLOY_HEALTH_TIMEOUT: $HEALTH_TIMEOUT" >&2; exit 1 ;;
esac

SSH_OPTS=(-i "$SSH_KEY" -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=15)
SCP_OPTS=(-i "$SSH_KEY" -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=15)
TARGET="$USER@$HOST"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
RELEASE="${STAMP}-${VERSION}"
REMOTE_RELEASE="$REMOTE_ROOT/releases/$RELEASE"

BIN_SHA="$(sha256_file "$BIN")"
echo "deploying $VERSION (sha256=$BIN_SHA) to $TARGET:$REMOTE_RELEASE"

# 1) Preflight: directories, sqlite3 dependency, release dir. Production is
# not touched here; no backup or binary is uploaded when a check fails.
ssh "${SSH_OPTS[@]}" "$TARGET" \
  "bash -s -- '$REMOTE_ROOT' '$DATA_DIR' '$BACKUP_DIR' '$REMOTE_RELEASE' '$SQLITE3_BIN'" <<'PREFLIGHT'
set -euo pipefail
REMOTE_ROOT="$1"
DATA_DIR="$2"
BACKUP_DIR="$3"
RELEASE_DIR="$4"
SQLITE3_BIN="$5"
mkdir -p "$REMOTE_ROOT/releases" "$DATA_DIR" "$BACKUP_DIR"
chmod 700 "$DATA_DIR" "$BACKUP_DIR" 2>/dev/null || true
if ! command -v "$SQLITE3_BIN" >/dev/null 2>&1; then
  echo "ERROR: sqlite3 CLI ('$SQLITE3_BIN') is required on the Hub host for a consistent SQLite backup before deploy." >&2
  echo "Install it on the host (e.g. apt-get install -y sqlite3) and rerun; see docs/engineering/runbook.md §2/§4." >&2
  echo "Deployment aborted before any change." >&2
  exit 1
fi
mkdir -p "$RELEASE_DIR"
PREFLIGHT

# 2) Upload binary into the new release directory (current still points to the
# previous release; nothing is live until step 3). Clean up the unlinked
# release dir if the upload fails.
if ! scp "${SCP_OPTS[@]}" "$BIN" "$TARGET:$REMOTE_RELEASE/agent-groups.new"; then
  echo "ERROR: uploading $BIN failed; production unchanged." >&2
  ssh "${SSH_OPTS[@]}" "$TARGET" "rm -rf '$REMOTE_RELEASE'" 2>/dev/null || true
  exit 1
fi

# 3) Consistent backup right before switching. backup-data.sh + the portable
# sha256 helper are streamed over stdin so the host needs no repo checkout.
# Any failure here aborts the deploy and removes the unlinked release dir;
# current and the data dir stay untouched.
BACKUP_OUT=""
if ! BACKUP_OUT="$( { cat "$SCRIPT_DIR/lib/sha256.sh"; cat "$SCRIPT_DIR/backup-data.sh"; } \
      | ssh "${SSH_OPTS[@]}" "$TARGET" \
          "bash -s -- '$DATA_DIR' '$BACKUP_DIR' '$STAMP' '$SQLITE3_BIN'" )"; then
  if [ -n "$BACKUP_OUT" ]; then printf '%s\n' "$BACKUP_OUT" >&2; fi
  echo "ERROR: pre-deploy backup failed; deployment aborted BEFORE switching current. Production is unchanged." >&2
  ssh "${SSH_OPTS[@]}" "$TARGET" "rm -rf '$REMOTE_RELEASE'" 2>/dev/null || true
  exit 1
fi
if [ -n "$BACKUP_OUT" ]; then printf '%s\n' "$BACKUP_OUT"; fi
bk_archive="$(printf '%s\n' "$BACKUP_OUT" | sed -n 's/^backup_archive=//p' | tail -n 1)"
bk_sha="$(printf '%s\n' "$BACKUP_OUT" | sed -n 's/^backup_sha256=//p' | tail -n 1)"
bk_schema="$(printf '%s\n' "$BACKUP_OUT" | sed -n 's/^schema_user_version=//p' | tail -n 1)"
echo "backup: archive=${bk_archive:-none} sha256=${bk_sha:-none} schema_user_version=${bk_schema:-unknown}"

# 4) Switch binary, restart, health check. On failure: roll back only when the
# DB schema did not move; if schema changed, stop and ask for manual recovery.
ssh "${SSH_OPTS[@]}" "$TARGET" \
  "bash -s -- '$VERSION' '$REMOTE_ROOT' '$REMOTE_RELEASE' '$DATA_DIR' '$HEALTH_URL' '$bk_archive' '$bk_sha' '$SQLITE3_BIN' '$HEALTH_TIMEOUT'" <<'REMOTE'
set -euo pipefail
VERSION="$1"
REMOTE_ROOT="$2"
RELEASE_DIR="$3"
DATA_DIR="$4"
HEALTH_URL="$5"
BACKUP_ARCHIVE="$6"
BACKUP_SHA256="$7"
SQLITE3_BIN="${8:-sqlite3}"
HEALTH_TIMEOUT="${9:-45}"
CURRENT="$REMOTE_ROOT/current"
SWITCHED=0

cleanup() {
  rc=$?
  if [ "$SWITCHED" != 1 ] && [ -n "${RELEASE_DIR:-}" ] && [ -d "$RELEASE_DIR" ]; then
    rm -rf "$RELEASE_DIR"
  fi
  exit "$rc"
}
trap cleanup EXIT

prev=""
if [ -L "$CURRENT" ]; then prev="$(readlink -f "$CURRENT" || true)"; fi

# Pre-switch schema version (live DB, read with sqlite3; abort before touching
# current if it cannot be determined).
if [ -f "$DATA_DIR/hub.db" ]; then
  pre_version="$("$SQLITE3_BIN" "$DATA_DIR/hub.db" ".timeout 5000" "PRAGMA user_version;" 2>/dev/null || true)"
  case "$pre_version" in
    ''|*[!0-9]*)
      echo "ERROR: cannot read schema user_version from $DATA_DIR/hub.db before switching; deployment aborted, current untouched." >&2
      exit 1
      ;;
  esac
else
  pre_version="0"
fi
echo "pre-deploy schema user_version=$pre_version"

chmod 755 "$RELEASE_DIR/agent-groups.new"
mv -f "$RELEASE_DIR/agent-groups.new" "$RELEASE_DIR/agent-groups"
ln -sfn "$RELEASE_DIR" "$REMOTE_ROOT/current.next"
mv -Tf "$REMOTE_ROOT/current.next" "$CURRENT"
SWITCHED=1

restart_ok=0
if systemctl daemon-reload \
  && { systemctl enable agent-groups-hub >/dev/null 2>&1 || true; } \
  && systemctl restart agent-groups-hub; then
  restart_ok=1
fi

ok=0
if [ "$restart_ok" = 1 ]; then
  i=1
  while [ "$i" -le "$HEALTH_TIMEOUT" ]; do
    body="$(curl -fsS --max-time 2 "$HEALTH_URL" 2>/dev/null || true)"
    if printf '%s' "$body" | grep -Fq "\"version\":\"$VERSION\""; then ok=1; break; fi
    i=$((i + 1))
    sleep 1
  done
fi

if [ "$ok" != 1 ]; then
  echo "health check failed for $VERSION" >&2
  journalctl -u agent-groups-hub -n 30 --no-pager >&2 || true

  post_known=1
  post_version="$pre_version"
  if [ -f "$DATA_DIR/hub.db" ]; then
    q="$("$SQLITE3_BIN" "$DATA_DIR/hub.db" ".timeout 5000" "PRAGMA user_version;" 2>/dev/null || true)"
    case "$q" in
      ''|*[!0-9]*) post_known=0 ;;
      *) post_version="$q" ;;
    esac
  fi

  if [ "$post_known" != 1 ] || [ "$post_version" != "$pre_version" ]; then
    # Migration ran (or schema state is unknown): never switch back to an
    # older binary against a newer schema, and never overwrite the database.
    echo "DATA MIGRATED: database schema moved from v$pre_version to v${post_version:-unknown} (or could not be read)." >&2
    echo "Refusing automatic binary rollback: the previous binary cannot open the migrated database." >&2
    systemctl stop agent-groups-hub >/dev/null 2>&1 || true
    cat >&2 <<GUIDANCE
ACTION REQUIRED - manual recovery (service stopped by deploy.sh):
  - new release now at current: $RELEASE_DIR (version $VERSION)
  - previous release (incompatible with migrated DB): ${prev:-<none>}
  - pre-deploy backup: ${BACKUP_ARCHIVE:-none} (sha256 ${BACKUP_SHA256:-none})
  - database schema: pre-deploy v$pre_version, now v${post_version:-unknown}
Do NOT switch current back to an old binary against this database and do NOT overwrite the DB automatically.
Choose one path with Boss approval (docs/engineering/runbook.md §6.3, §7):
  1) Forward fix: deploy a compatible fixed release (or keep current at $RELEASE_DIR), then:
       systemctl start agent-groups-hub
  2) Restore pre-deploy data, then run the old binary:
       systemctl stop agent-groups-hub
       scripts/restore-backup.sh ${BACKUP_ARCHIVE:-<archive>} $DATA_DIR --force
       ln -sfn ${prev:-<previous-release>} $CURRENT
       systemctl start agent-groups-hub
     (restoring loses data written after the snapshot; verify /api/v1/health afterwards.)
GUIDANCE
    exit 1
  fi

  if [ -n "$prev" ] && [ -d "$prev" ]; then
    ln -sfn "$prev" "$CURRENT"
    systemctl restart agent-groups-hub || true
    prev_name="${prev##*/}"
    prev_label="${prev_name#*-}"
    ok2=0
    j=1
    while [ "$j" -le "$HEALTH_TIMEOUT" ]; do
      body2="$(curl -fsS --max-time 2 "$HEALTH_URL" 2>/dev/null || true)"
      if printf '%s' "$body2" | grep -Fq "\"version\":\"$prev_label\""; then ok2=1; break; fi
      j=$((j + 1))
      sleep 1
    done
    if [ "$ok2" = 1 ]; then
      echo "schema unchanged (v$pre_version); rolled back binary to $prev (health OK: version=$prev_label)" >&2
    else
      echo "schema unchanged (v$pre_version); switched current back to $prev but health verification failed for version $prev_label; check journalctl -u agent-groups-hub -n 100" >&2
    fi
  else
    echo "schema unchanged (v$pre_version) but no previous release is available to roll back to; current remains $RELEASE_DIR" >&2
  fi
  exit 1
fi
post_ok_version="$pre_version"
if [ -f "$DATA_DIR/hub.db" ]; then
  mv_q="$("$SQLITE3_BIN" "$DATA_DIR/hub.db" ".timeout 5000" "PRAGMA user_version;" 2>/dev/null || true)"
  case "$mv_q" in
    ''|*[!0-9]*) ;;
    *) post_ok_version="$mv_q" ;;
  esac
fi
echo "health OK: version=$VERSION schema_user_version=$post_ok_version (pre-deploy v$pre_version)"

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
  if ! scp "${SCP_OPTS[@]}" "$ARCHIVE_PATH" "$TARGET:$REMOTE_ARCHIVE"; then
    echo "ERROR: main Hub binary is already live at $REMOTE_RELEASE (version $VERSION, health OK), but node-dist upload FAILED." >&2
    echo "Compensation: Hub runs $VERSION; node-dist for $VERSION was NOT uploaded to $DATA_DIR/node-dist/$VERSION. Fix the transfer and upload $DIST_DIR manually (or rerun the node-dist step); do NOT assume the deploy was rolled back." >&2
    exit 1
  fi
  if ! ssh "${SSH_OPTS[@]}" "$TARGET" "bash -s -- '$VERSION' '$DATA_DIR' '$REMOTE_ARCHIVE'" <<'NODEDIST'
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
  then
    echo "ERROR: main Hub binary is already live at $REMOTE_RELEASE (version $VERSION, health OK), but installing node-dist $VERSION FAILED on the host." >&2
    echo "Compensation: Hub runs $VERSION; node-dist for $VERSION was NOT published under $DATA_DIR/node-dist/$VERSION. Upload/install $DIST_DIR manually; do NOT assume the deploy was rolled back." >&2
    exit 1
  fi
  rm -f "$ARCHIVE_PATH"
  trap - EXIT
else
  echo "node-dist for $VERSION not found under $NODE_DIST_ROOT (skipping node update artifacts)"
fi

echo "deployed $VERSION; https://43-153-79-19.sslip.io"
