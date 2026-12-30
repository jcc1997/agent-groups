#!/usr/bin/env bash
# Fast self-test for scripts/verify-parallel.sh (temp dirs only).
#
# Injects fake stage commands to cover:
#   1. all stages pass: stage 1 overlaps, stage 2 runs serially
#      (build -> distributed -> e2e), prints VERIFY OK and exits 0;
#   2. a stage-1 failure: still-running stages are terminated, stage 2 never
#      starts, exit is non-zero, and the failed stage + log are printed;
#   3. a stage-2 distributed failure: e2e never starts, exit is non-zero, and
#      the failed stage log is locatable.
#
# Nothing here touches the real repository or .dev/evidence.
#
# Run: bash scripts/test-verify-parallel.sh
set -u
set -o pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ORCH="$ROOT/scripts/verify-parallel.sh"

TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-verify-parallel-test.XXXXXX")"
cleanup() { rm -rf "$T"; }
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
pass() { echo "ok: $*"; }

wait_gone() {
  local pid="$1" n=0
  while [ "$n" -lt 200 ]; do
    kill -0 "$pid" 2>/dev/null || return 0
    sleep 0.05
    n=$((n + 1))
  done
  return 1
}

write_script() {
  local path="$1"
  cat > "$path"
  chmod +x "$path"
}

# ---------------------------------------------------------------------------
# Case 1: all pass, stage 1 overlaps, stage 2 serial and reuses build.
# ---------------------------------------------------------------------------
case_all_pass() {
  local dir="$T/pass"
  local ev="$dir/evidence"
  local out="$dir/out.txt"
  local rc
  mkdir -p "$dir"

  write_script "$dir/cmd-p1.sh" <<'EOS'
#!/usr/bin/env bash
touch "$TCASE/p1.started"
n=0
while [ ! -f "$TCASE/p2.started" ] && [ "$n" -lt 100 ]; do
  sleep 0.05
  n=$((n + 1))
done
if [ ! -f "$TCASE/p2.started" ]; then
  echo "p1: p2 never started in parallel"
  exit 1
fi
touch "$TCASE/p1.done"
echo "p1 ok"
EOS

  write_script "$dir/cmd-p2.sh" <<'EOS'
#!/usr/bin/env bash
touch "$TCASE/p2.started"
n=0
while [ ! -f "$TCASE/p1.started" ] && [ "$n" -lt 100 ]; do
  sleep 0.05
  n=$((n + 1))
done
if [ ! -f "$TCASE/p1.started" ]; then
  echo "p2: p1 never started in parallel"
  exit 1
fi
touch "$TCASE/p2.done"
echo "p2 ok"
EOS

  write_script "$dir/cmd-build.sh" <<'EOS'
#!/usr/bin/env bash
for f in p1 p2; do
  if [ ! -f "$TCASE/$f.done" ]; then
    echo "build started before stage-1 stage $f finished"
    exit 1
  fi
done
if [ -f "$TCASE/distributed.started" ]; then
  echo "distributed started before build"
  exit 1
fi
printf 'fake-binary\n' > "$TCASE/agent-groups"
touch "$TCASE/build.done"
echo "build ok"
EOS

  write_script "$dir/cmd-distributed.sh" <<'EOS'
#!/usr/bin/env bash
if [ ! -f "$TCASE/build.done" ]; then
  echo "distributed started before build"
  exit 1
fi
if [ -f "$TCASE/e2e.done" ]; then
  echo "e2e ran before distributed"
  exit 1
fi
touch "$TCASE/distributed.done"
echo "distributed ok"
EOS

  write_script "$dir/cmd-e2e.sh" <<'EOS'
#!/usr/bin/env bash
if [ ! -f "$TCASE/distributed.done" ]; then
  echo "e2e started before distributed"
  exit 1
fi
touch "$TCASE/e2e.done"
echo "e2e ok"
EOS

  TCASE="$dir" \
  VERIFY_EVIDENCE_DIR="$ev" \
  VERIFY_BINARY_PATH="$dir/agent-groups" \
  VERIFY_PARALLEL_STAGES="p1 p2" \
  VERIFY_SERIAL_STAGES="build test-distributed e2e" \
  VERIFY_STAGE_CMD_P1="bash '$dir/cmd-p1.sh'" \
  VERIFY_STAGE_CMD_P2="bash '$dir/cmd-p2.sh'" \
  VERIFY_STAGE_CMD_BUILD="bash '$dir/cmd-build.sh'" \
  VERIFY_STAGE_CMD_TEST_DISTRIBUTED="bash '$dir/cmd-distributed.sh'" \
  VERIFY_STAGE_CMD_E2E="bash '$dir/cmd-e2e.sh'" \
    bash "$ORCH" > "$out" 2>&1
  rc=$?
  if [ "$rc" -ne 0 ]; then
    cat "$out" >&2
    fail "all-pass: orchestrator exited $rc"
  fi
  grep -q '^VERIFY OK$' "$out" || { cat "$out" >&2; fail "all-pass: missing VERIFY OK"; }
  grep -q 'total wall-clock:' "$out" || { cat "$out" >&2; fail "all-pass: missing wall-clock line"; }
  grep -q '^VERIFY STAGES$' "$out" || { cat "$out" >&2; fail "all-pass: missing stage timing table"; }
  for f in p1.done p2.done build.done distributed.done e2e.done; do
    [ -f "$dir/$f" ] || fail "all-pass: expected marker $f"
  done
  [ -f "$ev/started.json" ] || fail "all-pass: started.json missing"
  [ -f "$ev/summary.json" ] || fail "all-pass: summary.json missing"
  for s in p1 p2 build test-distributed e2e; do
    [ -f "$ev/$s.log" ] || fail "all-pass: $s.log missing"
  done
  grep -q '"status": "passed"' "$ev/summary.json" || fail "all-pass: summary status is not passed"
  grep -q 'bin/agent-groups sha256:' "$ev/build.log" || fail "all-pass: build.log missing sha256 line"
  pass "all stages pass: parallel overlap, serial build/distributed/e2e, VERIFY OK"
}

# ---------------------------------------------------------------------------
# Case 2: stage-1 failure cancels in-flight stages and skips stage 2.
# ---------------------------------------------------------------------------
case_stage1_failure() {
  local dir="$T/fail1"
  local ev="$dir/evidence"
  local out="$dir/out.txt"
  local rc slow_pid
  mkdir -p "$dir"

  write_script "$dir/cmd-slow.sh" <<'EOS'
#!/usr/bin/env bash
echo $$ > "$TCASE/slow.pid"
touch "$TCASE/slow.started"
sleep 30
EOS

  write_script "$dir/cmd-fail.sh" <<'EOS'
#!/usr/bin/env bash
touch "$TCASE/fail.started"
n=0
while [ ! -f "$TCASE/slow.started" ] && [ "$n" -lt 100 ]; do
  sleep 0.05
  n=$((n + 1))
done
if [ ! -f "$TCASE/slow.started" ]; then
  echo "failing stage: slow stage never started"
  exit 4
fi
echo "boom from failing stage"
exit 3
EOS

  write_script "$dir/cmd-serial.sh" <<'EOS'
#!/usr/bin/env bash
touch "$TCASE/serial.started"
echo "serial stage should not have started"
exit 1
EOS

  TCASE="$dir" \
  VERIFY_EVIDENCE_DIR="$ev" \
  VERIFY_BINARY_PATH="$dir/agent-groups" \
  VERIFY_PARALLEL_STAGES="slow fail" \
  VERIFY_SERIAL_STAGES="build test-distributed e2e" \
  VERIFY_STAGE_CMD_SLOW="bash '$dir/cmd-slow.sh'" \
  VERIFY_STAGE_CMD_FAIL="bash '$dir/cmd-fail.sh'" \
  VERIFY_STAGE_CMD_BUILD="bash '$dir/cmd-serial.sh'" \
  VERIFY_STAGE_CMD_TEST_DISTRIBUTED="bash '$dir/cmd-serial.sh'" \
  VERIFY_STAGE_CMD_E2E="bash '$dir/cmd-serial.sh'" \
    bash "$ORCH" > "$out" 2>&1
  rc=$?

  [ "$rc" -ne 0 ] || { cat "$out" >&2; fail "stage1-fail: expected non-zero exit"; }
  grep -q '^FAILED stage=fail log=' "$out" || { cat "$out" >&2; fail "stage1-fail: missing FAILED stage=fail"; }
  grep -q "log=$ev/fail.log" "$out" || { cat "$out" >&2; fail "stage1-fail: missing failed log path"; }
  if grep -q '^VERIFY OK$' "$out"; then
    cat "$out" >&2
    fail "stage1-fail: printed VERIFY OK"
  fi
  for marker in serial.started build.started distributed.started e2e.started; do
    if [ -f "$dir/$marker" ]; then
      fail "stage1-fail: stage 2 started ($marker)"
    fi
  done
  [ -f "$dir/slow.started" ] || fail "stage1-fail: slow stage never started"
  slow_pid="$(cat "$dir/slow.pid" 2>/dev/null || true)"
  [ -n "$slow_pid" ] || fail "stage1-fail: slow stage pid was not recorded"
  wait_gone "$slow_pid" || fail "stage1-fail: in-flight stage $slow_pid was not terminated"
  grep -q '"status": "failed"' "$ev/summary.json" || fail "stage1-fail: summary status is not failed"
  grep -q '"failedStage": "fail"' "$ev/summary.json" || fail "stage1-fail: summary failedStage is not fail"
  grep -q '"status": "cancelled"' "$ev/summary.json" || fail "stage1-fail: slow stage was not marked cancelled"
  pass "stage-1 failure: in-flight stage killed, stage 2 skipped, FAILED stage+log printed"
}

# ---------------------------------------------------------------------------
# Case 3: stage-2 distributed failure skips e2e and is locatable.
# ---------------------------------------------------------------------------
case_distributed_failure() {
  local dir="$T/fail2"
  local ev="$dir/evidence"
  local out="$dir/out.txt"
  local rc
  mkdir -p "$dir"

  write_script "$dir/cmd-quick.sh" <<'EOS'
#!/usr/bin/env bash
echo "quick parallel stage ok"
EOS

  write_script "$dir/cmd-build.sh" <<'EOS'
#!/usr/bin/env bash
touch "$TCASE/build.started"
printf 'fake-binary\n' > "$TCASE/agent-groups"
echo "build ok"
EOS

  write_script "$dir/cmd-distributed-fail.sh" <<'EOS'
#!/usr/bin/env bash
touch "$TCASE/distributed.started"
echo "distributed harness blew up"
exit 1
EOS

  write_script "$dir/cmd-e2e.sh" <<'EOS'
#!/usr/bin/env bash
touch "$TCASE/e2e.started"
echo "e2e should not have started"
exit 0
EOS

  TCASE="$dir" \
  VERIFY_EVIDENCE_DIR="$ev" \
  VERIFY_BINARY_PATH="$dir/agent-groups" \
  VERIFY_PARALLEL_STAGES="quick" \
  VERIFY_SERIAL_STAGES="build test-distributed e2e" \
  VERIFY_STAGE_CMD_QUICK="bash '$dir/cmd-quick.sh'" \
  VERIFY_STAGE_CMD_BUILD="bash '$dir/cmd-build.sh'" \
  VERIFY_STAGE_CMD_TEST_DISTRIBUTED="bash '$dir/cmd-distributed-fail.sh'" \
  VERIFY_STAGE_CMD_E2E="bash '$dir/cmd-e2e.sh'" \
    bash "$ORCH" > "$out" 2>&1
  rc=$?

  [ "$rc" -ne 0 ] || { cat "$out" >&2; fail "distributed-fail: expected non-zero exit"; }
  grep -q '^FAILED stage=test-distributed log=' "$out" || { cat "$out" >&2; fail "distributed-fail: missing FAILED stage=test-distributed"; }
  grep -q "log=$ev/test-distributed.log" "$out" || { cat "$out" >&2; fail "distributed-fail: missing failed log path"; }
  if grep -q '^VERIFY OK$' "$out"; then
    cat "$out" >&2
    fail "distributed-fail: printed VERIFY OK"
  fi
  [ -f "$dir/distributed.started" ] || fail "distributed-fail: distributed stage never started"
  if [ -f "$dir/e2e.started" ]; then
    fail "distributed-fail: e2e started after distributed failed"
  fi
  grep -q 'distributed harness blew up' "$ev/test-distributed.log" || fail "distributed-fail: failed log does not contain stage output"
  grep -q '"status": "failed"' "$ev/summary.json" || fail "distributed-fail: summary status is not failed"
  grep -q '"failedStage": "test-distributed"' "$ev/summary.json" || fail "distributed-fail: summary failedStage is not test-distributed"
  pass "stage-2 distributed failure: e2e skipped, failed stage log locatable"
}

case_all_pass
case_stage1_failure
case_distributed_failure
echo "test-verify-parallel OK"
