#!/usr/bin/env bash
# Create a consistent backup of an Agent Groups data directory.
#
# Usage: scripts/backup-data.sh <data-dir> [backup-dir] [stamp] [sqlite3-bin]
#   backup-dir defaults to /var/backups/agent-groups
#   stamp defaults to UTC YYYYMMDDTHHMMSSZ
#   sqlite3-bin defaults to $SQLITE3_BIN or sqlite3
# Env: BACKUP_KEEP (default 10) archives kept (each with its .sha256 sidecar).
#
# The SQLite database is snapshotted with the sqlite3 CLI online backup API
# (`.backup`), not tar'd live. File-based data is copied excluding runtime
# artifacts (workspaces/, node-dist/, obs/, images/, logs/, tmp/, cache/,
# sockets/locks/tmp files). Archive layout:
#   backup-manifest.txt   format/created_at/schema_user_version/excluded
#   data/...              restore contents of the data dir (hub.db is the
#                         consistent snapshot; no -wal/-shm sidecars)
# Output: <backup-dir>/data-<stamp>.tgz (0600) + .sha256 (0600);
# backup-dir is 0700; stdout prints key=value lines (backup_archive,
# backup_sha256, schema_user_version). Failures exit non-zero and never fall
# back to a live tar of the database.
set -euo pipefail

if ! type sha256_file >/dev/null 2>&1; then
  _self="${BASH_SOURCE[0]:-$0}"
  . "$(cd "$(dirname "$_self")" && pwd)/lib/sha256.sh"
fi

if [ $# -lt 1 ] || [ $# -gt 4 ]; then
  echo "usage: $0 <data-dir> [backup-dir] [stamp] [sqlite3-bin]" >&2
  exit 2
fi

umask 077

DATA_DIR="$1"
BACKUP_DIR="${2:-/var/backups/agent-groups}"
STAMP="${3:-$(date -u +%Y%m%dT%H%M%SZ)}"
SQLITE3_BIN="${4:-${SQLITE3_BIN:-sqlite3}}"
KEEP="${BACKUP_KEEP:-10}"

case "$STAMP" in
  ''|*[!A-Za-z0-9._-]*) echo "backup: invalid stamp: $STAMP" >&2; exit 2 ;;
esac
case "$KEEP" in
  ''|*[!0-9]*|0) echo "backup: invalid BACKUP_KEEP: $KEEP" >&2; exit 2 ;;
esac
[ -d "$DATA_DIR" ] || { echo "backup: data dir not found: $DATA_DIR" >&2; exit 1; }

mkdir -p "$BACKUP_DIR"
chmod 700 "$BACKUP_DIR"

if [ -z "$(ls -A "$DATA_DIR" 2>/dev/null)" ]; then
  echo "backup: data dir is empty; nothing to back up" >&2
  echo "backup_archive=none"
  echo "backup_sha256=none"
  echo "schema_user_version=0"
  exit 0
fi

DB="$DATA_DIR/hub.db"
if [ -e "$DB" ] || [ -e "$DB-wal" ] || [ -e "$DB-shm" ]; then
  if ! command -v "$SQLITE3_BIN" >/dev/null 2>&1; then
    echo "backup: sqlite3 CLI ('$SQLITE3_BIN') is required for a consistent snapshot of $DB." >&2
    echo "backup: install sqlite3 (e.g. apt-get install -y sqlite3) or set SQLITE3_BIN; refusing to tar a live SQLite database." >&2
    exit 1
  fi
fi

STAGE="$(mktemp -d "$BACKUP_DIR/.stage-$STAMP.XXXXXX")"
cleanup() {
  if [ -n "${STAGE:-}" ] && [ -d "$STAGE" ]; then rm -rf "$STAGE"; fi
}
trap cleanup EXIT
chmod 700 "$STAGE"
mkdir -p "$STAGE/data"
chmod 700 "$STAGE/data"

SCHEMA_VERSION=0
if [ -f "$DB" ]; then
  if ! "$SQLITE3_BIN" "$DB" ".timeout 5000" ".backup '$STAGE/data/hub.db'"; then
    echo "backup: sqlite3 online backup failed for $DB" >&2
    exit 1
  fi
  # The snapshot inherits WAL journal_mode from the source header; switch the
  # snapshot file to rollback-journal mode and drop sidecars so the archive
  # holds one self-contained hub.db (restored Hub enables WAL on open).
  if ! "$SQLITE3_BIN" "$STAGE/data/hub.db" ".timeout 5000" "PRAGMA journal_mode=DELETE;" >/dev/null 2>&1; then
    echo "backup: failed to finalize SQLite snapshot $STAGE/data/hub.db" >&2
    exit 1
  fi
  rm -f "$STAGE/data/hub.db-wal" "$STAGE/data/hub.db-shm" "$STAGE/data/hub.db-journal"
  q="$("$SQLITE3_BIN" "$STAGE/data/hub.db" ".timeout 5000" "PRAGMA user_version;" 2>/dev/null || true)"
  case "$q" in
    ''|*[!0-9]*) echo "backup: failed to read PRAGMA user_version from the snapshot" >&2; exit 1 ;;
  esac
  SCHEMA_VERSION="$q"
elif [ -e "$DB-wal" ]; then
  echo "backup: found $DB-wal without $DB; refusing an inconsistent backup" >&2
  exit 1
fi

# Copy file-based data only; never the live DB/WAL/SHM or runtime artifacts.
if ! tar -C "$DATA_DIR" -cf - \
    --exclude='./hub.db' \
    --exclude='./hub.db-wal' \
    --exclude='./hub.db-shm' \
    --exclude='./hub.db-journal' \
    --exclude='./workspaces' \
    --exclude='./node-dist' \
    --exclude='./obs' \
    --exclude='./images' \
    --exclude='./logs' \
    --exclude='./tmp' \
    --exclude='./cache' \
    --exclude='./hub.sock' \
    --exclude='./.lock' \
    --exclude='*.sock' \
    --exclude='*.tmp' \
    . | tar -C "$STAGE/data" -xf -; then
  echo "backup: failed to copy data files from $DATA_DIR" >&2
  exit 1
fi
chmod 700 "$STAGE/data"

{
  echo "format=agent-groups-backup-v1"
  echo "created_at=$STAMP"
  echo "schema_user_version=$SCHEMA_VERSION"
  echo "excluded=workspaces,node-dist,obs,images,logs,tmp,cache,hub.db-wal,hub.db-shm,hub.db-journal,hub.sock,.lock,*.tmp,*.sock"
} > "$STAGE/backup-manifest.txt"
chmod 600 "$STAGE/backup-manifest.txt"

ARCHIVE="$BACKUP_DIR/data-$STAMP.tgz"
TMP_TGZ="$STAGE/backup.tgz"
TMP_SHA="$STAGE/backup.tgz.sha256"
tar -C "$STAGE" -czf "$TMP_TGZ" backup-manifest.txt data
chmod 600 "$TMP_TGZ"
HASH="$(sha256_file "$TMP_TGZ")"
printf '%s  %s\n' "$HASH" "$ARCHIVE" > "$TMP_SHA"
chmod 600 "$TMP_SHA"

mv -f "$TMP_TGZ" "$ARCHIVE"
if ! mv -f "$TMP_SHA" "$ARCHIVE.sha256"; then
  rm -f "$ARCHIVE"
  echo "backup: failed to write sha256 sidecar for $ARCHIVE" >&2
  exit 1
fi
chmod 600 "$ARCHIVE" "$ARCHIVE.sha256"
chmod 700 "$BACKUP_DIR"

# Tighten permissions on older deploy backups as well.
find "$BACKUP_DIR" -maxdepth 1 -type f \( -name 'data-*.tgz' -o -name 'data-*.tgz.sha256' \) \
  -exec chmod 600 {} + 2>/dev/null || true

# Keep the newest $KEEP archive+sha256 pairs; drop older pairs.
list="$(ls -1t "$BACKUP_DIR"/data-*.tgz 2>/dev/null || true)"
n=0
if [ -n "$list" ]; then
  while IFS= read -r old; do
    [ -n "$old" ] || continue
    n=$((n + 1))
    if [ "$n" -gt "$KEEP" ]; then
      rm -f "$old" "$old.sha256"
    fi
  done <<EOF
$list
EOF
fi
# Drop orphaned sidecars whose archive is gone.
for s in "$BACKUP_DIR"/data-*.tgz.sha256; do
  [ -e "$s" ] || continue
  if [ ! -f "${s%.sha256}" ]; then rm -f "$s"; fi
done

echo "backup_archive=$ARCHIVE"
echo "backup_sha256=$HASH"
echo "schema_user_version=$SCHEMA_VERSION"
