#!/usr/bin/env bash
# Clean-environment drill for the Node install/uninstall scripts (#107).
#
# Starts a throwaway Hub (temp data dir + free port) and, in a temp HOME, runs
# the runbook path end to end:
#   1. scripts/install-node.sh --dry-run, then for real
#      (--binary --hub-url --join-token --node-name): ~/.local/bin/{ag,agent-groups},
#      service file, PATH block, `ag node status`, and `ag node run` connecting
#      to the Hub (node online + version/platform/arch + reported runtimes);
#   2. scripts/uninstall-node.sh (default: data kept): service, binaries and
#      PATH block removed, node.json still there;
#   3. reinstall without --join-token while node.json exists -> "already joined";
#   4. scripts/uninstall-node.sh --purge-data -> data dir + workspace removed;
#   5. reinstall without --join-token (no node.json) -> CLI + service installed,
#      no join attempted.
#
# Safety: never touches the real ~/.agent-groups, ~/.local/bin, launchd or
# systemd. HOME is a temp dir, the Hub runs with a temp HOME/data dir, and
# launchctl/systemctl are stubbed on PATH so the scripts only write their
# service file (the drill checks that file and the real connection via
# `ag node run`, not a real service load).
#
# Not part of `make test-helpers` (it starts a real Hub); run directly:
#   bash scripts/test-node-install-drill.sh
# Uses $AG_DRILL_HUB_BIN or bin/agent-groups; if that is missing it builds one
# into the temp dir with scripts/build-binary.sh.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-node-drill.XXXXXX")"
T="$(cd "$T" && pwd -P)"
HUB_PID=""
NODE_PID=""
cleanup() {
  if [ -n "${NODE_PID:-}" ]; then kill "$NODE_PID" 2>/dev/null || true; fi
  if [ -n "${HUB_PID:-}" ]; then kill "$HUB_PID" 2>/dev/null || true; fi
  wait 2>/dev/null || true
  rm -rf "$T"
}
trap cleanup EXIT

FAILURES=0
fail() { echo "FAIL: $*" >&2; FAILURES=$((FAILURES + 1)); }
ok() { echo "ok: $*"; }
assert_contains() {
  case "$2" in
    *"$3"*) ok "$1" ;;
    *) fail "$1: missing [$3] in: $2" ;;
  esac
}
assert_path() { if [ -e "$2" ] || [ -L "$2" ]; then ok "$1"; else fail "$1: missing $2"; fi; }
assert_no_path() { if [ -e "$2" ] || [ -L "$2" ]; then fail "$1: unexpected path $2"; else ok "$1"; fi; }

RC=0
OUT=""
ERR=""
run() {
  set +e
  "$@" >"$T/step.out" 2>"$T/step.err"
  RC=$?
  set -e
  OUT="$(cat "$T/step.out")"
  ERR="$(cat "$T/step.err")"
}
assert_rc0() {
  if [ "$RC" -ne 0 ]; then fail "$1: expected exit 0, got $RC; stderr: $ERR"; else ok "$1"; fi
}

# --- stubs: never let the scripts touch the real launchd/systemd -------------
mkdir -p "$T/stubs"
cat >"$T/stubs/launchctl" <<EOF
#!/usr/bin/env bash
printf '%s\n' "\$*" >>"$T/launchctl.log"
exit 0
EOF
cat >"$T/stubs/systemctl" <<EOF
#!/usr/bin/env bash
printf '%s\n' "\$*" >>"$T/systemctl.log"
exit 0
EOF
chmod +x "$T/stubs/launchctl" "$T/stubs/systemctl"

run_with_home() { # <home> <shell> <cmd...>: run with temp HOME + stub PATH
  local home="$1" shell="$2"
  shift 2
  HOME="$home" SHELL="$shell" PATH="$T/stubs:$PATH" run "$@"
}

# --- hub binary (build into the temp dir when the repo has none) -----------
HUB_BIN="${AG_DRILL_HUB_BIN:-$ROOT/bin/agent-groups}"
if [ ! -x "$HUB_BIN" ]; then
  HUB_BIN="$T/bin/agent-groups"
  echo "no bin/agent-groups found; building one into $HUB_BIN"
  mkdir -p "$T/bin"
  if ! (cd "$ROOT" && ./scripts/build-binary.sh 0.1.0-dev "$HUB_BIN") >"$T/build.log" 2>&1; then
    echo "FAIL: could not build the hub binary:" >&2
    tail -20 "$T/build.log" >&2
    exit 1
  fi
fi

# --- throwaway Hub ----------------------------------------------------------
HUB_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()')"
HUB_URL="http://127.0.0.1:$HUB_PORT"
mkdir -p "$T/hub-home"
HOME="$T/hub-home" AG_NODE_WORKSPACE_ROOT="$T/hub-home/workspace" \
  "$HUB_BIN" hub --data-dir "$T/hub" --port "$HUB_PORT" >"$T/hub.log" 2>&1 &
HUB_PID=$!

TOKEN=""
for _ in $(seq 1 200); do
  TOKEN="$(sed -n 's/.*[?&]token=\([A-Za-z0-9_-]*\).*/\1/p' "$T/hub.log" | head -n 1)"
  if [ -n "$TOKEN" ]; then break; fi
  if ! kill -0 "$HUB_PID" 2>/dev/null; then
    echo "FAIL: temp hub exited early:" >&2
    tail -20 "$T/hub.log" >&2
    exit 1
  fi
  sleep 0.2
done
if [ -z "$TOKEN" ]; then
  echo "FAIL: temp hub did not print a boss token:" >&2
  tail -20 "$T/hub.log" >&2
  exit 1
fi
for _ in $(seq 1 100); do
  if curl -fsS "$HUB_URL/api/v1/health" >/dev/null 2>&1; then break; fi
  sleep 0.2
done
if ! curl -fsS "$HUB_URL/api/v1/health" >/dev/null 2>&1; then
  echo "FAIL: temp hub health check failed" >&2
  tail -20 "$T/hub.log" >&2
  exit 1
fi
ok "temp hub is healthy on $HUB_URL (data dir $T/hub)"

JOIN_JSON="$(curl -fsS -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{}' "$HUB_URL/api/v1/nodes/join-token")"
JOIN_TOKEN="$(printf '%s' "$JOIN_JSON" | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["token"])')"
if [ -n "$JOIN_TOKEN" ]; then ok "issued a one-time join token"; else fail "no join token returned"; exit 1; fi

H="$T/home"
mkdir -p "$H"
INSTALL_DIR="$H/.local/bin"
DATA_DIR="$H/.agent-groups-node"
WS_DIR="$H/.agent-groups-workspace"
PLIST="$H/Library/LaunchAgents/com.agent-groups.node.plist"

# --- 1. install: dry-run then for real --------------------------------------
run_with_home "$H" /bin/zsh bash "$ROOT/scripts/install-node.sh" \
  --binary "$HUB_BIN" --hub-url "$HUB_URL" --join-token "$JOIN_TOKEN" --node-name drill-node --dry-run
assert_rc0 "install --dry-run exits 0"
assert_contains "dry-run plans the CLI install" "$OUT" "would install"
assert_contains "dry-run plans the join" "$OUT" "would run: $INSTALL_DIR/ag node join"
assert_no_path "dry-run writes no binary" "$INSTALL_DIR/agent-groups"
assert_no_path "dry-run writes no plist" "$PLIST"

run_with_home "$H" /bin/zsh bash "$ROOT/scripts/install-node.sh" \
  --binary "$HUB_BIN" --hub-url "$HUB_URL" --join-token "$JOIN_TOKEN" --node-name drill-node
assert_rc0 "install exits 0"
assert_path "installed ~/.local/bin/agent-groups" "$INSTALL_DIR/agent-groups"
if [ -L "$INSTALL_DIR/ag" ] && [ "$(readlink "$INSTALL_DIR/ag")" = "agent-groups" ]; then
  ok "installed ~/.local/bin/ag as a relative symlink"
else
  fail "ag symlink missing or wrong: $(readlink "$INSTALL_DIR/ag" 2>&1)"
fi
assert_path "wrote the service file" "$PLIST"
assert_contains "plist runs ag node run" "$(cat "$PLIST")" "<string>$INSTALL_DIR/ag</string>"
assert_contains "added the PATH block to the shell rc" "$(cat "$H/.zshrc")" "agent-groups node installer: PATH"
assert_contains "launchctl was invoked (stub)" "$(cat "$T/launchctl.log")" "bootstrap gui/"
assert_path "join wrote node.json" "$DATA_DIR/node.json"
assert_contains "install joined the node" "$OUT" "joined node:"

run env HOME="$H" "$INSTALL_DIR/ag" node status --data-dir "$DATA_DIR"
assert_rc0 "ag node status exits 0"
assert_contains "ag node status shows the node name" "$OUT" "node: drill-node"
assert_contains "ag node status shows the hub url" "$OUT" "hub: $HUB_URL"

# --- 2. ag node run connects: hub reports the node online + runtimes --------
HOME="$H" PATH="$INSTALL_DIR:$PATH" \
  "$INSTALL_DIR/ag" node run --data-dir "$DATA_DIR" >"$T/node-run.log" 2>&1 &
NODE_PID=$!

node_summary() { # stdin: /api/v1/nodes JSON -> one key=value line for drill-node
  python3 -c '
import json, sys
d = json.load(sys.stdin)
nodes = (d.get("data") or {}).get("nodes") or []
n = next((x for x in nodes if x.get("name") == "drill-node"), None)
if not n:
    print("found=no")
    sys.exit(0)
caps = n.get("capabilities") or {}
rts = caps.get("runtimes") if isinstance(caps, dict) else None
print("found=yes status=%s version=%s platform=%s arch=%s runtimes=%s" % (
    n.get("status"), n.get("version", ""), n.get("platform", ""), n.get("arch", ""),
    len(rts) if isinstance(rts, list) else "missing"))
'
}

SUMMARY="found=no"
for _ in $(seq 1 200); do
  NODES_JSON="$(curl -fsS -H "Authorization: Bearer $TOKEN" "$HUB_URL/api/v1/nodes" 2>/dev/null || true)"
  if [ -n "$NODES_JSON" ]; then
    SUMMARY="$(printf '%s' "$NODES_JSON" | node_summary)"
  fi
  case "$SUMMARY" in
    *"status=online"*) break ;;
  esac
  if ! kill -0 "$NODE_PID" 2>/dev/null; then
    echo "FAIL: ag node run exited early:" >&2
    tail -20 "$T/node-run.log" >&2
    break
  fi
  sleep 0.2
done
assert_contains "hub reports the node online" "$SUMMARY" "status=online"
case "$SUMMARY" in
  *"version= "*) fail "hub got no node version: $SUMMARY" ;;
  *"version="*) ok "hub got the node version ($SUMMARY)" ;;
  *) fail "no version field in: $SUMMARY" ;;
esac
EXPECT_PLATFORM="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$(uname -m)" in
  x86_64|amd64) EXPECT_ARCH=amd64 ;;
  arm64|aarch64) EXPECT_ARCH=arm64 ;;
  *) EXPECT_ARCH="$(uname -m)" ;;
esac
assert_contains "hub got the node platform" "$SUMMARY" "platform=$EXPECT_PLATFORM"
assert_contains "hub got the node arch" "$SUMMARY" "arch=$EXPECT_ARCH"
case "$SUMMARY" in
  *"runtimes=missing"*) fail "node did not report a runtime list: $SUMMARY" ;;
  *"runtimes="*) ok "hub got the node runtime report ($SUMMARY)" ;;
  *) fail "no runtimes field in: $SUMMARY" ;;
esac
assert_contains "ag node run logged a heartbeat" "$(cat "$T/node-run.log")" "heartbeat ok: drill-node"

kill "$NODE_PID" 2>/dev/null || true
wait "$NODE_PID" 2>/dev/null || true
NODE_PID=""
ok "stopped ag node run"

# --- 3. uninstall keeps data by default -------------------------------------
run_with_home "$H" /bin/zsh bash "$ROOT/scripts/uninstall-node.sh"
assert_rc0 "uninstall exits 0"
assert_no_path "uninstall removed the plist" "$PLIST"
assert_no_path "uninstall removed the agent-groups binary" "$INSTALL_DIR/agent-groups"
assert_no_path "uninstall removed the ag symlink" "$INSTALL_DIR/ag"
case "$(cat "$H/.zshrc")" in
  *"agent-groups node installer: PATH"*) fail "uninstall left the PATH block in .zshrc" ;;
  *) ok "uninstall removed the PATH block from .zshrc" ;;
esac
assert_path "uninstall kept node.json by default" "$DATA_DIR/node.json"
assert_contains "uninstall reports the kept data dir" "$OUT" "data kept: $DATA_DIR"
assert_contains "uninstall prints the hub revoke hint with the node id" "$OUT" "node id:"
assert_contains "uninstall stopped the LaunchAgent (stub)" "$(cat "$T/launchctl.log")" "bootout gui/"

# --- 4. reinstall without --join-token keeps the existing join --------------
cp "$DATA_DIR/node.json" "$T/node.json.before"
run_with_home "$H" /bin/zsh bash "$ROOT/scripts/install-node.sh" --binary "$HUB_BIN" --hub-url "$HUB_URL"
assert_rc0 "reinstall (with node.json, no --join-token) exits 0"
assert_contains "reinstall without --join-token skips the join" "$OUT" "no --join-token"
if cmp -s "$T/node.json.before" "$DATA_DIR/node.json"; then
  ok "node.json left untouched by the reinstall"
else
  fail "node.json changed on reinstall"
fi
assert_path "reinstall restored the CLI" "$INSTALL_DIR/agent-groups"
assert_path "reinstall restored the service file" "$PLIST"
# Passing --join-token while node.json exists must not re-join either.
run_with_home "$H" /bin/zsh bash "$ROOT/scripts/install-node.sh" \
  --binary "$HUB_BIN" --hub-url "$HUB_URL" --join-token "$JOIN_TOKEN"
assert_rc0 "reinstall with --join-token (node.json present) exits 0"
assert_contains "reinstall keeps the existing join (already joined)" "$OUT" "already joined"
if cmp -s "$T/node.json.before" "$DATA_DIR/node.json"; then
  ok "node.json left untouched by the --join-token reinstall"
else
  fail "node.json changed on the --join-token reinstall"
fi

# --- 5. --purge-data removes data + workspace -------------------------------
run_with_home "$H" /bin/zsh bash "$ROOT/scripts/uninstall-node.sh" --purge-data
assert_rc0 "uninstall --purge-data exits 0"
assert_no_path "purge removed the data dir" "$DATA_DIR"
assert_no_path "purge removed the workspace root" "$WS_DIR"
assert_contains "purge reports the deleted data dir" "$OUT" "deleted: $DATA_DIR"

# --- 6. reinstall without a join token installs CLI + service only ----------
run_with_home "$H" /bin/zsh bash "$ROOT/scripts/install-node.sh" --binary "$HUB_BIN" --hub-url "$HUB_URL"
assert_rc0 "fresh reinstall without --join-token exits 0"
assert_contains "reinstall notes there is no join token" "$OUT" "no --join-token"
assert_no_path "no node.json is written without a join" "$DATA_DIR/node.json"
assert_path "reinstall installed the CLI again" "$INSTALL_DIR/agent-groups"
assert_path "reinstall wrote the service file again" "$PLIST"

if [ "$FAILURES" -gt 0 ]; then
  echo "node install drill: $FAILURES failure(s)" >&2
  exit 1
fi
echo "node install drill: all checks passed"
