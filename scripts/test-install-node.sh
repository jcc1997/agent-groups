#!/usr/bin/env bash
# Self-test for scripts/install-node.sh (#107 T107b).
#
# Everything runs under a throwaway HOME with stubbed uname/launchctl/
# systemctl/curl and a fake agent-groups binary: the real ~/.local/bin,
# LaunchAgents, systemd and the network are never touched.
#
# Covers: macOS LaunchAgent install (binary + ag symlink, plist ProgramArguments
# + PATH, join call, shell rc PATH block), idempotent re-run (same plist, one
# PATH block, no second join), Linux systemd --user unit, Linux --system
# --dry-run (no writes, prints the /etc path), --no-path, existing differing
# service file kept unless --force, --version download URL, help/errors.
#
# Run: bash scripts/test-install-node.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$ROOT/scripts/install-node.sh"
TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-install-node-test.XXXXXX")"
T="$(cd "$T" && pwd -P)"
cleanup() { rm -rf "$T"; }
trap cleanup EXIT

FAILURES=0
fail() { echo "FAIL: $*" >&2; FAILURES=$((FAILURES + 1)); }
ok() { echo "ok: $*"; }

RC=0
OUT=""
ERR=""
run() {
  set +e
  "$@" >"$T/last.out" 2>"$T/last.err"
  RC=$?
  set -e
  OUT="$(cat "$T/last.out")"
  ERR="$(cat "$T/last.err")"
}
assert_rc0() {
  if [ "$RC" -ne 0 ]; then fail "$1: expected exit 0, got $RC; stderr: $ERR"; else ok "$1"; fi
}
assert_rc_nonzero() {
  if [ "$RC" -eq 0 ]; then fail "$1: expected non-zero exit; stdout: $OUT"; else ok "$1"; fi
}
assert_contains() {
  case "$2" in
    *"$3"*) ok "$1" ;;
    *) fail "$1: missing [$3] in: $2" ;;
  esac
}
assert_file() { if [ -f "$2" ]; then ok "$1"; else fail "$1: missing file $2"; fi; }
assert_no_file() { if [ -e "$2" ]; then fail "$1: unexpected path $2"; else ok "$1"; fi; }

# --- stubs ------------------------------------------------------------------
STUBS="$T/stubs"
mkdir -p "$STUBS"

cat >"$STUBS/uname" <<'EOF'
#!/usr/bin/env bash
case "${1:-}" in
  -s) echo "${FAKE_OS:-Darwin}" ;;
  -m) echo "${FAKE_ARCH:-x86_64}" ;;
  *) echo "${FAKE_OS:-Darwin}" ;;
esac
EOF
cat >"$STUBS/launchctl" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"${FAKE_LAUNCHCTL_LOG:?}"
exit 0
EOF
cat >"$STUBS/systemctl" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"${FAKE_SYSTEMCTL_LOG:?}"
exit 0
EOF
cat >"$STUBS/curl" <<'EOF'
#!/usr/bin/env bash
all="$*"
out=""
url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out=${2:-}; shift 2 ;;
    -H) shift 2 ;;
    -K) shift 2 ;;
    -*) shift ;;
    *) url=$1; shift ;;
  esac
done
printf '%s\n' "$all" >>"${FAKE_CURL_LOG:?}"
[ -n "$out" ] || exit 2
printf '#!/usr/bin/env bash\necho "downloaded-binary" >/dev/null\nexit 0\n' >"$out"
chmod 0755 "$out"
EOF
cat >"$STUBS/fake-binary" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"${FAKE_BIN_LOG:?}"
exit 0
EOF
chmod +x "$STUBS/uname" "$STUBS/launchctl" "$STUBS/systemctl" "$STUBS/curl" "$STUBS/fake-binary"

run_install() { # <home> <os> <shell> [args...]
  local home="$1" os="$2" shell="$3"
  shift 3
  FAKE_BIN_LOG="$home.fakebin.log" \
  FAKE_LAUNCHCTL_LOG="$home.launchctl.log" \
  FAKE_SYSTEMCTL_LOG="$home.systemctl.log" \
  FAKE_CURL_LOG="$home.curl.log" \
  HOME="$home" SHELL="$shell" FAKE_OS="$os" FAKE_ARCH="x86_64" \
  PATH="$STUBS:$PATH" \
  run bash "$SCRIPT" "$@"
}

# --- 1. macOS LaunchAgent fresh install -------------------------------------
H1="$T/home1"
mkdir -p "$H1"
run_install "$H1" Darwin /bin/zsh \
  --binary "$STUBS/fake-binary" --hub-url https://hub.example.test \
  --join-token tok-123 --node-name node-a
assert_rc0 "macOS install exits 0"
PLIST="$H1/Library/LaunchAgents/com.agent-groups.node.plist"
assert_file "macOS writes LaunchAgent plist" "$PLIST"
assert_contains "plist runs ag node run --data-dir" "$(cat "$PLIST")" "<string>$H1/.local/bin/ag</string>"
assert_contains "plist has node run subcommand" "$(cat "$PLIST")" "<string>run</string>"
assert_contains "plist sets PATH with ~/.local/bin" "$(cat "$PLIST")" "<string>$H1/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin</string>"
assert_file "installs agent-groups binary" "$H1/.local/bin/agent-groups"
if [ -L "$H1/.local/bin/ag" ] && [ "$(readlink "$H1/.local/bin/ag")" = "agent-groups" ]; then
  ok "installs ag as a relative symlink"
else
  fail "ag symlink missing or wrong: $(readlink "$H1/.local/bin/ag" 2>&1)"
fi
assert_contains "runs ag node join with hub/token/name" "$(cat "$H1.fakebin.log")" \
  "node join --hub https://hub.example.test --token tok-123 --name node-a --data-dir $H1/.agent-groups-node --workspace-root $H1/.agent-groups-workspace"
assert_contains "launchctl bootstrap called" "$(cat "$H1.launchctl.log")" "bootstrap gui/"
assert_contains "launchctl bootout called first" "$(cat "$H1.launchctl.log")" "bootout gui/"
assert_contains "shell rc gets the PATH block" "$(cat "$H1/.zshrc")" "$H1/.local/bin"
assert_contains "shell rc carries the marker" "$(cat "$H1/.zshrc")" "agent-groups node installer: PATH"

# --- 2. idempotent re-run ---------------------------------------------------
mkdir -p "$H1/.agent-groups-node"
printf '{}\n' >"$H1/.agent-groups-node/node.json"
rc_before="$(cat "$H1/.zshrc")"
join_count_before="$(grep -c '' "$H1.fakebin.log")"
launchctl_before="$(grep -c '' "$H1.launchctl.log")"
run_install "$H1" Darwin /bin/zsh \
  --binary "$STUBS/fake-binary" --hub-url https://hub.example.test \
  --join-token tok-123 --node-name node-a
assert_rc0 "second install exits 0"
assert_contains "second run reports service unchanged" "$OUT" "service file unchanged"
assert_contains "second run keeps existing join" "$OUT" "already joined"
if [ "$rc_before" = "$(cat "$H1/.zshrc")" ]; then ok "shell rc unchanged on re-run"; else fail "shell rc changed on re-run"; fi
case "$OUT" in *"PATH block already present"*) ok "PATH block not duplicated" ;; *) fail "PATH block not reported as present: $OUT" ;; esac
if [ "$join_count_before" = "$(grep -c '' "$H1.fakebin.log")" ]; then ok "join not run twice"; else fail "join ran again on re-run"; fi
if [ "$launchctl_before" = "$(grep -c '' "$H1.launchctl.log")" ]; then ok "unchanged service not reloaded"; else fail "service reloaded on re-run"; fi
assert_contains "second run notes binary/state" "$OUT" "done: cli=$H1/.local/bin/ag"

# --- 3. Linux systemd --user unit ------------------------------------------
H2="$T/home2"
mkdir -p "$H2"
run_install "$H2" Linux /bin/bash \
  --binary "$STUBS/fake-binary" --hub-url https://hub.example.test --join-token tok-456
assert_rc0 "Linux install exits 0"
UNIT="$H2/.config/systemd/user/agent-groups-node.service"
assert_file "Linux writes user unit" "$UNIT"
assert_contains "unit ExecStart uses ag node run" "$(cat "$UNIT")" "ExecStart=$H2/.local/bin/ag node run --data-dir $H2/.agent-groups-node"
assert_contains "unit PATH includes ~/.local/bin" "$(cat "$UNIT")" "Environment=PATH=$H2/.local/bin:/usr/local/bin:/usr/bin:/bin"
assert_contains "unit wanted by default.target" "$(cat "$UNIT")" "WantedBy=default.target"
assert_contains "systemctl --user daemon-reload called" "$(cat "$H2.systemctl.log")" "--user daemon-reload"
assert_contains "systemctl --user enable --now called" "$(cat "$H2.systemctl.log")" "--user enable --now agent-groups-node.service"
assert_contains "bash rc gets PATH block" "$(cat "$H2/.bashrc")" "$H2/.local/bin"
assert_no_file "Linux does not write a LaunchAgent" "$H2/Library/LaunchAgents/com.agent-groups.node.plist"

# --- 4. Linux --system --dry-run touches nothing ---------------------------
H3="$T/home3"
mkdir -p "$H3"
run_install "$H3" Linux /bin/bash --system --dry-run --binary "$STUBS/fake-binary"
assert_rc0 "--system --dry-run exits 0"
assert_contains "dry-run prints the system unit path" "$OUT" "/etc/systemd/system/agent-groups-node.service"
assert_contains "dry-run prints ExecStart plan" "$OUT" "would install $STUBS/fake-binary"
assert_no_file "dry-run creates no install dir" "$H3/.local/bin/agent-groups"
assert_no_file "dry-run writes no unit" "$H3/.config/systemd/user/agent-groups-node.service"
assert_no_file "dry-run touches no shell rc" "$H3/.bashrc"

# --- 5. --no-path leaves the shell rc alone --------------------------------
H4="$T/home4"
mkdir -p "$H4"
run_install "$H4" Linux /bin/bash --no-path --binary "$STUBS/fake-binary"
assert_rc0 "--no-path exits 0"
assert_contains "--no-path prints a PATH hint" "$OUT" "PATH not modified (--no-path)"
assert_no_file "--no-path writes no shell rc" "$H4/.bashrc"

# --- 6. existing differing service file: kept unless --force ---------------
H5="$T/home5"
mkdir -p "$H5/Library/LaunchAgents"
printf 'custom-plist-content\n' >"$H5/Library/LaunchAgents/com.agent-groups.node.plist"
run_install "$H5" Darwin /bin/zsh --binary "$STUBS/fake-binary"
assert_rc0 "differing service file run exits 0"
assert_contains "differing service file kept by default" "$(cat "$H5/Library/LaunchAgents/com.agent-groups.node.plist")" "custom-plist-content"
assert_contains "differing service file warns" "$ERR" "--force"
run_install "$H5" Darwin /bin/zsh --binary "$STUBS/fake-binary" --force
assert_rc0 "--force exits 0"
assert_contains "--force overwrites the service file" "$(cat "$H5/Library/LaunchAgents/com.agent-groups.node.plist")" "<key>Label</key>"

# --- 7. --version downloads from the Hub node-dist -------------------------
H6="$T/home6"
mkdir -p "$H6"
run_install "$H6" Linux /bin/bash --version 0.2.0 --hub-url https://hub.example.test --node-token node-tok-1
assert_rc0 "--version install exits 0"
assert_contains "downloads the hub node-dist url" "$(cat "$H6.curl.log")" \
  "https://hub.example.test/api/v1/node-dist/0.2.0/linux-amd64"
assert_contains "download sends the node bearer token" "$(cat "$H6.curl.log")" \
  "Authorization: Bearer node-tok-1"
assert_file "downloaded binary installed" "$H6/.local/bin/agent-groups"

# --- 7b. --version reuses the node token from an existing node.json --------
H6B="$T/home6b"
mkdir -p "$H6B/.agent-groups-node"
printf '{\n  "hubUrl": "https://hub.example.test",\n  "nodeId": "nd-1",\n  "token": "node-tok-file",\n  "name": "n"\n}\n' \
  >"$H6B/.agent-groups-node/node.json"
run_install "$H6B" Linux /bin/bash --version 0.2.0 --hub-url https://hub.example.test
assert_rc0 "--version with node.json exits 0"
assert_contains "node.json token used as bearer" "$(cat "$H6B.curl.log")" \
  "Authorization: Bearer node-tok-file"

# --- 7c. --version without any node token fails clearly --------------------
H6C="$T/home6c"
mkdir -p "$H6C"
run_install "$H6C" Linux /bin/bash --version 0.2.0 --hub-url https://hub.example.test
assert_rc_nonzero "--version without a node token fails"
assert_contains "missing node token message" "$ERR" "node bearer token"

# --- 8. argument errors -----------------------------------------------------
run_install "$T/home7" Linux /bin/bash --binary "$T/no-such-binary"
assert_rc_nonzero "missing --binary fails"
assert_contains "missing --binary message" "$ERR" "not found"
run_install "$T/home7" Linux /bin/bash --join-token tok --binary "$STUBS/fake-binary"
assert_rc_nonzero "--join-token without --hub-url fails"
assert_contains "--join-token message" "$ERR" "--hub-url"
run_install "$T/home7" Darwin /bin/zsh --system --binary "$STUBS/fake-binary"
assert_rc_nonzero "--system on macOS fails"
run bash "$SCRIPT" --help
assert_rc0 "--help exits 0"
assert_contains "help shows usage" "$OUT" "usage: scripts/install-node.sh"

if [ "$FAILURES" -gt 0 ]; then
  echo "install-node tests: $FAILURES failure(s)" >&2
  exit 1
fi
echo "install-node tests: all checks passed"
