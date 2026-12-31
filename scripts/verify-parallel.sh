#!/usr/bin/env bash
# Parallel orchestrator for `make verify`.
#
# Stage 1 runs the independent gate stages concurrently (bounded by
# VERIFY_STAGE_JOBS; default: all at once). Stage 2 runs serially once stage 1
# is fully green: build the binary once, then the distributed harness, then the
# E2E shards, both reusing the same bin/agent-groups.
#
# Fail-fast: the first non-zero stage terminates every still-running stage
# (whole process group), skips later stages, prints `FAILED stage=<name>
# log=<path>` and exits non-zero. Per-stage logs, started.json and summary.json
# live under .dev/evidence/verify-<shortsha>-<UTC>/.
#
# Overrides for tests and tuning:
#   VERIFY_PARALLEL_STAGES / VERIFY_SERIAL_STAGES  stage lists
#   VERIFY_STAGE_JOBS                              parallel concurrency (0 = all)
#   VERIFY_STAGE_CMD_<NAME>                        fake stage command (NAME is
#                                                  upper-case, '-' -> '_')
#   VERIFY_EVIDENCE_DIR / VERIFY_BINARY_PATH       self-test overrides
#   E2E_SHARDS / E2E_PORT_BASE                     forwarded to the E2E runner
set -u
set -o pipefail
set -m
set +b
umask 022
LC_NUMERIC=C

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# Timestamps are kept in microseconds; duration formatting stays in-shell so the
# event loop does not fork helper processes on every poll.
now_us() {
  if [ -n "${EPOCHREALTIME:-}" ]; then
    NOW_US="${EPOCHREALTIME/./}"
  else
    NOW_US="$(( $(date +%s) * 1000000 ))"
  fi
}

duration_str() {
  local s="${1:-0}" e="${2:-0}" d tenths
  [ -z "$s" ] && s=0
  [ -z "$e" ] && e=0
  d=$((e - s))
  if [ "$d" -lt 0 ]; then
    d=0
  fi
  tenths=$(( (d + 50000) / 100000 ))
  DUR="$((tenths / 10)).$((tenths % 10))"
}

JSON_ESCAPED=""
json_escape() {
  local s="$1"
  s="${s//\\/\\\\}"
  s="${s//\"/\\\"}"
  JSON_ESCAPED="$s"
}

KEY=""
key_of() {
  local name="$1" out="" ch i=0 n=${#name}
  while [ "$i" -lt "$n" ]; do
    ch="${name:$i:1}"
    case "$ch" in
      a) out="${out}A" ;; b) out="${out}B" ;; c) out="${out}C" ;;
      d) out="${out}D" ;; e) out="${out}E" ;; f) out="${out}F" ;;
      g) out="${out}G" ;; h) out="${out}H" ;; i) out="${out}I" ;;
      j) out="${out}J" ;; k) out="${out}K" ;; l) out="${out}L" ;;
      m) out="${out}M" ;; n) out="${out}N" ;; o) out="${out}O" ;;
      p) out="${out}P" ;; q) out="${out}Q" ;; r) out="${out}R" ;;
      s) out="${out}S" ;; t) out="${out}T" ;; u) out="${out}U" ;;
      v) out="${out}V" ;; w) out="${out}W" ;; x) out="${out}X" ;;
      y) out="${out}Y" ;; z) out="${out}Z" ;; -) out="${out}_" ;;
      *) out="${out}${ch}" ;;
    esac
    i=$((i + 1))
  done
  KEY="$out"
}

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    printf 'unavailable'
  fi
}

CMD=""
stage_cmd() {
  local name="$1"
  local override
  key_of "$name"
  override="VERIFY_STAGE_CMD_${KEY}"
  if [ -n "${!override:-}" ]; then
    CMD="${!override}"
    return 0
  fi
  case "$name" in
    lint)              CMD='make lint' ;;
    test)              CMD='make test' ;;
    test-architecture) CMD='make test-architecture' ;;
    test-helpers)      CMD='make test-helpers' ;;
    web-check)         CMD='make web-check' ;;
    test-web)          CMD='make test-web' ;;
    test-preview)      CMD='make test-preview' ;;
    test-contract)     CMD='go test ./internal/runtime -run TestRuntimeConformance -count=3' ;;
    # Keep this in sync with the Makefile test-race target: go test's default
    # 10m timeout panics under verify load (alpha.17, #131).
    test-race)         CMD='go test -race ./internal/node ./internal/runtime/... ./internal/app ./internal/hub ./internal/infra/sqlite -count=1 -timeout=20m' ;;
    build)             CMD='make build' ;;
    test-distributed)  CMD='make test-distributed-only' ;;
    e2e)               CMD='make test-frontend SKIP_BUILD=1 ONLY=e2e' ;;
    *) return 1 ;;
  esac
}

PARALLEL_STAGES="${VERIFY_PARALLEL_STAGES:-lint test test-architecture test-helpers web-check test-web test-preview test-contract test-race}"
SERIAL_STAGES="${VERIFY_SERIAL_STAGES:-build test-distributed e2e}"

STAGE_NAMES=()
STAGE_GROUP=()
STAGE_STATUS=()
STAGE_START=()
STAGE_END=()
STAGE_LOG=()
STAGE_PID=()
STAGE_COUNT=0
PARALLEL_COUNT=0
RUNNING=0
NEXT_PARALLEL=0
FAIL_INDEX=""

STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
STARTED_AT="${STAMP:0:4}-${STAMP:4:2}-${STAMP:6:2}T${STAMP:9:2}:${STAMP:11:2}:${STAMP:13:2}Z"
FULL_SHA="$(git rev-parse HEAD 2>/dev/null || echo unknown)"
SHORT_SHA="${FULL_SHA:0:7}"
EVIDENCE_DIR="${VERIFY_EVIDENCE_DIR:-$ROOT/.dev/evidence/verify-${SHORT_SHA}-${STAMP}}"
BINARY_PATH="${VERIFY_BINARY_PATH:-$ROOT/bin/agent-groups}"
STATUS_DIR="$(mktemp -d "${TMPDIR:-/tmp}/ag-verify-status.XXXXXX")"
mkdir -p "$EVIDENCE_DIR"

add_stage() {
  local i="$STAGE_COUNT"
  STAGE_NAMES[$i]="$1"
  STAGE_GROUP[$i]="$2"
  STAGE_STATUS[$i]="pending"
  STAGE_START[$i]=""
  STAGE_END[$i]=""
  STAGE_LOG[$i]="$EVIDENCE_DIR/$1.log"
  STAGE_PID[$i]=""
  STAGE_COUNT=$((STAGE_COUNT + 1))
}

for name in $PARALLEL_STAGES; do
  add_stage "$name" parallel
done
PARALLEL_COUNT=$STAGE_COUNT
for name in $SERIAL_STAGES; do
  add_stage "$name" serial
done

if [ "${VERIFY_STAGE_JOBS:-0}" = "0" ]; then
  JOBS="$PARALLEL_COUNT"
else
  JOBS="$VERIFY_STAGE_JOBS"
fi
if [ "$JOBS" -lt 1 ]; then
  JOBS=1
fi

# Completion events arrive over a read-write FIFO, so waiting for a stage never
# polls: each stage writes "<name> <rc>" as soon as it exits.
EVENTS_FIFO="$STATUS_DIR/events"
mkfifo "$EVENTS_FIFO"
exec 8<>"$EVENTS_FIFO"

find_stage_index() {
  FOUND_INDEX=-1
  local target="$1" i=0
  while [ "$i" -lt "$STAGE_COUNT" ]; do
    if [ "${STAGE_NAMES[$i]}" = "$target" ]; then
      FOUND_INDEX="$i"
      return 0
    fi
    i=$((i + 1))
  done
  return 1
}

launch_stage() {
  local i="$1"
  local name log pid
  name="${STAGE_NAMES[$i]}"
  if ! stage_cmd "$name"; then
    key_of "$name"
    printf 'unknown stage: %s (set VERIFY_STAGE_CMD_%s to override)\n' "$name" "$KEY" >&2
    STAGE_STATUS[$i]="failed"
    now_us; STAGE_START[$i]="$NOW_US"
    now_us; STAGE_END[$i]="$NOW_US"
    FAIL_INDEX="$i"
    return 1
  fi
  log="${STAGE_LOG[$i]}"
  STAGE_STATUS[$i]="running"
  now_us
  STAGE_START[$i]="$NOW_US"
  (
    cd "$ROOT" || exit 1
    eval "$CMD"
    rc=$?
    printf '%s %s\n' "$name" "$rc" >&8
    exit "$rc"
  ) >"$log" 2>&1 &
  pid=$!
  STAGE_PID[$i]="$pid"
  RUNNING=$((RUNNING + 1))
  printf 'START stage=%s pid=%s log=%s\n' "$name" "$pid" "$log"
}

EV_NAME=""
EV_RC=""
await_event() {
  EV_NAME=""
  EV_RC=""
  while :; do
    if IFS=' ' read -r EV_NAME EV_RC <&8; then
      return 0
    fi
    sleep 0.01
  done
}

handle_event() {
  local name="$EV_NAME"
  local rc="$EV_RC"
  local i
  if ! find_stage_index "$name"; then
    printf 'unknown stage event: %s\n' "$name" >&2
    return 1
  fi
  i="$FOUND_INDEX"
  if [ "${STAGE_STATUS[$i]}" != "running" ]; then
    return 0
  fi
  now_us
  STAGE_END[$i]="$NOW_US"
  wait "${STAGE_PID[$i]}" 2>/dev/null || true
  RUNNING=$((RUNNING - 1))
  duration_str "${STAGE_START[$i]}" "${STAGE_END[$i]}"
  if [ "$rc" = "0" ]; then
    STAGE_STATUS[$i]="passed"
    printf 'PASS stage=%s duration=%ss log=%s\n' "$name" "$DUR" "${STAGE_LOG[$i]}"
  else
    STAGE_STATUS[$i]="failed"
    printf 'FAIL stage=%s rc=%s duration=%ss log=%s\n' "$name" "$rc" "$DUR" "${STAGE_LOG[$i]}"
    if [ -z "$FAIL_INDEX" ]; then
      FAIL_INDEX="$i"
    fi
  fi
}

kill_running() {
  local i=0 pid
  while [ "$i" -lt "$STAGE_COUNT" ]; do
    if [ "${STAGE_STATUS[$i]}" = "running" ]; then
      pid="${STAGE_PID[$i]:-}"
      if [ -n "$pid" ]; then
        kill -TERM -- "-$pid" 2>/dev/null || kill -TERM "$pid" 2>/dev/null || true
      fi
    fi
    i=$((i + 1))
  done
  sleep 0.1
  i=0
  while [ "$i" -lt "$STAGE_COUNT" ]; do
    if [ "${STAGE_STATUS[$i]}" = "running" ]; then
      pid="${STAGE_PID[$i]:-}"
      if [ -n "$pid" ]; then
        if kill -0 "$pid" 2>/dev/null; then
          kill -KILL -- "-$pid" 2>/dev/null || kill -KILL "$pid" 2>/dev/null || true
        fi
        wait "$pid" 2>/dev/null || true
      fi
      now_us
      STAGE_END[$i]="$NOW_US"
      STAGE_STATUS[$i]="cancelled"
      RUNNING=$((RUNNING - 1))
    fi
    i=$((i + 1))
  done
}

cleanup() {
  kill_running
  exec 8>&- 2>/dev/null || true
  rm -rf "$STATUS_DIR"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

run_parallel_phase() {
  while :; do
    while [ "$NEXT_PARALLEL" -lt "$PARALLEL_COUNT" ] && [ "$RUNNING" -lt "$JOBS" ]; do
      if ! launch_stage "$NEXT_PARALLEL"; then
        kill_running
        return 1
      fi
      NEXT_PARALLEL=$((NEXT_PARALLEL + 1))
    done
    if [ "$NEXT_PARALLEL" -ge "$PARALLEL_COUNT" ] && [ "$RUNNING" -eq 0 ]; then
      return 0
    fi
    await_event
    if ! handle_event; then
      kill_running
      return 1
    fi
    if [ -n "$FAIL_INDEX" ]; then
      kill_running
      return 1
    fi
  done
}

run_serial_phase() {
  local i="$PARALLEL_COUNT"
  local name log
  while [ "$i" -lt "$STAGE_COUNT" ]; do
    name="${STAGE_NAMES[$i]}"
    if ! launch_stage "$i"; then
      return 1
    fi
    await_event
    if ! handle_event; then
      return 1
    fi
    if [ -n "$FAIL_INDEX" ]; then
      return 1
    fi
    if [ "$name" = "build" ]; then
      log="${STAGE_LOG[$i]}"
      if [ -f "$BINARY_PATH" ]; then
        printf 'bin/agent-groups sha256: %s\n' "$(sha256_file "$BINARY_PATH")" >> "$log"
      else
        printf 'bin/agent-groups sha256: (missing at %s)\n' "$BINARY_PATH" >> "$log"
      fi
    fi
    i=$((i + 1))
  done
  return 0
}

{
  printf '{\n'
  printf '  "command": "make verify",\n'
  printf '  "sha": "%s",\n' "$FULL_SHA"
  printf '  "shortSha": "%s",\n' "$SHORT_SHA"
  printf '  "startedAt": "%s",\n' "$STARTED_AT"
  printf '  "jobs": %s,\n' "$JOBS"
  json_escape "$BINARY_PATH"
  printf '  "binaryPath": "%s",\n' "$JSON_ESCAPED"
  printf '  "e2eShards": %s,\n' "${E2E_SHARDS:-4}"
  printf '  "e2ePortBase": %s,\n' "${E2E_PORT_BASE:-46400}"
  printf '  "parallelStages": ['
  i=0
  while [ "$i" -lt "$PARALLEL_COUNT" ]; do
    if [ "$i" -gt 0 ]; then printf ', '; fi
    printf '"%s"' "${STAGE_NAMES[$i]}"
    i=$((i + 1))
  done
  printf '],\n'
  printf '  "serialStages": ['
  i="$PARALLEL_COUNT"
  first=1
  while [ "$i" -lt "$STAGE_COUNT" ]; do
    if [ "$first" -eq 0 ]; then printf ', '; fi
    printf '"%s"' "${STAGE_NAMES[$i]}"
    first=0
    i=$((i + 1))
  done
  printf ']\n'
  printf '}\n'
} > "$EVIDENCE_DIR/started.json"

now_us
RUN_START_US="$NOW_US"

if run_parallel_phase; then
  run_serial_phase || true
fi

now_us
RUN_END_US="$NOW_US"
FINISHED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
duration_str "$RUN_START_US" "$RUN_END_US"
TOTAL_DURATION="$DUR"

if [ -n "$FAIL_INDEX" ]; then
  OVERALL="failed"
else
  OVERALL="passed"
fi

{
  printf '{\n'
  printf '  "command": "make verify",\n'
  printf '  "sha": "%s",\n' "$FULL_SHA"
  printf '  "shortSha": "%s",\n' "$SHORT_SHA"
  printf '  "status": "%s",\n' "$OVERALL"
  printf '  "startedAt": "%s",\n' "$STARTED_AT"
  printf '  "finishedAt": "%s",\n' "$FINISHED_AT"
  printf '  "durationSeconds": %s,\n' "$TOTAL_DURATION"
  json_escape "$EVIDENCE_DIR"
  printf '  "evidenceDir": "%s",\n' "$JSON_ESCAPED"
  if [ -n "$FAIL_INDEX" ]; then
    printf '  "failedStage": "%s",\n' "${STAGE_NAMES[$FAIL_INDEX]}"
    json_escape "${STAGE_LOG[$FAIL_INDEX]}"
    printf '  "failedLog": "%s",\n' "$JSON_ESCAPED"
  else
    printf '  "failedStage": null,\n'
    printf '  "failedLog": null,\n'
  fi
  printf '  "stages": [\n'
  i=0
  while [ "$i" -lt "$STAGE_COUNT" ]; do
    duration_str "${STAGE_START[$i]}" "${STAGE_END[$i]}"
    json_escape "${STAGE_LOG[$i]}"
    if [ "$i" -gt 0 ]; then printf ',\n'; fi
    printf '    {"name": "%s", "group": "%s", "status": "%s", "durationSeconds": %s, "log": "%s"}' \
      "${STAGE_NAMES[$i]}" \
      "${STAGE_GROUP[$i]}" \
      "${STAGE_STATUS[$i]}" \
      "$DUR" \
      "$JSON_ESCAPED"
    i=$((i + 1))
  done
  printf '\n  ]\n'
  printf '}\n'
} > "$EVIDENCE_DIR/summary.json"

if [ -n "$FAIL_INDEX" ]; then
  printf 'FAILED stage=%s log=%s\n' "${STAGE_NAMES[$FAIL_INDEX]}" "${STAGE_LOG[$FAIL_INDEX]}"
  exit 1
fi

printf '\nVERIFY STAGES\n'
printf '  %-20s %-9s %-9s %10s  %s\n' "stage" "group" "status" "duration" "log"
i=0
while [ "$i" -lt "$STAGE_COUNT" ]; do
  duration_str "${STAGE_START[$i]}" "${STAGE_END[$i]}"
  printf '  %-20s %-9s %-9s %9ss  %s\n' \
    "${STAGE_NAMES[$i]}" \
    "${STAGE_GROUP[$i]}" \
    "${STAGE_STATUS[$i]}" \
    "$DUR" \
    "${STAGE_LOG[$i]}"
  i=$((i + 1))
done
printf '\n  total wall-clock: %ss\n' "$TOTAL_DURATION"
printf 'VERIFY OK\n'
exit 0
