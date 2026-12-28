#!/usr/bin/env bash
# Isolated regression tests for deploy backup/rollback + restore-backup.sh.
#
# Replaces ssh/scp/systemctl/curl/journalctl with local stubs and uses
# throwaway temp dirs, so nothing here opens a network connection, touches the
# Hub host, uses real deploy keys, or reads/writes ~/.agent-groups.
# Requires a local sqlite3 CLI (skips with a clear message if absent).
#
# Run: bash scripts/test-deploy-backup.sh   (or with `umask 022`)
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-deploy-backup-test.XXXXXX")"
T="$(cd "$T" && pwd -P)"
cleanup() { rm -rf "$T"; }
trap cleanup EXIT

REAL_SQLITE3="$(command -v sqlite3 || true)"
if [ -z "$REAL_SQLITE3" ]; then
  echo "SKIP: sqlite3 CLI not found on this machine; backup/restore tests need it" >&2
  exit 0
fi

STUB_BIN="$T/bin"
mkdir -p "$STUB_BIN"

cat > "$STUB_BIN/ssh" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
while [ $# -gt 0 ]; do
  case "$1" in
    -i|-o) shift 2 ;;
    -*) shift ;;
    *) shift; break ;;
  esac
done
if [ -n "${STUB_SSH_LOG:-}" ]; then printf '%s\n' "$*" >> "$STUB_SSH_LOG"; fi
exec bash -c "$*"
STUB

cat > "$STUB_BIN/scp" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
while [ $# -gt 0 ]; do
  case "$1" in
    -i|-o) shift 2 ;;
    -*) shift ;;
    *) break ;;
  esac
done
src="$1"
dest="$2"
if [ -n "${STUB_SCP_FAIL_PATTERN:-}" ]; then
  case "$src $dest" in
    *"$STUB_SCP_FAIL_PATTERN"*) echo "stub scp: simulated failure for $dest" >&2; exit 1 ;;
  esac
fi
case "$dest" in *:*) dest="${dest#*:}" ;; esac
mkdir -p "$(dirname "$dest")"
cp "$src" "$dest"
STUB

cat > "$STUB_BIN/readlink" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
if [ "${1:-}" = "-f" ]; then
  shift
  if [ -x /bin/realpath ]; then exec /bin/realpath "$@"; fi
  if [ -x /usr/bin/realpath ]; then exec /usr/bin/realpath "$@"; fi
  exec python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$1"
fi
if [ -x /usr/bin/readlink ]; then exec /usr/bin/readlink "$@"; fi
exec /bin/readlink "$@"
STUB

# GNU mv -T is Linux-only; this test runs remote scripts locally (macOS too).
# Emulate -T by unlinking a destination symlink first, then renaming.
cat > "$STUB_BIN/mv" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
target_flag=0
args=()
for a in "$@"; do
  case "$a" in
    -Tf|-fT) target_flag=1; args+=("-f") ;;
    -T) target_flag=1 ;;
    -f) args+=("-f") ;;
    *) args+=("$a") ;;
  esac
done
n=${#args[@]}
if [ "$target_flag" = 1 ] && [ "$n" -ge 2 ]; then
  dest="${args[$((n - 1))]}"
  if [ -L "$dest" ]; then rm -f "$dest"; fi
fi
if [ -x /bin/mv ]; then exec /bin/mv "${args[@]}"; fi
exec /usr/bin/mv "${args[@]}"
STUB

cat > "$STUB_BIN/systemctl" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
state="${STUB_STATE_DIR:-}"
cmd="${1:-}"
cur_version() {
  local target name
  target="$(readlink "$STUB_CURRENT" 2>/dev/null || true)"
  [ -n "$target" ] || { echo ""; return; }
  name="${target##*/}"
  echo "${name#*-}"
}
migrate_now() {
  "$STUB_REAL_SQLITE3" "$STUB_DATA_DIR/hub.db" "PRAGMA user_version = $STUB_MIGRATE_TO;" >/dev/null
  if [ -n "$state" ]; then : > "$state/migrated"; fi
}
case "$cmd" in
  daemon-reload|enable) exit 0 ;;
  restart)
    ver="$(cur_version)"
    if [ -n "$state" ]; then echo "restart:$ver" >> "$state/systemctl.log"; fi
    if [ -n "${STUB_MIGRATE_ON_VERSION:-}" ] && [ "$ver" = "$STUB_MIGRATE_ON_VERSION" ] \
       && [ -n "${STUB_MIGRATE_TO:-}" ] && [ -n "$state" ] && [ ! -f "$state/migrated" ]; then
      migrate_now
    fi
    if [ -n "${STUB_MIGRATE_THEN_FAIL_VERSION:-}" ] && [ "$ver" = "$STUB_MIGRATE_THEN_FAIL_VERSION" ]; then
      if [ -n "${STUB_MIGRATE_TO:-}" ]; then migrate_now; fi
      echo "stub systemctl: simulated start failure for $ver" >&2
      exit 1
    fi
    if [ -n "${STUB_RESTART_FAIL_VERSION:-}" ] && [ "$ver" = "$STUB_RESTART_FAIL_VERSION" ]; then
      echo "stub systemctl: simulated start failure for $ver" >&2
      exit 1
    fi
    exit 0
    ;;
  stop)
    if [ -n "$state" ]; then echo "stop" >> "$state/systemctl.log"; : > "$state/stopped"; fi
    exit 0
    ;;
  is-active)
    if [ -n "$state" ] && [ -f "$state/service_active" ]; then exit 0; fi
    exit 3
    ;;
  *) exit 0 ;;
esac
STUB

cat > "$STUB_BIN/curl" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
state="${STUB_STATE_DIR:-}"
target="$(readlink "$STUB_CURRENT" 2>/dev/null || true)"
name="${target##*/}"
ver="${name#*-}"
if [ -n "$state" ]; then echo "curl:$ver" >> "$state/curl.log"; fi
if [ -n "${STUB_CURL_FAIL_VERSION:-}" ] && [ "$ver" = "$STUB_CURL_FAIL_VERSION" ]; then
  echo "stub curl: simulated unhealthy version $ver" >&2
  exit 22
fi
printf '{"ok":true,"data":{"status":"ok","version":"%s"}}\n' "$ver"
STUB

cat > "$STUB_BIN/journalctl" <<'STUB'
#!/usr/bin/env bash
exit 0
STUB

chmod +x "$STUB_BIN"/*

PASS=0
pass() { PASS=$((PASS + 1)); echo "PASS: $*"; }
fail_test() { echo "FAIL: $*" >&2; exit 1; }
assert_eq() { [ "$1" = "$2" ] || fail_test "$3 (expected '$2', got '$1')"; }
assert_contains() {
  case "$1" in *"$2"*) ;; *) fail_test "$3 (missing '$2')" ;; esac
}
assert_not_contains() {
  case "$1" in *"$2"*) fail_test "$3 (unexpected '$2')" ;; esac
}
assert_file() { [ -e "$1" ] || fail_test "${2:-missing file}: $1"; }
assert_no_file() { [ ! -e "$1" ] || fail_test "${2:-unexpected file}: $1"; }
mode_of() {
  if stat -c '%a' "$1" >/dev/null 2>&1; then stat -c '%a' "$1"; else stat -f '%Lp' "$1"; fi
}
sha_of() {
  ( . "$REPO_ROOT/scripts/lib/sha256.sh"; sha256_file "$1" )
}

setup_scenario() {
  SC="$T/$1"
  PREV_RELEASE="$SC/root/releases/20261227T000000Z-1.0.0"
  mkdir -p "$PREV_RELEASE" "$SC/state" "$SC/backups"
  chmod 700 "$SC/backups"
  printf '#!/bin/sh\nexit 0\n' > "$PREV_RELEASE/agent-groups"
  chmod 755 "$PREV_RELEASE/agent-groups"
  ln -s "$PREV_RELEASE" "$SC/root/current"
  : > "$SC/key"

  mkdir -p "$SC/data/knowledge/boss" "$SC/data/projects/p1/knowledge" \
    "$SC/data/workspaces/a" "$SC/data/node-dist/v" "$SC/data/obs" \
    "$SC/data/images/aa" "$SC/data/logs" "$SC/data/tmp/x" \
    "$SC/data/agents/a1" "$SC/data/.git"
  printf 'port = 4517\n' > "$SC/data/config.toml"
  chmod 600 "$SC/data/config.toml"
  echo 'boss knowledge' > "$SC/data/knowledge/boss/notes.md"
  echo 'project knowledge' > "$SC/data/projects/p1/knowledge/doc.md"
  echo 'agent-token-placeholder' > "$SC/data/agents/a1.json"
  echo 'agent state' > "$SC/data/agents/a1/state.json"
  echo 'ref: refs/heads/main' > "$SC/data/.git/HEAD"
  echo 'workspace artifact' > "$SC/data/workspaces/a/w.txt"
  echo 'node binary' > "$SC/data/node-dist/v/bin"
  echo 'trace' > "$SC/data/obs/traces.jsonl"
  echo 'image bytes' > "$SC/data/images/aa/img"
  echo 'log' > "$SC/data/logs/hub.log"
  echo 'tmp' > "$SC/data/tmp/x/t"
  : > "$SC/data/hub.sock"
  : > "$SC/data/scratch.tmp"
  sqlite3 "$SC/data/hub.db" \
    "PRAGMA journal_mode=WAL; CREATE TABLE t(x TEXT); INSERT INTO t(x) VALUES ('saved-row'); PRAGMA user_version=100;" >/dev/null

  printf '#!/bin/sh\nexit 0\n' > "$SC/agent-groups"
  chmod 755 "$SC/agent-groups"
}

run_deploy() {
  local version="$1"
  shift
  env PATH="$STUB_BIN:$PATH" \
    DEPLOY_HOST=stub.example DEPLOY_USER=root DEPLOY_SSH_KEY="$SC/key" \
    DEPLOY_ROOT="$SC/root" DEPLOY_DATA_DIR="$SC/data" \
    DEPLOY_BACKUP_DIR="$SC/backups" DEPLOY_BIN="$SC/agent-groups" \
    DEPLOY_HEALTH_URL="http://127.0.0.1:4517/api/v1/health" \
    DEPLOY_HEALTH_TIMEOUT=2 DEPLOY_SQLITE3=sqlite3 \
    DEPLOY_NODE_DIST_ROOT="$SC/no-node-dist" \
    STUB_CURRENT="$SC/root/current" STUB_DATA_DIR="$SC/data" \
    STUB_STATE_DIR="$SC/state" STUB_REAL_SQLITE3="$REAL_SQLITE3" \
    "$@" bash "$REPO_ROOT/scripts/deploy.sh" "$version"
}

run_restore() {
  env PATH="$STUB_BIN:$PATH" \
    STUB_CURRENT="$SC/root/current" STUB_DATA_DIR="$SC/data" \
    STUB_STATE_DIR="$SC/state" STUB_REAL_SQLITE3="$REAL_SQLITE3" \
    bash "$REPO_ROOT/scripts/restore-backup.sh" "$@"
}

run_deploy_capture() {
  # Sets RC, OUT, ERR.
  OUT="$SC/out.log"
  ERR="$SC/err.log"
  RC=0
  set +e
  run_deploy "$@" >"$OUT" 2>"$ERR"
  RC=$?
  set -e
}

run_restore_capture() {
  OUT="$SC/out.log"
  ERR="$SC/err.log"
  RC=0
  set +e
  run_restore "$@" >"$OUT" 2>"$ERR"
  RC=$?
  set -e
}

current_version() {
  local t n
  t="$(readlink "$1/root/current" 2>/dev/null || true)"
  n="${t##*/}"
  if [ -n "$t" ]; then echo "${n#*-}"; fi
}

# ---------------------------------------------------------------------------
# 1) sha256 helper fallbacks (sha256sum / shasum / openssl)
# ---------------------------------------------------------------------------
REF_HASH="$(sha_of "$REPO_ROOT/scripts/deploy.sh")"
assert_eq "${#REF_HASH}" 64 "sha256 helper length"
for tool in sha256sum shasum openssl; do
  real_tool="$(command -v "$tool" || true)"
  [ -n "$real_tool" ] || { echo "SKIP: $tool not available for helper fallback test"; continue; }
  d="$T/sha-$tool"
  mkdir -p "$d"
  ln -s "$real_tool" "$d/$tool"
  ln -s "$(command -v awk)" "$d/awk"
  h="$(PATH="$d" /bin/bash -c '. "$1"; sha256_file "$2"' _ "$REPO_ROOT/scripts/lib/sha256.sh" "$REPO_ROOT/scripts/deploy.sh")"
  assert_eq "$h" "$REF_HASH" "sha256 helper via $tool only"
  pass "sha256 helper fallback via $tool"
done

# ---------------------------------------------------------------------------
# 2) Successful deploy: consistent backup format, permissions, sha256, restore
# ---------------------------------------------------------------------------
setup_scenario success
run_deploy_capture 2.0.0
assert_eq "$RC" 0 "successful deploy exit code"
assert_contains "$(cat "$OUT")" "health OK: version=2.0.0" "success output"
assert_eq "$(current_version "$SC")" "2.0.0" "current switched to new release"
NEW_RELEASE="$SC/root/releases/"
archive="$(ls "$SC/backups"/data-*.tgz 2>/dev/null | head -n 1)"
assert_file "$archive" "backup archive"
assert_eq "$(mode_of "$SC/backups")" 700 "backup dir mode"
assert_eq "$(mode_of "$archive")" 600 "archive mode"
assert_eq "$(mode_of "$archive.sha256")" 600 "sha256 sidecar mode"
side_hash="$(awk 'NR==1 {print $1}' "$archive.sha256")"
assert_eq "$side_hash" "$(sha_of "$archive")" "sidecar hash matches archive"
out_hash="$(sed -n 's/^backup_sha256=//p' "$OUT" | tail -n 1)"
assert_eq "$out_hash" "$side_hash" "deploy output prints backup sha256"
assert_contains "$(cat "$OUT")" "schema_user_version=100" "deploy output prints schema version"
pass "deploy success: backup permissions, sha256, schema recorded"

listing="$(tar -tzf "$archive")"
for want in backup-manifest.txt data/hub.db data/config.toml \
  data/knowledge/boss/notes.md data/projects/p1/knowledge/doc.md \
  data/agents/a1.json data/agents/a1/state.json data/.git/HEAD; do
  assert_contains "$listing" "$want" "archive contains $want"
done
for bad in data/workspaces data/node-dist data/obs data/images data/logs data/tmp \
  data/hub.db-wal data/hub.db-shm data/hub.db-journal data/hub.sock data/scratch.tmp; do
  assert_not_contains "$listing" "$bad" "archive excludes $bad"
done
manifest="$(tar -xOzf "$archive" backup-manifest.txt)"
assert_contains "$manifest" "format=agent-groups-backup-v1" "manifest format"
assert_contains "$manifest" "schema_user_version=100" "manifest schema version"
pass "backup archive layout excludes runtime artifacts and carries manifest"

mkdir -p "$SC/snapcheck"
tar -xzf "$archive" -C "$SC/snapcheck" data/hub.db
assert_eq "$(sqlite3 "$SC/snapcheck/data/hub.db" 'PRAGMA integrity_check;')" "ok" "snapshot integrity_check"
assert_eq "$(sqlite3 "$SC/snapcheck/data/hub.db" 'PRAGMA user_version;')" "100" "snapshot user_version"
assert_eq "$(sqlite3 "$SC/snapcheck/data/hub.db" 'SELECT x FROM t;')" "saved-row" "snapshot has committed row"
pass "snapshot is a consistent SQLite database"

run_restore_capture "$archive" "$SC/restored"
assert_eq "$RC" 0 "restore success exit code"
assert_file "$SC/restored/hub.db" "restored hub.db"
assert_file "$SC/restored/config.toml" "restored config.toml"
assert_file "$SC/restored/knowledge/boss/notes.md" "restored knowledge"
assert_file "$SC/restored/projects/p1/knowledge/doc.md" "restored project"
assert_file "$SC/restored/agents/a1.json" "restored agent token file"
assert_no_file "$SC/restored/workspaces" "workspaces not restored"
assert_no_file "$SC/restored/node-dist" "node-dist not restored"
assert_no_file "$SC/restored/obs" "obs not restored"
assert_no_file "$SC/restored/images" "images not restored"
assert_no_file "$SC/restored/hub.db-wal" "no WAL restored"
assert_eq "$(mode_of "$SC/restored")" 700 "restored data dir mode"
assert_eq "$(mode_of "$SC/restored/hub.db")" 600 "restored hub.db mode"
assert_eq "$(sqlite3 "$SC/restored/hub.db" 'PRAGMA integrity_check;')" "ok" "restored integrity_check"
assert_eq "$(sqlite3 "$SC/restored/hub.db" 'PRAGMA user_version;')" "100" "restored user_version"
assert_eq "$(sqlite3 "$SC/restored/hub.db" 'SELECT x FROM t;')" "saved-row" "restored data row"
assert_eq "$(cat "$SC/restored/config.toml")" "port = 4517" "restored config content"
pass "restore script reproduces consistent data dir"

# --- restore safety checks ---
cp "$archive" "$SC/tamper.tgz"
cp "$archive.sha256" "$SC/tamper.tgz.sha256"
printf '%064d  %s\n' 0 "$SC/tamper.tgz" > "$SC/tamper.tgz.sha256"
run_restore_capture "$SC/tamper.tgz" "$SC/bad-sha-target"
[ "$RC" != 0 ] || fail_test "sha mismatch must fail"
assert_contains "$(cat "$ERR")" "sha256 mismatch" "sha mismatch message"
assert_no_file "$SC/bad-sha-target" "sha mismatch leaves target absent"
pass "restore rejects sha256 mismatch"

cp "$archive" "$SC/nosha.tgz"
run_restore_capture "$SC/nosha.tgz" "$SC/nosha-target"
[ "$RC" != 0 ] || fail_test "missing sidecar must fail"
assert_contains "$(cat "$ERR")" "missing sha256 sidecar" "missing sidecar message"
assert_no_file "$SC/nosha-target" "missing sidecar leaves target absent"
pass "restore rejects missing sha256 sidecar"

mkdir -p "$SC/nonempty"
echo keep > "$SC/nonempty/marker"
run_restore_capture "$archive" "$SC/nonempty"
[ "$RC" != 0 ] || fail_test "non-empty target without --force must fail"
assert_contains "$(cat "$ERR")" "not empty" "non-empty refusal message"
assert_eq "$(cat "$SC/nonempty/marker")" "keep" "non-empty target untouched"
pass "restore refuses non-empty target without --force"

: > "$SC/state/service_active"
run_restore_capture "$archive" "$SC/active-target"
[ "$RC" != 0 ] || fail_test "active service without --force must fail"
assert_contains "$(cat "$ERR")" "is active" "active service refusal message"
assert_no_file "$SC/active-target" "active service leaves target absent"
run_restore_capture "$archive" "$SC/active-target" --force
assert_eq "$RC" 0 "active service plus explicit --force allows isolated restore"
assert_contains "$(cat "$ERR")" "WARNING: agent-groups-hub is active" "active service warning"
assert_file "$SC/active-target/hub.db" "isolated target restored with --force"
rm -f "$SC/state/service_active"
pass "restore refuses active service unless --force explicitly confirms an isolated target"

mkdir -p "$SC/force-target"
echo old-data > "$SC/force-target/marker"
run_restore_capture "$archive" "$SC/force-target" --force
assert_eq "$RC" 0 "force restore exit code"
assert_file "$SC/force-target/hub.db" "force restore hub.db"
assert_no_file "$SC/force-target/marker" "force restore replaces old files"
PRE_DIR="$(ls -d "$SC"/force-target.pre-restore-* 2>/dev/null | head -n 1)"
assert_file "$PRE_DIR/marker" "old data moved aside, not deleted"
assert_eq "$(cat "$PRE_DIR/marker")" "old-data" "moved-aside content intact"
pass "restore --force moves non-empty target aside"

# malformed archives
mkdir -p "$SC/badarch/data"
echo x > "$SC/badarch/data/config.toml"
tar -C "$SC/badarch" -czf "$SC/badarch.tgz" data
printf '%s  %s\n' "$(sha_of "$SC/badarch.tgz")" "$SC/badarch.tgz" > "$SC/badarch.tgz.sha256"
run_restore_capture "$SC/badarch.tgz" "$SC/badarch-target"
[ "$RC" != 0 ] || fail_test "archive without manifest must fail"
assert_contains "$(cat "$ERR")" "missing backup-manifest.txt" "missing manifest message"
assert_no_file "$SC/badarch-target" "bad archive leaves target absent"
pass "restore rejects archive without manifest"

mkdir -p "$SC/baddb/data"
printf 'not a sqlite database' > "$SC/baddb/data/hub.db"
printf 'format=agent-groups-backup-v1\nschema_user_version=100\n' > "$SC/baddb/backup-manifest.txt"
tar -C "$SC/baddb" -czf "$SC/baddb.tgz" backup-manifest.txt data
printf '%s  %s\n' "$(sha_of "$SC/baddb.tgz")" "$SC/baddb.tgz" > "$SC/baddb.tgz.sha256"
run_restore_capture "$SC/baddb.tgz" "$SC/baddb-target"
[ "$RC" != 0 ] || fail_test "corrupt DB must fail integrity check"
assert_contains "$(cat "$ERR")" "integrity_check failed" "integrity_check message"
assert_no_file "$SC/baddb-target" "corrupt DB archive leaves target absent"
pass "restore rejects corrupt database"

mkdir -p "$SC/badextra"
tar -xzf "$archive" -C "$SC/badextra"
echo extra > "$SC/badextra/extra.txt"
tar -C "$SC/badextra" -czf "$SC/badextra.tgz" backup-manifest.txt data extra.txt
printf '%s  %s\n' "$(sha_of "$SC/badextra.tgz")" "$SC/badextra.tgz" > "$SC/badextra.tgz.sha256"
run_restore_capture "$SC/badextra.tgz" "$SC/badextra-target"
[ "$RC" != 0 ] || fail_test "unexpected archive member must fail"
assert_contains "$(cat "$ERR")" "unexpected archive member" "unexpected member message"
assert_no_file "$SC/badextra-target" "unexpected member leaves target absent"
pass "restore rejects unexpected archive members"

# ---------------------------------------------------------------------------
# 3) Backup failure blocks deploy before switching current
# ---------------------------------------------------------------------------
setup_scenario backup-fail
cat > "$SC/fail-sqlite3" <<EOF
#!/usr/bin/env bash
case "\$*" in
  *".backup"*) echo "simulated sqlite3 backup failure" >&2; exit 1 ;;
esac
exec "$REAL_SQLITE3" "\$@"
EOF
chmod +x "$SC/fail-sqlite3"
run_deploy_capture 2.0.0 DEPLOY_SQLITE3="$SC/fail-sqlite3"
[ "$RC" != 0 ] || fail_test "backup failure must fail deploy"
assert_contains "$(cat "$ERR")" "sqlite3 online backup failed" "backup error surfaced"
assert_contains "$(cat "$ERR")" "aborted BEFORE switching current" "deploy abort message"
assert_eq "$(current_version "$SC")" "1.0.0" "backup failure leaves current at previous release"
assert_file "$PREV_RELEASE/agent-groups" "previous release untouched"
if ls "$SC/root/releases"/*-2.0.0 >/dev/null 2>&1; then
  fail_test "failed-backup deploy left the new release directory behind"
fi
if ls "$SC/backups"/data-*.tgz >/dev/null 2>&1; then
  fail_test "failed backup left a partial archive behind"
fi
assert_eq "$(sqlite3 "$SC/data/hub.db" 'PRAGMA user_version;')" "100" "backup failure leaves DB untouched"
pass "backup failure blocks deploy before switching current"

# ---------------------------------------------------------------------------
# 4) Missing sqlite3 CLI fails preflight with guidance
# ---------------------------------------------------------------------------
setup_scenario no-sqlite3
run_deploy_capture 2.0.0 DEPLOY_SQLITE3=ag-missing-sqlite3-xyz
[ "$RC" != 0 ] || fail_test "missing sqlite3 must fail deploy"
assert_contains "$(cat "$ERR")" "sqlite3 CLI" "missing sqlite3 guidance"
assert_contains "$(cat "$ERR")" "required on the Hub host" "missing sqlite3 host guidance"
assert_eq "$(current_version "$SC")" "1.0.0" "missing sqlite3 leaves current unchanged"
rel_count="$(ls -1 "$SC/root/releases" | wc -l | tr -d " ")"
assert_eq "$rel_count" "1" "no new release on preflight failure"
pass "missing sqlite3 fails preflight with clear guidance"

# ---------------------------------------------------------------------------
# 5) Health failure, schema unchanged: roll back binary and verify health
# ---------------------------------------------------------------------------
setup_scenario rollback-ok
run_deploy_capture 2.0.0 STUB_CURL_FAIL_VERSION=2.0.0
[ "$RC" != 0 ] || fail_test "health failure must fail deploy"
assert_contains "$(cat "$ERR")" "health check failed for 2.0.0" "health failure message"
assert_contains "$(cat "$ERR")" "schema unchanged (v100); rolled back binary to $PREV_RELEASE" "rollback message"
assert_contains "$(cat "$ERR")" "health OK: version=1.0.0" "rollback health verified"
assert_eq "$(current_version "$SC")" "1.0.0" "current restored to previous release"
assert_eq "$(sqlite3 "$SC/data/hub.db" 'PRAGMA user_version;')" "100" "schema unchanged after rollback"
assert_file "$SC/backups"/data-*.tgz "backup kept for rollback deploy"
pass "schema-unchanged health failure rolls back binary and verifies health"

# ---------------------------------------------------------------------------
# 6) New binary cannot start, schema unchanged: roll back (no 45s wait)
# ---------------------------------------------------------------------------
setup_scenario restart-fail
run_deploy_capture 2.0.0 STUB_RESTART_FAIL_VERSION=2.0.0
[ "$RC" != 0 ] || fail_test "restart failure must fail deploy"
assert_contains "$(cat "$ERR")" "rolled back binary to $PREV_RELEASE" "restart-failure rollback message"
assert_contains "$(cat "$ERR")" "health OK: version=1.0.0" "restart-failure rollback health verified"
assert_eq "$(current_version "$SC")" "1.0.0" "restart failure restored previous release"
pass "start failure with unchanged schema rolls back binary"

# ---------------------------------------------------------------------------
# 7) Health failure after schema migration: NO auto rollback, stop + guidance
# ---------------------------------------------------------------------------
setup_scenario migrated
run_deploy_capture 2.0.0 STUB_CURL_FAIL_VERSION=2.0.0 \
  STUB_MIGRATE_TO=101 STUB_MIGRATE_ON_VERSION=2.0.0
[ "$RC" != 0 ] || fail_test "migrated health failure must fail deploy"
mig_err="$(cat "$ERR")"
assert_contains "$mig_err" "DATA MIGRATED" "migrated banner"
assert_contains "$mig_err" "Refusing automatic binary rollback" "migrated refusal message"
assert_contains "$mig_err" "previous binary cannot open the migrated database" "old binary incompatibility message"
assert_contains "$mig_err" "pre-deploy backup:" "guidance names backup"
assert_contains "$mig_err" "$SC/backups/data-" "guidance has backup path"
assert_contains "$mig_err" "$PREV_RELEASE" "guidance names previous release"
assert_contains "$mig_err" "restore-backup.sh" "guidance references restore helper"
assert_contains "$mig_err" "runbook.md" "guidance references runbook"
assert_eq "$(current_version "$SC")" "2.0.0" "migrated failure keeps new release in current"
assert_file "$SC/state/stopped" "service stopped after migrated failure"
assert_eq "$(sqlite3 "$SC/data/hub.db" 'PRAGMA user_version;')" "101" "migrated DB not overwritten/rolled back"
assert_eq "$(sqlite3 "$SC/data/hub.db" 'SELECT x FROM t;')" "saved-row" "migrated DB data intact"
pass "schema-migrated health failure refuses auto rollback, stops service, prints guidance"

# ---------------------------------------------------------------------------
# 8) Migration ran then new binary failed to start: still no auto rollback
# ---------------------------------------------------------------------------
setup_scenario migrated-restart-fail
run_deploy_capture 2.0.0 STUB_MIGRATE_THEN_FAIL_VERSION=2.0.0 STUB_MIGRATE_TO=101
[ "$RC" != 0 ] || fail_test "migrated start failure must fail deploy"
assert_contains "$(cat "$ERR")" "DATA MIGRATED" "migrated start-failure banner"
assert_contains "$(cat "$ERR")" "Refusing automatic binary rollback" "migrated start-failure refusal"
assert_eq "$(current_version "$SC")" "2.0.0" "migrated start failure keeps new release"
assert_file "$SC/state/stopped" "service stopped after migrated start failure"
assert_eq "$(sqlite3 "$SC/data/hub.db" 'PRAGMA user_version;')" "101" "migrated start-failure DB intact"
pass "migrated schema with start failure also refuses automatic rollback"

# ---------------------------------------------------------------------------
# 9) node-dist upload failure after live switch: explicit compensation message
# ---------------------------------------------------------------------------
setup_scenario nodedist-fail
mkdir -p "$SC/node-dist-src/2.0.0"
printf '{"version":"2.0.0"}\n' > "$SC/node-dist-src/2.0.0/manifest.json"
run_deploy_capture 2.0.0 DEPLOY_NODE_DIST_ROOT="$SC/node-dist-src" \
  STUB_SCP_FAIL_PATTERN="agent-groups-node-dist"
[ "$RC" != 0 ] || fail_test "node-dist upload failure must exit non-zero"
nd_err="$(cat "$ERR")"
assert_contains "$nd_err" "main Hub binary is already live at $SC/root/releases/" "node-dist message names live release"
assert_contains "$nd_err" "version 2.0.0" "node-dist message names version"
assert_contains "$nd_err" "node-dist upload FAILED" "node-dist failure is explicit"
assert_contains "$nd_err" "Compensation:" "node-dist compensation guidance"
assert_eq "$(current_version "$SC")" "2.0.0" "main binary stays on new version after node-dist failure"
assert_contains "$(cat "$OUT")" "health OK: version=2.0.0" "health was OK before node-dist failure"
pass "node-dist upload failure reports live main binary and compensation"

# ---------------------------------------------------------------------------
# 10) backup-data.sh retention (keep N) + permissions under umask 022
# ---------------------------------------------------------------------------
setup_scenario prune
for stamp in 20261228T000001Z 20261228T000002Z 20261228T000003Z; do
  ( umask 022; BACKUP_KEEP=2 bash "$REPO_ROOT/scripts/backup-data.sh" \
      "$SC/data" "$SC/backups" "$stamp" >"$SC/prune-$stamp.out" )
  sleep 1
done
assert_file "$SC/backups/data-20261228T000002Z.tgz" "second backup kept"
assert_file "$SC/backups/data-20261228T000003Z.tgz" "third backup kept"
assert_no_file "$SC/backups/data-20261228T000001Z.tgz" "oldest backup pruned"
assert_no_file "$SC/backups/data-20261228T000001Z.tgz.sha256" "oldest sidecar pruned"
assert_eq "$(mode_of "$SC/backups")" 700 "prune test backup dir mode"
assert_eq "$(mode_of "$SC/backups/data-20261228T000003Z.tgz")" 600 "prune test archive mode"
assert_eq "$(mode_of "$SC/backups/data-20261228T000003Z.tgz.sha256")" 600 "prune test sidecar mode"
assert_contains "$(cat "$SC/prune-20261228T000003Z.out")" "backup_sha256=" "backup helper stdout keys"
pass "backup-data.sh keeps newest N pairs and enforces 0700/0600 under umask 022"

# ---------------------------------------------------------------------------
# 11) deploy.sh works with no sha256sum on PATH (macOS-like: shasum/openssl)
# ---------------------------------------------------------------------------
setup_scenario portable-sha
PORTABLE_BIN="$T/portable-bin"
mkdir -p "$PORTABLE_BIN"
portable_fallback=""
for tool in shasum openssl; do
  real="$(command -v "$tool" 2>/dev/null || true)"
  if [ -n "$real" ]; then
    portable_fallback="$tool"
    ln -s "$real" "$PORTABLE_BIN/$tool"
    break
  fi
done
[ -n "$portable_fallback" ] || fail_test "neither shasum nor openssl available for portable sha test"
for tool in bash sh env dirname mkdir cp rm mv cat sed awk grep tail head date mktemp tar gzip chmod sleep sqlite3 stat find ln ls python3 realpath; do
  real="$(command -v "$tool" 2>/dev/null || true)"
  [ -n "$real" ] || continue
  [ -e "$PORTABLE_BIN/$tool" ] && continue
  ln -s "$real" "$PORTABLE_BIN/$tool"
done
assert_no_file "$PORTABLE_BIN/sha256sum" "restricted PATH must not expose sha256sum"
OUT="$SC/out.log"
ERR="$SC/err.log"
RC=0
set +e
env PATH="$STUB_BIN:$PORTABLE_BIN" \
  DEPLOY_HOST=stub.example DEPLOY_USER=root DEPLOY_SSH_KEY="$SC/key" \
  DEPLOY_ROOT="$SC/root" DEPLOY_DATA_DIR="$SC/data" \
  DEPLOY_BACKUP_DIR="$SC/backups" DEPLOY_BIN="$SC/agent-groups" \
  DEPLOY_HEALTH_URL="http://127.0.0.1:4517/api/v1/health" \
  DEPLOY_HEALTH_TIMEOUT=2 DEPLOY_SQLITE3=sqlite3 \
  DEPLOY_NODE_DIST_ROOT="$SC/no-node-dist" \
  STUB_CURRENT="$SC/root/current" STUB_DATA_DIR="$SC/data" \
  STUB_STATE_DIR="$SC/state" STUB_REAL_SQLITE3="$REAL_SQLITE3" \
  bash "$REPO_ROOT/scripts/deploy.sh" 2.0.0 >"$OUT" 2>"$ERR"
RC=$?
set -e
assert_eq "$RC" 0 "deploy without sha256sum exit code (fallback $portable_fallback): $(cat "$ERR")"
assert_contains "$(cat "$OUT")" "health OK: version=2.0.0" "portable deploy success output"
assert_eq "$(current_version "$SC")" "2.0.0" "portable deploy switches current"
pass "deploy works without sha256sum via $portable_fallback fallback"

echo
echo "ALL PASS ($PASS checks)"
