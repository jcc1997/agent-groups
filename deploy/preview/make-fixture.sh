#!/usr/bin/env bash
# Regenerates a committed preview fixture (= mock data snapshot + pinned boss
# token) from a real Hub instance:
#
#   build current source -> start throwaway hub -> seed via HTTP/MCP API
#   -> stop -> pin a fixed boss token -> snapshot the data directory
#
# Usage:
#   deploy/preview/make-fixture.sh [scenario]     # default: demo
#
# Requires go + node on PATH (the same machine where the repo lives).
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
SCENARIO="${1:-demo}"
SEED_SCRIPT="$REPO_ROOT/deploy/preview/seed/$SCENARIO.mjs"
OUT_DIR="$REPO_ROOT/deploy/preview/fixtures/$SCENARIO"
FIXED_TOKEN="${PREVIEW_FIXTURE_TOKEN:-agb_preview_$SCENARIO}"
HUB_PORT="${PREVIEW_FIXTURE_PORT:-}"

[ -f "$SEED_SCRIPT" ] || { echo "no seed script for scenario '$SCENARIO': $SEED_SCRIPT" >&2; exit 1; }

WORK="$(mktemp -d "${TMPDIR:-/tmp}/ag-fixture.XXXXXX")"
HUB_PID=""
cleanup() {
  if [ -n "$HUB_PID" ] && kill -0 "$HUB_PID" 2>/dev/null; then
    kill -TERM "$HUB_PID" 2>/dev/null || true
    wait "$HUB_PID" 2>/dev/null || true
  fi
  if [ "${PREVIEW_KEEP:-0}" = "1" ]; then
    echo "kept work dir: $WORK" >&2
  else
    rm -rf "$WORK"
  fi
}
trap cleanup EXIT

if [ -z "$HUB_PORT" ]; then
  HUB_PORT="$(node -e 'const s=require("net").createServer();s.listen(0,"127.0.0.1",()=>{console.log(s.address().port);s.close()})')"
fi

echo "==> building hub from $REPO_ROOT"
( cd "$REPO_ROOT" && go build -o "$WORK/agent-groups" ./cmd/agent-groups )

echo "==> starting throwaway hub on 127.0.0.1:$HUB_PORT"
mkdir -p "$WORK/data"
AG_E2E_FAKE_RUNTIME=1 "$WORK/agent-groups" hub --data-dir "$WORK/data" --host 127.0.0.1 --port "$HUB_PORT" >"$WORK/hub.log" 2>&1 &
HUB_PID=$!

for _ in $(seq 1 60); do
  if curl -fsS -o /dev/null "http://127.0.0.1:$HUB_PORT/api/v1/health" 2>/dev/null; then break; fi
  if ! kill -0 "$HUB_PID" 2>/dev/null; then
    echo "hub exited early:" >&2; cat "$WORK/hub.log" >&2; exit 1
  fi
  sleep 0.5
done
curl -fsS -o /dev/null "http://127.0.0.1:$HUB_PORT/api/v1/health" || { cat "$WORK/hub.log" >&2; exit 1; }

for _ in $(seq 1 40); do
  BOOT_TOKEN="$(sed -n 's#.*token=\([^ ]*\).*#\1#p' "$WORK/hub.log" | head -n1)"
  [ -n "$BOOT_TOKEN" ] && break
  sleep 0.25
done
[ -n "$BOOT_TOKEN" ] || { echo "could not read first-run boss token from hub log" >&2; cat "$WORK/hub.log" >&2; exit 1; }

echo "==> seeding scenario '$SCENARIO'"
node "$SEED_SCRIPT" --base "http://127.0.0.1:$HUB_PORT" --token "$BOOT_TOKEN"

echo "==> stopping hub"
kill -TERM "$HUB_PID"
wait "$HUB_PID" 2>/dev/null || true
HUB_PID=""

echo "==> pinning fixture boss token"
TOKEN_HASH="$(printf '%s' "$FIXED_TOKEN" | shasum -a 256 | awk '{print $1}')"
sqlite3 "$WORK/data/hub.db" "UPDATE access_tokens SET token_hash='$TOKEN_HASH' WHERE kind='boss' AND revoked_at IS NULL; PRAGMA wal_checkpoint(TRUNCATE);"
COUNT="$(sqlite3 "$WORK/data/hub.db" "SELECT count(*) FROM access_tokens WHERE token_hash='$TOKEN_HASH' AND revoked_at IS NULL;")"
[ "$COUNT" = "1" ] || { echo "token pin failed (rows=$COUNT)" >&2; exit 1; }

# The acceptance showcases also pin Smart Peter's leader token so the Boss can
# reproduce leader-side MCP actions (resubmit / close; see each fixture README).
LEADER_TOKEN=""
case "$SCENARIO" in
  acceptance-card|acceptance-close)
    LEADER_TOKEN="${PREVIEW_FIXTURE_LEADER_TOKEN:-agl_preview_$SCENARIO}"
    LEADER_HASH="$(printf '%s' "$LEADER_TOKEN" | shasum -a 256 | awk '{print $1}')"
    sqlite3 "$WORK/data/hub.db" "UPDATE access_tokens SET token_hash='$LEADER_HASH' WHERE agent_id='smart-peter' AND kind='agent' AND revoked_at IS NULL; PRAGMA wal_checkpoint(TRUNCATE);"
    LEADER_COUNT="$(sqlite3 "$WORK/data/hub.db" "SELECT count(*) FROM access_tokens WHERE token_hash='$LEADER_HASH' AND revoked_at IS NULL;")"
    [ "$LEADER_COUNT" = "1" ] || { echo "leader token pin failed (rows=$LEADER_COUNT)" >&2; exit 1; }
    ;;
esac

# Drop runtime noise; keep the DB and file-based state the UI reads.
rm -rf "$WORK/data/logs" "$WORK/data/tmp" "$WORK/data/obs" "$WORK/data/.lock"

mkdir -p "$OUT_DIR"
tar -czf "$OUT_DIR/data.tar.gz" -C "$WORK/data" .
printf '%s\n' "$FIXED_TOKEN" > "$OUT_DIR/token"
if [ -n "$LEADER_TOKEN" ]; then
  printf '%s\n' "$LEADER_TOKEN" > "$OUT_DIR/leader-token"
fi

echo "==> fixture written: $OUT_DIR/data.tar.gz ($(du -h "$OUT_DIR/data.tar.gz" | awk '{print $1}'))"
echo "    token: $FIXED_TOKEN"
if [ -n "$LEADER_TOKEN" ]; then
  echo "    leader token: $LEADER_TOKEN"
fi
