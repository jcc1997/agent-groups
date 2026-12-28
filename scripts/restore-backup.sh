#!/usr/bin/env bash
# Restore an Agent Groups data directory from a backup-data.sh / deploy.sh
# archive (layout: backup-manifest.txt + data/...).
#
# Usage: scripts/restore-backup.sh <archive.tgz> <target-data-dir> [--force]
#
# Safety rules:
#   - verifies <archive>.sha256 before touching the target (required);
#   - refuses while systemd unit agent-groups-hub is active (stop it first);
#   - refuses a non-empty target unless --force is passed; with --force the
#     old target is moved aside to <target>.pre-restore-<UTC>, never deleted;
#   - validates archive members, manifest format/schema version and (when
#     sqlite3 is available) PRAGMA integrity_check + user_version;
#   - extracts into a staging dir next to the target and renames it in place,
#     so a failure leaves the target untouched.
# Stop the Hub service before restoring; the script does not start/stop it.
set -euo pipefail

if ! type sha256_file >/dev/null 2>&1; then
  _self="${BASH_SOURCE[0]:-$0}"
  . "$(cd "$(dirname "$_self")" && pwd)/lib/sha256.sh"
fi

usage() {
  echo "usage: $0 <archive.tgz> <target-data-dir> [--force]" >&2
  exit 2
}

if [ $# -lt 2 ] || [ $# -gt 3 ]; then usage; fi
ARCHIVE="$1"
TARGET="$2"
FORCE=0
if [ $# -eq 3 ]; then
  case "$3" in
    --force) FORCE=1 ;;
    *) usage ;;
  esac
fi

umask 077
SQLITE3_BIN="${SQLITE3_BIN:-sqlite3}"

refuse() { echo "restore: $*" >&2; exit 1; }

[ -f "$ARCHIVE" ] || refuse "archive not found: $ARCHIVE"
[ -r "$ARCHIVE" ] || refuse "archive not readable: $ARCHIVE"
SHA_FILE="$ARCHIVE.sha256"
[ -f "$SHA_FILE" ] || refuse "missing sha256 sidecar: $SHA_FILE (refusing unverified restore)"
expected="$(awk 'NR==1 {print $1}' "$SHA_FILE")"
expected="$(printf '%s' "$expected" | tr 'A-F' 'a-f')"
case "$expected" in
  ''|*[!0-9a-f]*) refuse "invalid sha256 sidecar: $SHA_FILE" ;;
esac
actual="$(sha256_file "$ARCHIVE")"
if [ "$expected" != "$actual" ]; then
  refuse "sha256 mismatch for $ARCHIVE (expected $expected, got $actual); target untouched"
fi

case "$TARGET" in
  ''|/) refuse "refusing unsafe target: '$TARGET'" ;;
esac
while [ "$TARGET" != "/" ] && [ "${TARGET%/}" != "$TARGET" ]; do TARGET="${TARGET%/}"; done
[ "$TARGET" != "/" ] || refuse "refusing unsafe target: /"
if [ -L "$TARGET" ]; then refuse "target is a symlink: $TARGET (pass the real data dir path)"; fi
if [ -e "$TARGET" ] && [ ! -d "$TARGET" ]; then refuse "target exists and is not a directory: $TARGET"; fi

if command -v systemctl >/dev/null 2>&1; then
  if systemctl is-active --quiet agent-groups-hub 2>/dev/null; then
    if [ "$FORCE" != 1 ]; then
      refuse "systemd unit agent-groups-hub is active; stop it first (systemctl stop agent-groups-hub) or pass --force only when the target is a separate isolated restore directory"
    fi
    echo "restore: WARNING: agent-groups-hub is active; proceeding because --force was given. Make sure $TARGET is NOT the running data dir." >&2
  fi
fi

if [ -d "$TARGET" ] && [ -n "$(ls -A "$TARGET" 2>/dev/null)" ] && [ "$FORCE" != 1 ]; then
  refuse "target is not empty: $TARGET (pass --force to move it aside to $TARGET.pre-restore-<UTC> and restore)"
fi

PARENT="$(dirname "$TARGET")"
mkdir -p "$PARENT"
STAGE="$(mktemp -d "$PARENT/.ag-restore.XXXXXX")"
cleanup() {
  if [ -n "${STAGE:-}" ] && [ -d "$STAGE" ]; then rm -rf "$STAGE"; fi
}
trap cleanup EXIT
chmod 700 "$STAGE"

# Validate archive member names before extracting anything.
LIST="$STAGE/members.txt"
if ! tar -tzf "$ARCHIVE" > "$LIST" 2>/dev/null; then
  refuse "cannot list archive: $ARCHIVE"
fi
seen_manifest=0
seen_data=0
while IFS= read -r member; do
  [ -n "$member" ] || continue
  case "$member" in
    /*) refuse "archive member has an absolute path: $member" ;;
  esac
  rel="${member%/}"
  case "/$rel/" in
    */../*) refuse "archive member contains '..': $member" ;;
  esac
  case "$rel" in
    backup-manifest.txt) seen_manifest=1 ;;
    data) seen_data=1 ;;
    data/*)
      seen_data=1
      case "$rel" in
        data/hub.db-wal|data/hub.db-shm|data/hub.db-journal)
          refuse "archive contains SQLite sidecar file: $member (inconsistent format)" ;;
      esac
      ;;
    *) refuse "unexpected archive member: $member" ;;
  esac
done < "$LIST"
[ "$seen_manifest" = 1 ] || refuse "archive missing backup-manifest.txt"
[ "$seen_data" = 1 ] || refuse "archive missing data/ directory"

if ! tar -xzf "$ARCHIVE" -C "$STAGE" 2>/dev/null; then
  refuse "failed to extract archive: $ARCHIVE"
fi
MANIFEST="$STAGE/backup-manifest.txt"
[ -f "$MANIFEST" ] || refuse "extracted archive missing backup-manifest.txt"
[ -d "$STAGE/data" ] || refuse "extracted archive missing data/ directory"

format="$(sed -n 's/^format=//p' "$MANIFEST" | head -n 1)"
[ "$format" = "agent-groups-backup-v1" ] || refuse "unsupported backup manifest format: '${format}'"
manifest_ver="$(sed -n 's/^schema_user_version=//p' "$MANIFEST" | head -n 1)"
case "$manifest_ver" in
  ''|*[!0-9]*) refuse "invalid schema_user_version in backup manifest: '$manifest_ver'" ;;
esac

DB="$STAGE/data/hub.db"
if [ -e "$DB" ]; then
  [ -f "$DB" ] || refuse "extracted hub.db is not a regular file"
  if [ -s "$DB" ]; then
    if ! command -v "$SQLITE3_BIN" >/dev/null 2>&1; then
      refuse "sqlite3 CLI ('$SQLITE3_BIN') is required to verify the restored database"
    fi
    check="$("$SQLITE3_BIN" "$DB" ".timeout 5000" "PRAGMA integrity_check;" 2>/dev/null || true)"
    if [ "$check" != "ok" ]; then
      refuse "database integrity_check failed: ${check:-<no output>}"
    fi
    db_ver="$("$SQLITE3_BIN" "$DB" ".timeout 5000" "PRAGMA user_version;" 2>/dev/null || true)"
    case "$db_ver" in
      ''|*[!0-9]*) refuse "cannot read PRAGMA user_version from restored database" ;;
    esac
    if [ "$db_ver" != "$manifest_ver" ]; then
      refuse "database schema v$db_ver does not match backup manifest schema_user_version v$manifest_ver"
    fi
  fi
fi

chmod 700 "$STAGE/data"

PRE_RESTORE=""
if [ -e "$TARGET" ]; then
  PRE_RESTORE="$TARGET.pre-restore-$(date -u +%Y%m%dT%H%M%SZ)"
  if [ -e "$PRE_RESTORE" ]; then PRE_RESTORE="$PRE_RESTORE.$$"; fi
  mv "$TARGET" "$PRE_RESTORE"
fi
if ! mv "$STAGE/data" "$TARGET"; then
  if [ -n "$PRE_RESTORE" ] && [ ! -e "$TARGET" ]; then
    mv "$PRE_RESTORE" "$TARGET" || true
  fi
  refuse "failed to move restored data into $TARGET"
fi
chmod 700 "$TARGET"

echo "restore: restored $TARGET from $ARCHIVE (schema_user_version=$manifest_ver)"
if [ -n "$PRE_RESTORE" ]; then
  echo "restore: previous data moved to $PRE_RESTORE"
fi
echo "restore: start the service with the matching binary: systemctl start agent-groups-hub (runbook §7.4)"
