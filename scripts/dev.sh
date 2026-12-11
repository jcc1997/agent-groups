#!/usr/bin/env bash
# Development runner: Vite (HMR, proxies /api/v1 and /events) plus a hub that
# rebuilds and restarts whenever Go sources under cmd/ or internal/ change.
#
#   ./scripts/dev.sh             # hub (hot reload) + Vite
#   ./scripts/dev.sh --hub-only  # hub only (no Vite)
#
# Environment overrides: DEV_DATA_DIR (default .dev/data), DEV_HUB_PORT (4517),
# DEV_WEB_PORT (5180). The hub is started with --web-dir unset: the UI comes
# from Vite on DEV_WEB_PORT.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEV_DIR="$ROOT/.dev"
DATA_DIR="${DEV_DATA_DIR:-$DEV_DIR/data}"
BIN="$DEV_DIR/bin/agent-groups"
STAMP="$DEV_DIR/.watch-stamp"
HUB_PORT="${DEV_HUB_PORT:-4517}"
WEB_PORT="${DEV_WEB_PORT:-5180}"
HUB_URL="http://127.0.0.1:$HUB_PORT/"
WEB_URL="http://127.0.0.1:$WEB_PORT/"

HUB_PID=""
VITE_PID=""

cleanup() {
  trap - EXIT INT TERM
  for pid in "$HUB_PID" "$VITE_PID"; do
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
    fi
  done
  for pid in "$HUB_PID" "$VITE_PID"; do
    if [ -n "$pid" ]; then
      wait "$pid" 2>/dev/null || true
    fi
  done
  rm -f "$STAMP"
}
trap cleanup EXIT INT TERM

hub_only=0
case "${1:-}" in
  "") ;;
  --hub-only) hub_only=1 ;;
  *) echo "usage: $0 [--hub-only]" >&2; exit 2 ;;
esac

command -v go >/dev/null || { echo "dev: go not found in PATH" >&2; exit 1; }
if [ "$hub_only" = 0 ] && [ ! -x "$ROOT/web/node_modules/.bin/vite" ]; then
  echo "dev: web dependencies missing; run (cd web && pnpm install)" >&2
  exit 1
fi

mkdir -p "$DEV_DIR/bin" "$DATA_DIR"

start_hub() {
  if ! ( cd "$ROOT" && go build -o "$BIN" ./cmd/agent-groups ); then
    echo "dev: build failed; keeping the previous hub and waiting for the next change" >&2
    return 0
  fi
  if [ -n "$HUB_PID" ] && kill -0 "$HUB_PID" 2>/dev/null; then
    kill "$HUB_PID" 2>/dev/null || true
    wait "$HUB_PID" 2>/dev/null || true
  fi
  ( cd "$ROOT" && exec "$BIN" --data-dir "$DATA_DIR" --port "$HUB_PORT" ) &
  HUB_PID=$!
}

# Vite reads the hub origin at startup; keep the proxy aligned with DEV_HUB_PORT.
export E2E_HUB_PORT="$HUB_PORT"

if [ "$hub_only" = 0 ]; then
  ( cd "$ROOT/web" && exec ./node_modules/.bin/vite --port "$WEB_PORT" --strictPort ) &
  VITE_PID=$!
  sleep 1
  if ! kill -0 "$VITE_PID" 2>/dev/null; then
    echo "dev: vite exited during startup (is port $WEB_PORT free? set DEV_WEB_PORT)" >&2
    exit 1
  fi
fi

echo "dev: hub   $HUB_URL (rebuild+restart on cmd/ and internal/*.go changes)"
if [ "$hub_only" = 0 ]; then
  echo "dev: UI    $WEB_URL (vite; /api/v1 and /events proxy to the hub)"
fi
echo "dev: data  $DATA_DIR"
echo "dev: the first boot prints an ?token= URL; use that token on the Vite origin"

touch "$STAMP"
start_hub

while :; do
  sleep 0.5
  changed="$(find "$ROOT/cmd" "$ROOT/internal" "$ROOT/go.mod" "$ROOT/go.sum" \
    \( -name '*.go' -o -name 'go.mod' -o -name 'go.sum' \) \
    -newer "$STAMP" -print -quit 2>/dev/null || true)"
  if [ -n "$changed" ]; then
    touch "$STAMP"
    echo "dev: change detected ($changed); rebuilding"
    start_hub
  fi
done
