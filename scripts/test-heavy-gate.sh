#!/usr/bin/env bash
# Self-test for scripts/heavy-gate.sh (issue #51).
#
# Everything runs against a throwaway AG_HEAVY_GATE_DIR under a temp dir and
# covers: exclusive acquire/release, status, --no-wait, queued waiting with
# holder prints, timeout, stale (dead PID) reclaim, TTL-expired keeper reclaim,
# waiter visibility, run-mode release refusal, and break-glass role gating +
# audit. No network, no real lock, seconds to run.
#
# Run: bash scripts/test-heavy-gate.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
HG="$ROOT/scripts/heavy-gate.sh"
T="$(mktemp -d "${TMPDIR:-/tmp}/ag-heavy-gate-test.XXXXXX")"
GATE="$T/gate"
FAILURES=0
CHECKS=0
BG_PIDS=""

cleanup() {
  for p in $BG_PIDS; do
    kill "$p" 2>/dev/null || true
  done
  AG_HEAVY_GATE_DIR="$GATE" bash "$HG" release >/dev/null 2>&1 || true
  rm -rf "$T"
}
trap cleanup EXIT

ok() { CHECKS=$((CHECKS + 1)); echo "ok: $*"; }
fail() { CHECKS=$((CHECKS + 1)); FAILURES=$((FAILURES + 1)); echo "FAIL: $*" >&2; }

hg() { AG_HEAVY_GATE_DIR="$GATE" bash "$HG" "$@"; }

contains() { # $1 haystack, $2 needle, $3 desc
  case "$1" in
    *"$2"*) ok "$3" ;;
    *) fail "$3 (missing '$2' in: $1)" ;;
  esac
}

wait_holder() { # $1 owner
  local i out
  for i in $(seq 1 100); do
    out="$(hg status 2>/dev/null || true)"
    case "$out" in
      *"holder: owner=$1 "*) return 0 ;;
    esac
    sleep 0.2
  done
  return 1
}

# 1) acquire → status → --no-wait rejection → release → status free
out="$(hg acquire --owner alice --label first --ttl 60 2>&1)" || true
contains "$out" "acquired" "acquire returns success"
out="$(hg status 2>&1)"
contains "$out" "owner=alice" "status shows holder owner"
contains "$out" "label=first" "status shows holder label"
contains "$out" "lock: held" "status shows lock held"
rc=0
out="$(hg acquire --no-wait --owner bob --label second 2>&1)" || rc=$?
if [ "$rc" -eq 75 ]; then ok "--no-wait exits 75"; else fail "--no-wait exit=$rc want 75 ($out)"; fi
contains "$out" "owner=alice" "--no-wait prints the current holder"
contains "$out" "busy" "--no-wait prints busy hint"
out="$(hg release 2>&1)" || fail "release failed: $out"
out="$(hg status 2>&1)"
contains "$out" "lock: free" "status shows lock free after release"
contains "$out" "holder: none" "status shows no holder after release"

# 2) run holds the gate; --no-wait reports mode=run; queued acquire waits
STOP2="$T/stop2"
hg run --owner alice --label sleeper -- sh -c 'while [ ! -f "$1" ]; do sleep 0.2; done' _ "$STOP2" >"$T/run1.log" 2>&1 &
run1=$!
BG_PIDS="$BG_PIDS $run1"
if wait_holder alice; then ok "run acquired the gate"; else fail "run did not acquire the gate"; fi
rc=0
out="$(hg acquire --no-wait --owner bob 2>&1)" || rc=$?
if [ "$rc" -eq 75 ]; then ok "run holder rejects --no-wait"; else fail "run holder --no-wait exit=$rc ($out)"; fi
contains "$out" "mode=run" "--no-wait reports the run-mode holder"
queued_log="$T/queued2.log"
hg acquire --owner bob --label queued --max-wait 25 --print-interval 1 >"$queued_log" 2>&1 &
queued_pid=$!
BG_PIDS="$BG_PIDS $queued_pid"
saw_waiting=0
for i in $(seq 1 50); do
  if grep -q "waiting" "$queued_log" 2>/dev/null; then saw_waiting=1; break; fi
  sleep 0.2
done
if [ "$saw_waiting" = "1" ]; then ok "queued acquire prints holder while waiting"; else fail "queued acquire never printed waiting: $(cat "$queued_log" 2>/dev/null || true)"; fi
contains "$(cat "$queued_log" 2>/dev/null || true)" "owner=alice" "queued acquire names the blocking holder"
touch "$STOP2" # let the run-mode holder finish; the queued acquire takes over
qrc=0
wait "$queued_pid" 2>/dev/null || qrc=$?
if [ "$qrc" -eq 0 ]; then ok "queued acquire eventually succeeds"; else fail "queued acquire exit=$qrc ($(cat "$queued_log" 2>/dev/null || true))"; fi
wait "$run1" 2>/dev/null || true
hg release >/dev/null 2>&1 || true # release bob's gate

# 3) wait timeout: non-zero + hint, does not drop the current holder
hg acquire --owner alice --label hold --ttl 60 >/dev/null 2>&1
rc=0
out="$(hg acquire --owner bob --max-wait 1 --print-interval 1 2>&1)" || rc=$?
if [ "$rc" -eq 124 ]; then ok "max-wait timeout exits 124"; else fail "timeout exit=$rc want 124 ($out)"; fi
contains "$out" "timed out" "timeout message"
contains "$out" "hint:" "timeout prints a hint"
contains "$out" "owner=alice" "timeout reports the holder"
hg release >/dev/null 2>&1

# 4) stale holder state (dead PID) is visible in status and reclaimed
mkdir -p "$GATE/waiters"
cat >"$GATE/holder.env" <<'EOF'
PID=999999
MODE=run
OWNER=ghost
LABEL=old
COMMAND=make check
STARTED_AT=2026-12-29T00:00:00Z
STARTED_EPOCH=1
HEARTBEAT_EPOCH=1
TTL=10
EOF
out="$(hg status 2>&1)"
contains "$out" "STALE" "status flags a stale holder"
contains "$out" "not alive" "stale reason names the dead PID"
out="$(hg acquire --owner alice --label after-stale --ttl 60 2>&1)" || fail "acquire after stale failed: $out"
contains "$out" "stale" "acquire reports reclaiming the stale holder"
hg release >/dev/null 2>&1

# 5) TTL-expired lease with a live gate keeper is auto-reclaimed
hg acquire --owner alice --label ttl --ttl 5 --heartbeat 120 >/dev/null 2>&1
keeper_pid="$(sed -n 's/^PID=//p' "$GATE/holder.env")"
if [ -n "$keeper_pid" ] && kill -0 "$keeper_pid" 2>/dev/null; then ok "ttl keeper is alive"; else fail "ttl keeper pid=$keeper_pid not alive"; fi
stale_hb="$(( $(date +%s) - 100 ))"
awk -v hb="$stale_hb" '/^HEARTBEAT_EPOCH=/{print "HEARTBEAT_EPOCH=" hb; next} {print}' "$GATE/holder.env" >"$GATE/holder.env.tmp"
mv "$GATE/holder.env.tmp" "$GATE/holder.env"
out="$(hg status 2>&1)"
contains "$out" "lease expired" "status reports expired lease"
out="$(hg acquire --owner bob --label reclaimed --max-wait 25 --print-interval 1 2>&1)" || fail "reclaim acquire failed: $out"
contains "$out" "lease expired" "acquire reports the expired lease"
if kill -0 "$keeper_pid" 2>/dev/null; then fail "expired keeper $keeper_pid still alive"; else ok "expired keeper reaped"; fi
hg release >/dev/null 2>&1

# 6) waiters are listed by status
hg acquire --owner alice --label hold --ttl 60 >/dev/null 2>&1
hg acquire --owner bob --label queued --max-wait 25 --print-interval 1 >"$T/queued.log" 2>&1 &
BG_PIDS="$BG_PIDS $!"
waiter_seen=0
for i in $(seq 1 100); do
  out="$(hg status 2>&1)"
  case "$out" in
    *"owner=bob label=queued"*) waiter_seen=1; break ;;
  esac
  sleep 0.2
done
if [ "$waiter_seen" = "1" ]; then ok "status lists the waiting acquire"; else fail "status did not list waiter ($out)"; fi
contains "$out" "waiters:" "status prints a waiters section"
hg release >/dev/null 2>&1 # release alice -> bob acquires
if wait_holder bob; then ok "queued acquire takes over after release"; else fail "queued acquire did not take over"; fi
hg release >/dev/null 2>&1 # release bob

# 7) break-glass: role gate, required reason, CoS bypass + audit
hg acquire --owner alice --label hold --ttl 60 >/dev/null 2>&1
rc=0
out="$(AG_AGENT_ROLE=niuma AG_HEAVY_GATE_DIR="$GATE" bash "$HG" run --break-glass --reason nope -- true 2>&1)" || rc=$?
if [ "$rc" -eq 3 ]; then ok "niuma break-glass refused (exit 3)"; else fail "niuma break-glass exit=$rc want 3 ($out)"; fi
contains "$out" "restricted to CoS/Boss" "break-glass refusal names the role restriction"
rc=0
out="$(AG_AGENT_ROLE=cos AG_HEAVY_GATE_DIR="$GATE" bash "$HG" run --break-glass -- true 2>&1)" || rc=$?
if [ "$rc" -eq 2 ]; then ok "break-glass without --reason refused (exit 2)"; else fail "break-glass no-reason exit=$rc want 2 ($out)"; fi
contains "$out" "--reason" "break-glass without reason explains the requirement"
rc=0
out="$(AG_AGENT_ROLE=cos AG_HEAVY_GATE_DIR="$GATE" bash "$HG" run --break-glass --reason "emergency drill" --owner cos1 --label verify -- sh -c 'echo bypass-ok' 2>&1)" || rc=$?
if [ "$rc" -eq 0 ]; then ok "CoS break-glass bypass runs the command"; else fail "CoS break-glass exit=$rc ($out)"; fi
contains "$out" "bypass-ok" "break-glass command output"
contains "$out" "BREAK-GLASS" "break-glass prints a warning"
audit="$GATE/audit.log"
if [ -f "$audit" ] && grep -q "break_glass" "$audit" && grep -q "role=cos" "$audit" && grep -q "emergency drill" "$audit" && grep -q "holder_owner=alice" "$audit"; then
  ok "break-glass writes the audit log"
else
  fail "break-glass audit missing/incorrect: $(cat "$audit" 2>/dev/null || echo missing)"
fi
hg release >/dev/null 2>&1

# 8) release refuses to signal a run-mode holder (never kills a non-keeper)
hg run --owner alice --label hold -- sh -c 'while [ ! -f "$1" ]; do sleep 0.2; done' _ "$T/stop8" >/dev/null 2>&1 &
run_pid=$!
BG_PIDS="$BG_PIDS $run_pid"
if wait_holder alice; then ok "run holder present for release check"; else fail "run holder missing for release check"; fi
rc=0
out="$(hg release 2>&1)" || rc=$?
if [ "$rc" -ne 0 ]; then ok "release refuses a run-mode holder"; else fail "release accepted a run-mode holder ($out)"; fi
contains "$out" "mode=run" "release refusal explains the run-mode holder"
touch "$T/stop8"
wait "$run_pid" 2>/dev/null || true

# 9) stale waiters (dead PID) are pruned + hidden; live waiters still listed
mkdir -p "$GATE/waiters"
cat >"$GATE/waiters/1798602059.999999" <<'EOF'
PID=999999
OWNER=ghost-waiter
LABEL=old-wait
STARTED_EPOCH=1798602059
COMMAND=make check
EOF
cat >"$GATE/waiters/1.$$" <<EOF
PID=$$
OWNER=alive-waiter
LABEL=live-wait
STARTED_EPOCH=$(date +%s)
COMMAND=make verify
EOF
out="$(hg status 2>&1)"
contains "$out" "pruned stale waiters (dead pid): 1" "status reports pruning the dead waiter"
case "$out" in
  *"ghost-waiter"*) fail "status still lists the dead waiter ($out)" ;;
  *) ok "status omits the dead waiter" ;;
esac
if [ ! -e "$GATE/waiters/1798602059.999999" ]; then ok "dead waiter file removed"; else fail "dead waiter file still present"; fi
contains "$out" "alive-waiter" "status still lists the alive waiter"
rm -f "$GATE/waiters/1.$$"

# a queued acquire prunes dead waiter files too (register_waiter path)
cat >"$GATE/waiters/2.999998" <<'EOF'
PID=999998
OWNER=ghost-waiter2
LABEL=old-wait2
STARTED_EPOCH=1
COMMAND=make check
EOF
hg acquire --owner alice --label hold9 --ttl 60 >/dev/null 2>&1
queued_nine="$T/queued9.log"
hg acquire --owner bob --label queue9 --max-wait 25 --print-interval 1 >"$queued_nine" 2>&1 &
queued_nine_pid=$!
BG_PIDS="$BG_PIDS $queued_nine_pid"
pruned_by_acquire=0
for i in $(seq 1 50); do
  if [ ! -e "$GATE/waiters/2.999998" ]; then pruned_by_acquire=1; break; fi
  sleep 0.2
done
if [ "$pruned_by_acquire" = "1" ]; then ok "queued acquire prunes dead waiter"; else fail "queued acquire did not prune dead waiter"; fi
if grep -q "pruned 1 stale waiter" "$queued_nine" 2>/dev/null; then
  ok "queued acquire reports the prune"
else
  fail "queued acquire prune not reported: $(cat "$queued_nine" 2>/dev/null || true)"
fi
hg release >/dev/null 2>&1 # release alice -> bob acquires
wait "$queued_nine_pid" 2>/dev/null || true
hg release >/dev/null 2>&1 # release bob

echo
if [ "$FAILURES" -ne 0 ]; then
  echo "heavy-gate tests: $((CHECKS - FAILURES))/$CHECKS passed, $FAILURES failed" >&2
  exit 1
fi
echo "heavy-gate tests: all $CHECKS checks passed"
