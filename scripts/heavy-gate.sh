#!/usr/bin/env bash
# Machine-wide heavy-check mutex gate (issue #51 v1).
#
# At most one heavy command (make check / verify / test-race / e2e /
# distributed / build / release) may run on a machine at a time, shared across
# every worktree. Exclusion is a kernel flock taken through python3's
# fcntl.flock on an inherited fd (fd 9), so it works on macOS and Linux even
# when the `flock` CLI is not installed (macOS). The kernel releases the lock
# automatically when the holder exits or is killed.
#
# Holder metadata (owner/label/started/ttl/heartbeat), the waiter queue and the
# break-glass audit log live in $AG_HEAVY_GATE_DIR (default
# ${TMPDIR:-/tmp}/agent-groups-heavy-gate, 0700).
#
# Usage:
#   scripts/heavy-gate.sh acquire [flags]   # hold the gate until `release`
#   scripts/heavy-gate.sh release           # release a held `acquire` gate
#   scripts/heavy-gate.sh status            # holder, lease, waiters, audit
#   scripts/heavy-gate.sh run [flags] -- <cmd...>   # acquire, run, auto-release
#
# Flags (acquire/run):
#   --owner <name>       holder identity (default $AG_AGENT_ID / $USER)
#   --label <label>      command category, e.g. check|verify|e2e|build
#   --ttl <sec>          lease TTL; a stale heartbeat beyond it is reclaimable
#   --heartbeat <sec>    heartbeat refresh interval
#   --max-wait <sec>     max queue wait (default 1800 = 30 min)
#   --no-wait            reject immediately if the gate is busy
#   --print-interval <s> how often to print the holder while waiting
#   --break-glass        bypass the gate (CoS/Boss only; requires --reason)
#   --reason <why>       break-glass audit reason
#
# Exit codes: 0 ok; 2 usage; 3 break-glass refused; 75 busy (--no-wait);
#             124 wait timed out; otherwise the `run` command's own exit code.
#
# See docs/engineering/ci.md ("机器级重型检查互斥门禁").
set -euo pipefail

SCRIPT_PATH="${BASH_SOURCE[0]}"
SCRIPT_DIR="$(cd "$(dirname "$SCRIPT_PATH")" && pwd)"

GATE_DIR="${AG_HEAVY_GATE_DIR:-${TMPDIR:-/tmp}/agent-groups-heavy-gate}"
GATE_DIR="${GATE_DIR%/}"
LOCKFILE="$GATE_DIR/heavy.lock"
HOLDER_FILE="$GATE_DIR/holder.env"
WAITERS_DIR="$GATE_DIR/waiters"
AUDIT_LOG="$GATE_DIR/audit.log"

LOCK_FD=9
PROBE_FD=8
POLL_SECONDS=1
DEFAULT_MAX_WAIT=1800
DEFAULT_TTL=1800
DEFAULT_HEARTBEAT=30
DEFAULT_PRINT_INTERVAL=10

OWNER="${AG_AGENT_ID:-${USER:-$(id -un)}}"
LABEL="unknown"
TTL="${AG_HEAVY_GATE_TTL:-$DEFAULT_TTL}"
HEARTBEAT="${AG_HEAVY_GATE_HEARTBEAT:-$DEFAULT_HEARTBEAT}"
MAX_WAIT="${AG_HEAVY_GATE_MAX_WAIT:-$DEFAULT_MAX_WAIT}"
PRINT_INTERVAL="${AG_HEAVY_GATE_PRINT_INTERVAL:-$DEFAULT_PRINT_INTERVAL}"
NO_WAIT=0
BREAK_GLASS="${AG_HEAVY_GATE_BREAK_GLASS:-0}"
REASON="${AG_HEAVY_GATE_BREAK_GLASS_REASON:-}"
ROLE=""
START_EPOCH=""
WAITER_FILE=""
STALE_WAITERS_REMOVED=0
HB_PID=""
REST=()

usage() {
  sed -n '1,45p' "$SCRIPT_PATH" | sed 's/^# \{0,1\}//'
}

usage_error() {
  echo "heavy-gate: $*" >&2
  echo "run 'scripts/heavy-gate.sh --help' for usage" >&2
  exit 2
}

now_epoch() { date +%s; }
now_iso() { date -u +%Y-%m-%dT%H:%M:%SZ; }

one_line() {
  printf '%s' "$1" | tr '\n\r\t' '   '
}

require_nonneg_int() {
  local name=$1 value=$2
  case "$value" in
    ''|*[!0-9]*) usage_error "--$name must be a non-negative integer (got '$value')" ;;
  esac
}

ensure_dirs() {
  mkdir -p "$GATE_DIR"
  chmod 700 "$GATE_DIR" 2>/dev/null || true
  mkdir -p "$WAITERS_DIR"
  chmod 700 "$WAITERS_DIR" 2>/dev/null || true
  if [ ! -e "$LOCKFILE" ]; then
    : >"$LOCKFILE"
  fi
  chmod 600 "$LOCKFILE" 2>/dev/null || true
}

holder_get() {
  local file=$1 key=$2
  [ -f "$file" ] || return 0
  sed -n "s/^${key}=//p" "$file" | head -n 1
}

write_holder() {
  local pid=$1 mode=$2 owner=$3 label=$4 cmd=$5 ttl=$6 start=$7
  ensure_dirs
  local tmp="$HOLDER_FILE.tmp.$$"
  {
    printf 'PID=%s\n' "$pid"
    printf 'MODE=%s\n' "$mode"
    printf 'OWNER=%s\n' "$(one_line "$owner")"
    printf 'LABEL=%s\n' "$(one_line "$label")"
    printf 'COMMAND=%s\n' "$(one_line "$cmd")"
    printf 'STARTED_AT=%s\n' "$(now_iso)"
    printf 'STARTED_EPOCH=%s\n' "$start"
    printf 'HEARTBEAT_EPOCH=%s\n' "$start"
    printf 'TTL=%s\n' "$ttl"
  } >"$tmp"
  chmod 600 "$tmp" 2>/dev/null || true
  mv -f "$tmp" "$HOLDER_FILE"
}

update_heartbeat() {
  local pid=$1
  [ -f "$HOLDER_FILE" ] || return 0
  local cur
  cur="$(holder_get "$HOLDER_FILE" PID)"
  [ "$cur" = "$pid" ] || return 0
  local tmp="$HOLDER_FILE.tmp.$$" now
  now="$(now_epoch)"
  while IFS= read -r line; do
    case "$line" in
      HEARTBEAT_EPOCH=*) printf 'HEARTBEAT_EPOCH=%s\n' "$now" ;;
      *) printf '%s\n' "$line" ;;
    esac
  done <"$HOLDER_FILE" >"$tmp"
  chmod 600 "$tmp" 2>/dev/null || true
  mv -f "$tmp" "$HOLDER_FILE"
}

clear_holder_if_pid() {
  local pid=$1
  [ -f "$HOLDER_FILE" ] || return 0
  if [ "$(holder_get "$HOLDER_FILE" PID)" = "$pid" ]; then
    rm -f "$HOLDER_FILE"
  fi
}

flock_try_fd() {
  local fd=$1
  if ! command -v python3 >/dev/null 2>&1; then
    echo "heavy-gate: python3 is required for the machine-wide flock" >&2
    return 2
  fi
  python3 - "$fd" <<'PY'
import fcntl
import sys

try:
    fcntl.flock(int(sys.argv[1]), fcntl.LOCK_EX | fcntl.LOCK_NB)
except BlockingIOError:
    sys.exit(1)
except OSError:
    sys.exit(2)
PY
}

# lock_is_free uses a throwaway fd so status/release never disturb the gate.
lock_is_free() {
  if ! exec 8>>"$LOCKFILE" 2>/dev/null; then
    return 1
  fi
  local rc=0
  if ! flock_try_fd "$PROBE_FD" >/dev/null 2>&1; then
    rc=1
  fi
  exec 8>&- 2>/dev/null || true
  return "$rc"
}

holder_stale_reason() {
  [ -f "$HOLDER_FILE" ] || return 1
  local pid hb ttl now age
  pid="$(holder_get "$HOLDER_FILE" PID)"
  hb="$(holder_get "$HOLDER_FILE" HEARTBEAT_EPOCH)"
  ttl="$(holder_get "$HOLDER_FILE" TTL)"
  now="$(now_epoch)"
  case "${hb:-}" in ''|*[!0-9]*) hb=0 ;; esac
  case "${ttl:-}" in ''|*[!0-9]*) ttl="$DEFAULT_TTL" ;; esac
  if [ -n "${pid:-}" ] && ! kill -0 "$pid" 2>/dev/null; then
    echo "holder pid ${pid} is not alive"
    return 0
  fi
  age=$((now - hb))
  if [ "$age" -gt "$ttl" ]; then
    echo "holder lease expired (heartbeat ${age}s old > ttl ${ttl}s)"
    return 0
  fi
  return 1
}

holder_summary() {
  if [ ! -f "$HOLDER_FILE" ]; then
    echo "no holder metadata"
    return 0
  fi
  local owner label mode pid started hb ttl now age remaining alive
  owner="$(holder_get "$HOLDER_FILE" OWNER)"
  label="$(holder_get "$HOLDER_FILE" LABEL)"
  mode="$(holder_get "$HOLDER_FILE" MODE)"
  pid="$(holder_get "$HOLDER_FILE" PID)"
  started="$(holder_get "$HOLDER_FILE" STARTED_AT)"
  hb="$(holder_get "$HOLDER_FILE" HEARTBEAT_EPOCH)"
  ttl="$(holder_get "$HOLDER_FILE" TTL)"
  case "${hb:-}" in ''|*[!0-9]*) hb=0 ;; esac
  case "${ttl:-}" in ''|*[!0-9]*) ttl="$DEFAULT_TTL" ;; esac
  now="$(now_epoch)"
  age=$((now - hb))
  [ "$age" -lt 0 ] && age=0
  remaining=$((ttl - age))
  [ "$remaining" -lt 0 ] && remaining=0
  alive="no"
  if [ -n "${pid:-}" ] && kill -0 "$pid" 2>/dev/null; then
    alive="yes"
  fi
  printf 'owner=%s label=%s mode=%s pid=%s started=%s ttl=%ss remaining=%ss alive=%s' \
    "${owner:-?}" "${label:-?}" "${mode:-?}" "${pid:-?}" "${started:-?}" "$ttl" "$remaining" "$alive"
}

is_gate_process() {
  local pid=$1 cmd
  [ -n "${pid:-}" ] || return 1
  cmd="$(ps -ww -o command= -p "$pid" 2>/dev/null || true)"
  case "$cmd" in
    *heavy-gate*) return 0 ;;
    *) return 1 ;;
  esac
}

lock_file_holders() {
  if command -v lsof >/dev/null 2>&1; then
    lsof -t -- "$LOCKFILE" 2>/dev/null | tr '\n' ' ' | sed 's/ $//' || true
  elif command -v fuser >/dev/null 2>&1; then
    fuser "$LOCKFILE" 2>/dev/null | tr -s ' ' | sed 's/^ *//' || true
  fi
}

register_waiter() {
  [ -n "$WAITER_FILE" ] && return 0
  ensure_dirs
  prune_stale_waiters
  if [ "$STALE_WAITERS_REMOVED" -gt 0 ]; then
    echo "heavy-gate: pruned ${STALE_WAITERS_REMOVED} stale waiter(s) (dead pid)"
  fi
  local f="$WAITERS_DIR/${START_EPOCH}.$$"
  {
    printf 'PID=%s\n' "$$"
    printf 'OWNER=%s\n' "$(one_line "$OWNER")"
    printf 'LABEL=%s\n' "$(one_line "$LABEL")"
    printf 'STARTED_EPOCH=%s\n' "$START_EPOCH"
    printf 'COMMAND=%s\n' "$(one_line "${RUN_CMD:-}")"
  } >"$f"
  chmod 600 "$f" 2>/dev/null || true
  WAITER_FILE="$f"
}

unregister_waiter() {
  if [ -n "${WAITER_FILE:-}" ] && [ -f "$WAITER_FILE" ]; then
    rm -f "$WAITER_FILE"
  fi
  WAITER_FILE=""
}

# prune_stale_waiters removes waiter files whose PID is no longer alive: a
# waiter SIGKILLed mid-wait never runs unregister_waiter, so the file would
# otherwise linger forever. Sets STALE_WAITERS_REMOVED to the number deleted.
prune_stale_waiters() {
  STALE_WAITERS_REMOVED=0
  [ -d "$WAITERS_DIR" ] || return 0
  local wf pid
  for wf in "$WAITERS_DIR"/*; do
    [ -e "$wf" ] || continue
    pid="$(holder_get "$wf" PID)"
    if [ -z "${pid:-}" ] || ! kill -0 "$pid" 2>/dev/null; then
      rm -f "$wf" 2>/dev/null || true
      STALE_WAITERS_REMOVED=$((STALE_WAITERS_REMOVED + 1))
    fi
  done
}

# reclaim_stale terminates a hung gate keeper (acquire mode) whose lease
# expired so its flock fd closes; run-mode holders (the heavy command itself)
# are never killed automatically.
reclaim_stale() {
  local reason
  if ! reason="$(holder_stale_reason)"; then
    return 0
  fi
  local pid mode
  pid="$(holder_get "$HOLDER_FILE" PID)"
  mode="$(holder_get "$HOLDER_FILE" MODE)"
  if [ -n "${pid:-}" ] && kill -0 "$pid" 2>/dev/null; then
    if [ "${mode:-}" = "acquire" ] && is_gate_process "$pid"; then
      echo "heavy-gate: lease expired — terminating stale gate keeper pid $pid ($reason)"
      kill -TERM "$pid" 2>/dev/null || true
      local i=0
      while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 10 ]; do
        sleep 0.1
        i=$((i + 1))
      done
      if kill -0 "$pid" 2>/dev/null; then
        kill -KILL "$pid" 2>/dev/null || true
        sleep 0.2
      fi
      rm -f "$HOLDER_FILE" 2>/dev/null || true
    else
      echo "heavy-gate: lease expired but holder pid $pid (mode=${mode:-?}) is not a gate keeper; not killing it ($reason); CoS/Boss may --break-glass" >&2
    fi
  else
    echo "heavy-gate: clearing stale holder metadata ($reason)"
    rm -f "$HOLDER_FILE" 2>/dev/null || true
  fi
}

# acquire_lock takes the kernel flock on fd 9 (opened by the caller) and waits
# according to MAX_WAIT / NO_WAIT. It exits the process on busy/timeout.
acquire_lock() {
  local start now waited next_print printed
  start="$(now_epoch)"
  START_EPOCH="$start"
  printed=0
  next_print=$((start + PRINT_INTERVAL))
  while true; do
    if flock_try_fd "$LOCK_FD"; then
      unregister_waiter
      if [ -f "$HOLDER_FILE" ]; then
        local reason
        if reason="$(holder_stale_reason)"; then
          echo "heavy-gate: clearing stale holder metadata ($reason)"
          rm -f "$HOLDER_FILE" 2>/dev/null || true
        fi
      fi
      return 0
    fi
    now="$(now_epoch)"
    waited=$((now - start))
    register_waiter
    prune_stale_waiters
    if [ "$STALE_WAITERS_REMOVED" -gt 0 ]; then
      echo "heavy-gate: pruned ${STALE_WAITERS_REMOVED} stale waiter(s) (dead pid)"
    fi
    reclaim_stale
    if [ "$NO_WAIT" = "1" ]; then
      echo "heavy-gate: gate busy (--no-wait): $(holder_summary)" >&2
      echo "hint: retry later or inspect with: scripts/heavy-gate.sh status" >&2
      unregister_waiter
      exit 75
    fi
    if [ "$waited" -ge "$MAX_WAIT" ]; then
      echo "heavy-gate: timed out after ${waited}s waiting for the heavy check gate (max-wait ${MAX_WAIT}s)" >&2
      echo "heavy-gate: current holder: $(holder_summary)" >&2
      echo "hint: retry later, inspect with: scripts/heavy-gate.sh status; CoS/Boss may bypass with --break-glass --reason <why>" >&2
      unregister_waiter
      exit 124
    fi
    if [ "$printed" = "0" ] || [ "$now" -ge "$next_print" ]; then
      echo "heavy-gate: waiting ${waited}s for holder: $(holder_summary) (max-wait ${MAX_WAIT}s)"
      printed=1
      next_print=$((now + PRINT_INTERVAL))
    fi
    sleep "$POLL_SECONDS"
  done
}

start_heartbeat() {
  local pid=$1 hb=$2
  case "$hb" in ''|*[!0-9]*|0) hb=1 ;; esac
  (
    exec 9>&- 2>/dev/null || true
    local ticks=0 cur
    while kill -0 "$pid" 2>/dev/null; do
      cur="$(holder_get "$HOLDER_FILE" PID)"
      [ "$cur" = "$pid" ] || break
      sleep 1
      ticks=$((ticks + 1))
      if [ $((ticks % hb)) -eq 0 ]; then
        update_heartbeat "$pid"
      fi
    done
  ) </dev/null >/dev/null 2>&1 &
  HB_PID=$!
}

# --- break-glass (CoS/Boss only, audited) ----------------------------------

require_break_glass_authorized() {
  local role="${AG_AGENT_ROLE:-${AG_HEAVY_GATE_ROLE:-}}"
  case "$role" in
    cos|boss) ;;
    *)
      echo "heavy-gate: --break-glass is restricted to CoS/Boss (expected AG_AGENT_ROLE=cos|boss, got '${role:-unset}'); Leaders/Niuma must wait or ask CoS" >&2
      exit 3
      ;;
  esac
  if [ -z "${REASON//[[:space:]]/}" ]; then
    echo "heavy-gate: --break-glass requires a non-empty --reason <why>" >&2
    exit 2
  fi
  ROLE="$role"
}

write_break_glass_audit() {
  ensure_dirs
  local held_pid held_owner
  held_pid="$(holder_get "$HOLDER_FILE" PID 2>/dev/null || true)"
  held_owner="$(holder_get "$HOLDER_FILE" OWNER 2>/dev/null || true)"
  printf '%s break_glass role=%s owner=%s pid=%s reason=%s label=%s command=%s holder_pid=%s holder_owner=%s\n' \
    "$(now_iso)" "$ROLE" "$(one_line "$OWNER")" "$$" "$(one_line "$REASON")" \
    "$(one_line "${LABEL:-}")" "$(one_line "${RUN_CMD:-}")" "${held_pid:-none}" "${held_owner:-none}" \
    >>"$AUDIT_LOG"
  chmod 600 "$AUDIT_LOG" 2>/dev/null || true
}

# --- subcommands ------------------------------------------------------------

cmd_acquire() {
  if [ "$BREAK_GLASS" = "1" ] || [ "$BREAK_GLASS" = "true" ] || [ "$BREAK_GLASS" = "yes" ]; then
    usage_error "--break-glass only applies to 'run'"
  fi
  ensure_dirs
  exec 9>>"$LOCKFILE"
  acquire_lock
  local start
  start="$(now_epoch)"
  # The keeper inherits fd 9 and keeps the flock while this shell exits.
  bash "$SCRIPT_PATH" __keeper \
    --owner "$OWNER" --label "$LABEL" --ttl "$TTL" --heartbeat "$HEARTBEAT" --start-epoch "$start" \
    </dev/null >/dev/null 2>&1 &
  local kp=$!
  local i=0
  while [ "$i" -lt 100 ]; do
    if [ "$(holder_get "$HOLDER_FILE" PID)" = "$kp" ]; then
      break
    fi
    sleep 0.05
    i=$((i + 1))
  done
  if [ "$(holder_get "$HOLDER_FILE" PID)" != "$kp" ]; then
    echo "heavy-gate: internal error: keeper $kp did not publish holder state" >&2
    kill -TERM "$kp" 2>/dev/null || true
    exit 1
  fi
  echo "heavy-gate: acquired (owner=${OWNER} label=${LABEL} pid=${kp} ttl=${TTL}s)"
}

cmd_keeper() {
  local start_epoch=""
  local rest=()
  while [ $# -gt 0 ]; do
    case "$1" in
      --owner) OWNER="${2:-}"; shift 2 ;;
      --label) LABEL="${2:-}"; shift 2 ;;
      --ttl) TTL="${2:-}"; shift 2 ;;
      --heartbeat) HEARTBEAT="${2:-}"; shift 2 ;;
      --start-epoch) start_epoch="${2:-}"; shift 2 ;;
      *) rest+=("$1"); shift ;;
    esac
  done
  [ -n "$start_epoch" ] || start_epoch="$(now_epoch)"
  local pid=$$
  write_holder "$pid" "acquire" "$OWNER" "$LABEL" "" "$TTL" "$start_epoch"
  trap 'clear_holder_if_pid "$$"; exec 9>&- 2>/dev/null || true' EXIT
  trap 'exit 0' INT TERM
  local ticks=0 hb="$HEARTBEAT"
  case "$hb" in ''|*[!0-9]*|0) hb=1 ;; esac
  while true; do
    sleep 1 9>&- &
    wait $! 2>/dev/null || true
    ticks=$((ticks + 1))
    if [ $((ticks % hb)) -eq 0 ]; then
      update_heartbeat "$pid"
    fi
  done
}

cmd_release() {
  if [ ! -f "$HOLDER_FILE" ]; then
    echo "heavy-gate: no current holder"
    return 0
  fi
  local pid mode owner label
  pid="$(holder_get "$HOLDER_FILE" PID)"
  mode="$(holder_get "$HOLDER_FILE" MODE)"
  owner="$(holder_get "$HOLDER_FILE" OWNER)"
  label="$(holder_get "$HOLDER_FILE" LABEL)"
  if [ -z "${pid:-}" ] || ! kill -0 "$pid" 2>/dev/null; then
    echo "heavy-gate: clearing stale holder state (pid ${pid:-?} not alive)"
    rm -f "$HOLDER_FILE"
    return 0
  fi
  if [ "${mode:-}" != "acquire" ]; then
    echo "heavy-gate: holder pid $pid is mode=${mode:-?} (a running heavy command via 'run'); it releases when the command exits and is not killed by release" >&2
    return 1
  fi
  if ! is_gate_process "$pid"; then
    echo "heavy-gate: refusing to signal pid $pid (not a heavy-gate process)" >&2
    return 1
  fi
  echo "heavy-gate: releasing holder pid $pid (owner=$owner label=$label)"
  kill -TERM "$pid" 2>/dev/null || true
  local i=0
  while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 50 ]; do
    sleep 0.1
    i=$((i + 1))
  done
  if kill -0 "$pid" 2>/dev/null; then
    kill -KILL "$pid" 2>/dev/null || true
    sleep 0.2
  fi
  clear_holder_if_pid "$pid"
  i=0
  while [ "$i" -lt 50 ]; do
    if lock_is_free; then
      break
    fi
    sleep 0.1
    i=$((i + 1))
  done
  return 0
}

cmd_status() {
  ensure_dirs
  echo "heavy-gate dir: $GATE_DIR"
  echo "lock file: $LOCKFILE"
  local lock_state="free"
  if ! lock_is_free; then
    lock_state="held"
  fi
  echo "lock: $lock_state"
  if [ -f "$HOLDER_FILE" ]; then
    echo "holder: $(holder_summary)"
    echo "holder detail: command=$(holder_get "$HOLDER_FILE" COMMAND)"
    local reason
    if reason="$(holder_stale_reason)"; then
      echo "holder state: STALE ($reason) — next acquire will reclaim"
      local pids
      pids="$(lock_file_holders)"
      if [ -n "$pids" ]; then
        echo "lock holders (processes with the lock fd open): $pids"
      fi
    fi
  else
    echo "holder: none"
    if [ "$lock_state" = "held" ]; then
      echo "warning: lock is held but no holder metadata (residual process?); pids: $(lock_file_holders)"
    fi
  fi
  local any_waiter=0
  prune_stale_waiters
  if [ "$STALE_WAITERS_REMOVED" -gt 0 ]; then
    echo "pruned stale waiters (dead pid): ${STALE_WAITERS_REMOVED}"
  fi
  if [ -d "$WAITERS_DIR" ]; then
    for wf in "$WAITERS_DIR"/*; do
      [ -e "$wf" ] || continue
      local wpid
      wpid="$(holder_get "$wf" PID)"
      if [ -z "${wpid:-}" ] || ! kill -0 "$wpid" 2>/dev/null; then
        continue
      fi
      if [ "$any_waiter" = "0" ]; then
        echo "waiters:"
        any_waiter=1
      fi
      local wsince wwaited
      wsince="$(holder_get "$wf" STARTED_EPOCH)"
      case "${wsince:-}" in ''|*[!0-9]*) wsince=0 ;; esac
      wwaited=$(( $(now_epoch) - wsince ))
      echo "  - owner=$(holder_get "$wf" OWNER) label=$(holder_get "$wf" LABEL) pid=$(holder_get "$wf" PID) waited=${wwaited}s"
    done
  fi
  if [ "$any_waiter" = "0" ]; then
    echo "waiters: none"
  fi
  if [ -f "$AUDIT_LOG" ]; then
    echo "last break-glass audit: $(tail -n 1 "$AUDIT_LOG")"
  fi
  return 0
}

run_cleanup() {
  if [ -n "${HB_PID:-}" ]; then
    kill "$HB_PID" 2>/dev/null || true
  fi
  clear_holder_if_pid "$$"
  exec 9>&- 2>/dev/null || true
  unregister_waiter
}

cmd_run() {
  if [ "${#REST[@]}" -eq 0 ]; then
    usage_error "run requires a command after '--'"
  fi
  RUN_CMD="$(one_line "${REST[*]}")"
  if [ "$BREAK_GLASS" = "1" ] || [ "$BREAK_GLASS" = "true" ] || [ "$BREAK_GLASS" = "yes" ]; then
    require_break_glass_authorized
    write_break_glass_audit
    echo "heavy-gate: BREAK-GLASS bypass (role=${ROLE} owner=${OWNER}); running without the machine gate. reason: ${REASON}; current holder: $(holder_summary)" >&2
    exec "${REST[@]}"
  fi
  ensure_dirs
  exec 9>>"$LOCKFILE"
  acquire_lock
  local start
  start="$(now_epoch)"
  write_holder "$$" "run" "$OWNER" "$LABEL" "$RUN_CMD" "$TTL" "$start"
  start_heartbeat "$$" "$HEARTBEAT"
  trap 'run_cleanup' EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  local rc=0
  set +e
  "${REST[@]}"
  rc=$?
  set -e
  return "$rc"
}

parse_flags() {
  REST=()
  while [ $# -gt 0 ]; do
    case "$1" in
      --owner) OWNER="${2:?--owner needs a value}"; shift 2 ;;
      --owner=*) OWNER="${1#*=}"; shift ;;
      --label) LABEL="${2:?--label needs a value}"; shift 2 ;;
      --label=*) LABEL="${1#*=}"; shift ;;
      --ttl) TTL="${2:?--ttl needs a value}"; shift 2 ;;
      --ttl=*) TTL="${1#*=}"; shift ;;
      --heartbeat) HEARTBEAT="${2:?--heartbeat needs a value}"; shift 2 ;;
      --heartbeat=*) HEARTBEAT="${1#*=}"; shift ;;
      --max-wait) MAX_WAIT="${2:?--max-wait needs a value}"; shift 2 ;;
      --max-wait=*) MAX_WAIT="${1#*=}"; shift ;;
      --print-interval) PRINT_INTERVAL="${2:?--print-interval needs a value}"; shift 2 ;;
      --print-interval=*) PRINT_INTERVAL="${1#*=}"; shift ;;
      --no-wait) NO_WAIT=1; shift ;;
      --break-glass) BREAK_GLASS=1; shift ;;
      --reason) REASON="${2:?--reason needs a value}"; shift 2 ;;
      --reason=*) REASON="${1#*=}"; shift ;;
      -h|--help) usage; exit 0 ;;
      --) shift; REST=("$@"); break ;;
      -*) usage_error "unknown flag: $1" ;;
      *) REST=("$@"); break ;;
    esac
  done
  require_nonneg_int ttl "$TTL"
  require_nonneg_int heartbeat "$HEARTBEAT"
  require_nonneg_int max-wait "$MAX_WAIT"
  require_nonneg_int print-interval "$PRINT_INTERVAL"
}

main() {
  if [ $# -lt 1 ]; then
    usage >&2
    exit 2
  fi
  local sub=$1
  shift
  case "$sub" in
    -h|--help|help) usage; exit 0 ;;
    acquire) parse_flags "$@"; cmd_acquire ;;
    release) cmd_release ;;
    status) cmd_status ;;
    run) parse_flags "$@"; cmd_run ;;
    __keeper) cmd_keeper "$@" ;;
    *) usage_error "unknown subcommand: $sub" ;;
  esac
}

main "$@"
