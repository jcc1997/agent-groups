#!/usr/bin/env bash
# Self-test for scripts/uninstall-node.sh (#107 T107c).
#
# Everything runs under a throwaway HOME with stubbed uname/launchctl/
# systemctl: the real ~/.local/bin, LaunchAgents, systemd and node data are
# never touched.
#
# Covers: macOS LaunchAgent removal (bootout + plist), CLI + ag symlink removal,
# installer PATH block removal, data kept by default, idempotent re-run,
# --keep-binary / --keep-path, --purge-data deletes data + workspace,
# --dry-run touches nothing, Linux systemd --user unit, Linux --system
# --dry-run path, fresh machine (nothing installed), help/errors/purge guard.
#
# Run: bash scripts/test-uninstall-node.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$ROOT/scripts/uninstall-node.sh"
TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-uninstall-node-test.XXXXXX")"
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
assert_not_contains() {
  case "$2" in
    *"$3"*) fail "$1: unexpected [$3] in: $2" ;;
    *) ok "$1" ;;
  esac
}
assert_file() { if [ -f "$2" ]; then ok "$1"; else fail "$1: missing file $2"; fi; }
assert_no_file() { if [ -e "$2" ] || [ -L "$2" ]; then fail "$1: unexpected path $2"; else ok "$1"; fi; }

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
chmod +x "$STUBS/uname" "$STUBS/launchctl" "$STUBS/systemctl"

run_uninstall() { # <home> <os> <shell> [args...]
  local home="$1" os="$2" shell="$3"
  shift 3
  FAKE_LAUNCHCTL_LOG="$home.launchctl.log" \
  FAKE_SYSTEMCTL_LOG="$home.systemctl.log" \
  HOME="$home" SHELL="$shell" FAKE_OS="$os" FAKE_ARCH="x86_64" \
  PATH="$STUBS:$PATH" \
  run bash "$SCRIPT" "$@"
}

write_rc_block() { # <rc-file> <install-dir>
  printf '\n# agent-groups node installer: PATH for ag / agent-groups\n' >>"$1"
  printf 'case ":$PATH:" in *":%s:"*) ;; *) export PATH="%s:$PATH" ;; esac\n' "$2" "$2" >>"$1"
}

seed_mac() { # <home>: installed CLI + LaunchAgent + PATH block + joined data
  mkdir -p "$1/.local/bin" "$1/Library/LaunchAgents" "$1/.agent-groups-node" "$1/.agent-groups-workspace"
  printf 'cli\n' >"$1/.local/bin/agent-groups"
  ln -sfn agent-groups "$1/.local/bin/ag"
  printf '<plist/>\n' >"$1/Library/LaunchAgents/com.agent-groups.node.plist"
  printf '{"hubUrl":"https://hub.example.test","nodeId":"nd-1","token":"secret-node-token"}\n' \
    >"$1/.agent-groups-node/node.json"
  printf 'workspace-file\n' >"$1/.agent-groups-workspace/notes.txt"
  write_rc_block "$1/.zshrc" "$1/.local/bin"
}

# --- 1. macOS: full uninstall keeps data ------------------------------------
H1="$T/home1"
seed_mac "$H1"
run_uninstall "$H1" Darwin /bin/zsh
assert_rc0 "macOS uninstall exits 0"
assert_contains "stops the LaunchAgent (bootout)" "$(cat "$H1.launchctl.log")" "bootout gui/"
assert_no_file "removes the LaunchAgent plist" "$H1/Library/LaunchAgents/com.agent-groups.node.plist"
assert_no_file "removes the agent-groups binary" "$H1/.local/bin/agent-groups"
assert_no_file "removes the ag symlink" "$H1/.local/bin/ag"
assert_not_contains "removes the installer PATH marker from the shell rc" "$(cat "$H1/.zshrc")" "agent-groups node installer: PATH"
assert_not_contains "removes the PATH case line from the shell rc" "$(cat "$H1/.zshrc")" "$H1/.local/bin"
assert_file "keeps node data by default (node.json)" "$H1/.agent-groups-node/node.json"
assert_file "keeps the workspace by default" "$H1/.agent-groups-workspace/notes.txt"
assert_contains "prints the kept data dir" "$OUT" "data kept: $H1/.agent-groups-node"
assert_contains "prints the node id for the Hub revoke" "$OUT" "node id: nd-1"
assert_contains "prints the Hub revoke hint" "$OUT" "执行节点"
assert_not_contains "never prints the node token" "$OUT" "secret-node-token"
assert_contains "prints a done line" "$OUT" "done: service=$H1/Library/LaunchAgents/com.agent-groups.node.plist"

# --- 2. idempotent re-run ---------------------------------------------------
run_uninstall "$H1" Darwin /bin/zsh
assert_rc0 "second uninstall exits 0"
assert_contains "reports no LaunchAgent service file" "$OUT" "no LaunchAgent service file"
assert_contains "reports the binaries as not installed" "$OUT" "not installed: $H1/.local/bin/agent-groups"
assert_contains "reports no installer PATH block" "$OUT" "no installer PATH block"
assert_file "data still kept on re-run" "$H1/.agent-groups-node/node.json"

# --- 3. --keep-binary and --keep-path --------------------------------------
H2="$T/home2"
seed_mac "$H2"
run_uninstall "$H2" Darwin /bin/zsh --keep-binary --keep-path
assert_rc0 "--keep-binary --keep-path exits 0"
assert_file "keeps the agent-groups binary" "$H2/.local/bin/agent-groups"
assert_no_file "service still removed with --keep-binary" "$H2/Library/LaunchAgents/com.agent-groups.node.plist"
assert_contains "keeps the PATH block with --keep-path" "$(cat "$H2/.zshrc")" "agent-groups node installer: PATH"
assert_contains "reports the kept PATH block" "$OUT" "kept PATH block (--keep-path)"
if [ -L "$H2/.local/bin/ag" ]; then ok "keeps the ag symlink"; else fail "ag symlink was removed"; fi

# --- 4. --purge-data deletes data + workspace ------------------------------
H3="$T/home3"
seed_mac "$H3"
run_uninstall "$H3" Darwin /bin/zsh --purge-data
assert_rc0 "--purge-data exits 0"
assert_no_file "purges the data dir" "$H3/.agent-groups-node"
assert_no_file "purges the workspace root" "$H3/.agent-groups-workspace"
assert_contains "reports the deleted data dir" "$OUT" "deleted: $H3/.agent-groups-node"
assert_contains "reports the deleted workspace root" "$OUT" "deleted: $H3/.agent-groups-workspace"

# --- 5. --dry-run --purge-data touches nothing -----------------------------
H4="$T/home4"
seed_mac "$H4"
run_uninstall "$H4" Darwin /bin/zsh --dry-run --purge-data
assert_rc0 "--dry-run --purge-data exits 0"
assert_contains "dry-run plans the service stop" "$OUT" "would run: launchctl bootout gui/"
assert_contains "dry-run plans the service file removal" "$OUT" "would remove service file:"
assert_contains "dry-run plans the binary removal" "$OUT" "would remove: $H4/.local/bin/agent-groups"
assert_contains "dry-run plans the PATH block removal" "$OUT" "would remove the installer PATH block"
assert_contains "dry-run plans the data purge" "$OUT" "would delete: $H4/.agent-groups-node"
assert_file "dry-run keeps the plist" "$H4/Library/LaunchAgents/com.agent-groups.node.plist"
assert_file "dry-run keeps the binary" "$H4/.local/bin/agent-groups"
assert_file "dry-run keeps the data" "$H4/.agent-groups-node/node.json"
assert_contains "dry-run keeps the shell rc block" "$(cat "$H4/.zshrc")" "agent-groups node installer: PATH"
assert_no_file "dry-run does not call launchctl" "$H4.launchctl.log"

# --- 6. Linux systemd --user unit ------------------------------------------
H5="$T/home5"
mkdir -p "$H5/.local/bin" "$H5/.config/systemd/user" "$H5/.agent-groups-node"
printf 'cli\n' >"$H5/.local/bin/agent-groups"
ln -sfn agent-groups "$H5/.local/bin/ag"
printf '[Unit]\n' >"$H5/.config/systemd/user/agent-groups-node.service"
write_rc_block "$H5/.bashrc" "$H5/.local/bin"
run_uninstall "$H5" Linux /bin/bash
assert_rc0 "Linux --user uninstall exits 0"
assert_contains "calls systemctl --user disable --now" "$(cat "$H5.systemctl.log")" "--user disable --now agent-groups-node.service"
assert_contains "calls systemctl --user daemon-reload" "$(cat "$H5.systemctl.log")" "--user daemon-reload"
assert_no_file "removes the user unit file" "$H5/.config/systemd/user/agent-groups-node.service"
assert_not_contains "cleans the bash rc PATH marker" "$(cat "$H5/.bashrc")" "agent-groups node installer: PATH"
assert_no_file "removes the Linux binaries" "$H5/.local/bin/agent-groups"
if [ -d "$H5/.agent-groups-node" ]; then ok "keeps Linux node data by default"; else fail "Linux node data dir was removed"; fi
assert_no_file "does not touch a LaunchAgent on Linux" "$H5/Library/LaunchAgents/com.agent-groups.node.plist"

# --- 7. Linux --system (dry-run) -------------------------------------------
H6="$T/home6"
mkdir -p "$H6"
run_uninstall "$H6" Linux /bin/bash --system --dry-run
assert_rc0 "--system --dry-run exits 0"
assert_contains "--system looks at the system unit path" "$OUT" "/etc/systemd/system/agent-groups-node.service"
assert_contains "--system reports the missing system unit (no --user path)" "$OUT" "no systemd unit: /etc/systemd/system/agent-groups-node.service"
assert_not_contains "--system never touches the --user unit" "$OUT" ".config/systemd/user"
assert_no_file "--system dry-run writes nothing" "$H6/.config/systemd/user/agent-groups-node.service"

# --- 8. fresh machine: nothing installed -----------------------------------
H7="$T/home7"
mkdir -p "$H7"
run_uninstall "$H7" Darwin /bin/zsh
assert_rc0 "fresh machine uninstall exits 0"
assert_contains "reports no service file" "$OUT" "no LaunchAgent service file"
assert_contains "reports no binaries" "$OUT" "not installed: $H7/.local/bin/agent-groups"
assert_contains "reports no PATH block" "$OUT" "no installer PATH block"
assert_contains "reports no data" "$OUT" "no data at: $H7/.agent-groups-node"

# --- 9. errors and guards ---------------------------------------------------
run_uninstall "$H7" Darwin /bin/zsh --bogus
assert_rc_nonzero "unknown argument fails"
assert_contains "unknown argument message" "$ERR" "unknown argument: --bogus"
run_uninstall "$H7" Darwin /bin/zsh --system
assert_rc_nonzero "--system on macOS fails"
assert_contains "--system on macOS message" "$ERR" "--system is Linux only"
run_uninstall "$H7" Darwin /bin/zsh --purge-data --data-dir "$H7"
assert_rc_nonzero "--purge-data refuses the HOME dir"
assert_contains "purge guard message" "$ERR" "refusing to purge unsafe data path"
if [ -d "$H7" ]; then ok "purge guard runs before touching anything"; else fail "purge guard deleted the home dir"; fi
run bash "$SCRIPT" --help
assert_rc0 "--help exits 0"
assert_contains "help shows usage" "$OUT" "usage: scripts/uninstall-node.sh"

if [ "$FAILURES" -gt 0 ]; then
  echo "uninstall-node tests: $FAILURES failure(s)" >&2
  exit 1
fi
echo "uninstall-node tests: all checks passed"
