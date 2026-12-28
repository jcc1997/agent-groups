#!/usr/bin/env bash
# Development runner: Vite (HMR, proxies /api/v1 and /events) plus a hub that
# rebuilds and restarts whenever sources under cmd/ or internal/ change,
# including files embedded with go:embed (schema.sql, prompts/skills/personas,
# webdist/files, ...).
#
#   ./scripts/dev.sh             # hub (hot reload) + Vite
#   ./scripts/dev.sh --hub-only  # hub only (no Vite)
#
# Environment overrides: DEV_DATA_DIR (default .dev/data), DEV_HUB_PORT (4517),
# DEV_WEB_PORT (5180). The hub is started with --web-dir unset: the UI comes
# from Vite on DEV_WEB_PORT.
set -euo pipefail

# --- hot-reload change detection (sourceable by scripts/test-dev-watch.sh) ---
#
# Watches every non-ignored file under cmd/ and internal/ (not only *.go) plus
# go.mod/go.sum. Any embedded asset (internal/infra/sqlite/schema.sql,
# internal/domain/agents/prompts|skills|personas, internal/hub/webdist/files)
# therefore triggers a rebuild. Cache, build, runtime and editor scratch paths
# are pruned so the dev loop never rebuilds itself.

# dev_watch_find ROOT [all|newer [STAMP]]
# Prints watched absolute file paths. IGNORED directories are pruned; temp /
# editor files are skipped. With "newer", only files strictly newer than STAMP.
dev_watch_find() {
  local root="$1" mode="${2:-all}" stamp="${3:-}"
  local dirs=()
  if [ -d "$root/cmd" ]; then dirs+=("$root/cmd"); fi
  if [ -d "$root/internal" ]; then dirs+=("$root/internal"); fi
  if [ "${#dirs[@]}" -eq 0 ]; then return 0; fi
  if [ "$mode" = newer ]; then
    find "${dirs[@]}" \
      \( -type d \( -name .git -o -name .dev -o -name node_modules -o -name bin -o -name data -o -name dist -o -name .tmp -o -name test-results \) -prune \) -o \
      \( -type f ! -name .DS_Store ! -name '*.swp' ! -name '*.swo' ! -name '*~' ! -name '*.tmp' ! -name '*.log' ! -name '*.pid' ! -name '*.test' -newer "$stamp" -print \) || true
  else
    find "${dirs[@]}" \
      \( -type d \( -name .git -o -name .dev -o -name node_modules -o -name bin -o -name data -o -name dist -o -name .tmp -o -name test-results \) -prune \) -o \
      \( -type f ! -name .DS_Store ! -name '*.swp' ! -name '*.swo' ! -name '*~' ! -name '*.tmp' ! -name '*.log' ! -name '*.pid' ! -name '*.test' -print \) || true
  fi
}

# dev_watch_list ROOT: sorted list of all watched files (absolute paths),
# including go.mod and go.sum.
dev_watch_list() {
  local root="$1"
  {
    dev_watch_find "$root" all
    if [ -f "$root/go.mod" ]; then printf '%s\n' "$root/go.mod"; fi
    if [ -f "$root/go.sum" ]; then printf '%s\n' "$root/go.sum"; fi
  } | LC_ALL=C sort -u
}

# dev_watch_poll ROOT STATE_DIR
# Prints changed paths relative to ROOT (one per line, empty when unchanged)
# and advances STATE_DIR's snapshot. Detects modified/created files via mtime
# and additions/removals via the path list (so deleted embedded files count).
dev_watch_poll() {
  local root="$1" state="$2"
  local stamp="$state/stamp" next_stamp="$state/stamp.next"
  local prev="$state/files" current="$state/files.next"
  mkdir -p "$state"
  touch "$next_stamp"
  dev_watch_list "$root" > "$current"
  {
    if [ -f "$stamp" ]; then
      dev_watch_find "$root" newer "$stamp"
      # Use find -newer (sub-second mtime) instead of bash's `-nt`, which has
      # one-second resolution in older bash (macOS /bin/bash 3.2).
      for f in "$root/go.mod" "$root/go.sum"; do
        if [ -f "$f" ]; then find "$f" -newer "$stamp" -print; fi
      done
    fi
    if [ -f "$prev" ]; then
      LC_ALL=C comm -13 "$prev" "$current"
      LC_ALL=C comm -23 "$prev" "$current"
    fi
  } | LC_ALL=C sort -u | while IFS= read -r path; do
      printf '%s\n' "${path#"$root"/}"
    done
  mv "$current" "$prev"
  mv "$next_stamp" "$stamp"
}

# --- dev runner -------------------------------------------------------------

dev_main() {
  ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
  DEV_DIR="$ROOT/.dev"
  DATA_DIR="${DEV_DATA_DIR:-$DEV_DIR/data}"
  BIN="$DEV_DIR/bin/agent-groups"
  WATCH_STATE="$DEV_DIR/watch"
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
    rm -rf "$WATCH_STATE"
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

  echo "dev: hub   $HUB_URL (rebuild+restart on changes under cmd/ and internal/)"
  if [ "$hub_only" = 0 ]; then
    echo "dev: UI    $WEB_URL (vite; /api/v1 and /events proxy to the hub)"
  fi
  echo "dev: data  $DATA_DIR"
  echo "dev: the first boot prints an ?token= URL; use that token on the Vite origin"

  # Snapshot the tree before the first build so only later edits trigger.
  rm -rf "$WATCH_STATE"
  mkdir -p "$WATCH_STATE"
  dev_watch_poll "$ROOT" "$WATCH_STATE" >/dev/null
  start_hub

  while :; do
    sleep 0.5
    changed="$(dev_watch_poll "$ROOT" "$WATCH_STATE")"
    if [ -n "$changed" ]; then
      changed_count="$(printf '%s\n' "$changed" | wc -l | tr -d ' ')"
      changed_list="$(printf '%s\n' "$changed" | head -n 5 | tr '\n' ' ')"
      changed_list="${changed_list% }"
      if [ "$changed_count" -gt 5 ]; then
        changed_list="$changed_list (+$((changed_count - 5)) more)"
      fi
      echo "dev: change detected ($changed_list); rebuilding"
      start_hub
    fi
  done
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  dev_main "$@"
fi
