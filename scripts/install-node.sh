#!/usr/bin/env bash
# Install the Agent Groups Node for the current user (#107):
#   - the CLI into <install-dir> (default ~/.local/bin) as both
#     `agent-groups` and the `ag` symlink;
#   - a user service that runs `<install-dir>/ag node run --data-dir <dir>`
#     (macOS launchd LaunchAgent; Linux systemd --user unit, or a system unit
#     with --system);
#   - optionally `ag node join ...` when --hub-url + --join-token are given;
#   - a PATH entry for <install-dir> in the user's shell rc (unless --no-path).
#
# The script is non-interactive (it never prompts; sensible defaults apply) and
# idempotent: re-running keeps an existing node registration, an identical
# service file (not reloaded), and an already-present PATH block untouched. An
# existing service file with different content is kept unless --force is passed.
# It never deletes node data; uninstall/purge is out of scope here.
#
# Usage: scripts/install-node.sh [options]
set -euo pipefail

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "$SCRIPT_DIR/.." && pwd)"
# shellcheck source=lib/sha256.sh
. "$SCRIPT_DIR/lib/sha256.sh"

usage() {
  cat <<'EOF'
usage: scripts/install-node.sh [options]

  --binary <path>        local agent-groups binary to install
                         (default: <repo>/bin/agent-groups or <repo>/bin/ag)
  --version <version>    download the node binary from the Hub node-dist
                         instead: <hub-url>/api/v1/node-dist/<version>/<platform>
                         (needs a node bearer token: --node-token, or an
                         already-joined <data-dir>/node.json)
  --node-token <token>   node bearer token for the --version download
                         (default: the token in <data-dir>/node.json)
  --hub-url <url>        Hub URL (used by --join-token and --version)
  --join-token <token>   one-time join token; runs `ag node join ...` once
  --node-name <name>     node display name for the join (default: hostname)
  --data-dir <dir>       node data dir (default $AG_NODE_HOME or ~/.agent-groups-node)
  --workspace-root <dir> agent workspace root
                         (default $AG_NODE_WORKSPACE_ROOT or ~/.agent-groups-workspace)
  --install-dir <dir>    where the CLI is installed (default ~/.local/bin)
  --no-path              do not edit shell rc files (PATH hint is printed only)
  --system               Linux only: /etc/systemd/system unit instead of --user
  --force                overwrite an existing service file that differs
  --rejoin               run `ag node join` again even if node.json exists
  --dry-run              print what would change; touch nothing
  --yes                  non-interactive (the script never prompts; accepted
                         so copy-pasted install commands can include it)
  -h, --help             show this help
EOF
}

BINARY=""
VERSION=""
NODE_TOKEN=""
HUB_URL=""
JOIN_TOKEN=""
NODE_NAME=""
DATA_DIR=""
WORKSPACE_ROOT=""
INSTALL_DIR=""
NO_PATH=0
SYSTEM_UNIT=0
FORCE=0
REJOIN=0
DRY_RUN=0

while [ $# -gt 0 ]; do
  case "$1" in
    --binary) BINARY=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --binary=*) BINARY=${1#*=}; shift ;;
    --version) VERSION=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --version=*) VERSION=${1#*=}; shift ;;
    --node-token) NODE_TOKEN=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --node-token=*) NODE_TOKEN=${1#*=}; shift ;;
    --hub-url) HUB_URL=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --hub-url=*) HUB_URL=${1#*=}; shift ;;
    --join-token) JOIN_TOKEN=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --join-token=*) JOIN_TOKEN=${1#*=}; shift ;;
    --node-name) NODE_NAME=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --node-name=*) NODE_NAME=${1#*=}; shift ;;
    --data-dir) DATA_DIR=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --data-dir=*) DATA_DIR=${1#*=}; shift ;;
    --workspace-root) WORKSPACE_ROOT=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --workspace-root=*) WORKSPACE_ROOT=${1#*=}; shift ;;
    --install-dir) INSTALL_DIR=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --install-dir=*) INSTALL_DIR=${1#*=}; shift ;;
    --no-path) NO_PATH=1; shift ;;
    --system) SYSTEM_UNIT=1; shift ;;
    --force) FORCE=1; shift ;;
    --rejoin) REJOIN=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    --yes) shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "install-node: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

say() { printf 'install-node: %s\n' "$*"; }
warn() { printf 'install-node: WARN: %s\n' "$*" >&2; }
die() { printf 'install-node: %s\n' "$*" >&2; exit 1; }

os_name="$(uname -s)"
case "$os_name" in
  Darwin) OS=darwin ;;
  Linux) OS=linux ;;
  *) die "unsupported OS: $os_name (want Darwin or Linux)" ;;
esac

case "${HOME:-}" in
  ""|/) die "HOME is not set" ;;
esac

INSTALL_DIR=${INSTALL_DIR:-"$HOME/.local/bin"}
DATA_DIR=${DATA_DIR:-${AG_NODE_HOME:-"$HOME/.agent-groups-node"}}
WORKSPACE_ROOT=${WORKSPACE_ROOT:-${AG_NODE_WORKSPACE_ROOT:-"$HOME/.agent-groups-workspace"}}
INSTALL_DIR=${INSTALL_DIR%/}
DATA_DIR=${DATA_DIR%/}
WORKSPACE_ROOT=${WORKSPACE_ROOT%/}

if [ "$SYSTEM_UNIT" = "1" ] && [ "$OS" != "linux" ]; then
  die "--system is Linux only (macOS uses a per-user LaunchAgent)"
fi

arch_name="$(uname -m)"
case "$arch_name" in
  x86_64|amd64) ARCH=amd64 ;;
  arm64|aarch64) ARCH=arm64 ;;
  *) die "unsupported architecture: $arch_name" ;;
esac
PLATFORM="${OS}-${ARCH}"

tmp_bin=""
cleanup() {
  [ -n "$tmp_bin" ] && [ -e "$tmp_bin" ] && rm -f -- "$tmp_bin" 2>/dev/null || true
}
trap cleanup EXIT

read_node_token() { # <node.json>: print the node bearer token field
  local f="$1"
  if command -v python3 >/dev/null 2>&1; then
    python3 -c 'import json,sys
try:
    print(json.load(open(sys.argv[1])).get("token", ""))
except Exception:
    pass' "$f" 2>/dev/null
  else
    sed -n 's/.*"token"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$f" | head -n 1
  fi
}

# --- 1. source binary -------------------------------------------------------
src_bin=""
if [ -n "$BINARY" ]; then
  [ -f "$BINARY" ] || die "--binary not found: $BINARY"
  [ -x "$BINARY" ] || die "--binary is not executable: $BINARY"
  src_bin="$BINARY"
elif [ -n "$VERSION" ]; then
  [ -n "$HUB_URL" ] || die "--version needs --hub-url (the Hub that hosts node-dist)"
  url="${HUB_URL%/}/api/v1/node-dist/${VERSION}/${PLATFORM}"
  token="$NODE_TOKEN"
  if [ -z "$token" ] && [ -f "$DATA_DIR/node.json" ]; then
    token="$(read_node_token "$DATA_DIR/node.json")"
  fi
  if [ "$DRY_RUN" = "1" ]; then
    say "would download: $url"
  else
    command -v curl >/dev/null 2>&1 || die "curl is required to download $url"
    [ -n "$token" ] || die "--version downloads from the Hub node-dist API, which needs a node bearer token: pass --node-token <token> or reuse an already-joined --data-dir (no node.json in $DATA_DIR); for a fresh machine install the release artifact with --binary <path> first"
    tmp_bin="$(mktemp "${TMPDIR:-/tmp}/agent-groups-node.XXXXXX")"
    say "downloading: $url"
    curl -fsSL -H "Authorization: Bearer $token" -o "$tmp_bin" "$url" || die "download failed: $url"
    chmod 0755 "$tmp_bin"
  fi
  src_bin="$tmp_bin"
else
  for candidate in "$REPO_ROOT/bin/agent-groups" "$REPO_ROOT/bin/ag"; do
    if [ -x "$candidate" ]; then
      src_bin="$candidate"
      break
    fi
  done
  [ -n "$src_bin" ] || die "no binary to install: pass --binary <path>, or --version <v> --hub-url <url>, or run 'make build' first"
fi

# --- 2. install CLI into <install-dir> (agent-groups + ag symlink) ---------
ag_bin="$INSTALL_DIR/ag"
ag_target="$INSTALL_DIR/agent-groups"

if [ "$DRY_RUN" = "1" ]; then
  say "would install ${src_bin:-<downloaded $PLATFORM binary>} -> $ag_target (and symlink $ag_bin -> agent-groups)"
else
  mkdir -p -- "$INSTALL_DIR"
  if [ "$src_bin" != "" ] && [ -f "$ag_target" ] && [ -f "$src_bin" ] \
    && [ "$(sha256_file "$src_bin")" = "$(sha256_file "$ag_target")" ]; then
    say "binary unchanged: $ag_target"
  else
    tmp_install="$ag_target.tmp.$$"
    cp -- "$src_bin" "$tmp_install"
    chmod 0755 "$tmp_install"
    mv -f -- "$tmp_install" "$ag_target"
    say "installed: $ag_target"
  fi
  if [ -L "$ag_bin" ] && [ "$(readlink "$ag_bin")" = "agent-groups" ]; then
    :
  else
    ln -sfn agent-groups "$ag_bin"
    say "linked: $ag_bin -> agent-groups"
  fi
fi

# --- 3. join (optional) -----------------------------------------------------
node_json="$DATA_DIR/node.json"
if [ -z "$JOIN_TOKEN" ]; then
  say "no --join-token: not joining this node (run 'ag node join --hub <url> --token <token>' later, or re-run with --join-token)"
elif [ -f "$node_json" ] && [ "$REJOIN" != "1" ]; then
  say "already joined: $node_json kept (pass --rejoin to register this machine again)"
else
  [ -n "$HUB_URL" ] || die "--join-token needs --hub-url"
  join_args=(node join --hub "$HUB_URL" --token "$JOIN_TOKEN")
  if [ -n "$NODE_NAME" ]; then
    join_args+=(--name "$NODE_NAME")
  fi
  join_args+=(--data-dir "$DATA_DIR" --workspace-root "$WORKSPACE_ROOT")
  if [ "$DRY_RUN" = "1" ]; then
    say "would run: $ag_bin ${join_args[*]}"
  else
    "$ag_bin" "${join_args[@]}"
    say "joined node: $node_json"
  fi
fi

# --- 4. PATH in the user's shell rc (idempotent) ---------------------------
rc_file=""
case "${SHELL:-}" in
  */zsh) rc_file="$HOME/.zshrc" ;;
  */bash) rc_file="$HOME/.bashrc" ;;
  *) rc_file="$HOME/.profile" ;;
esac
if [ "$NO_PATH" = "1" ]; then
  say "PATH not modified (--no-path); add this to your shell rc: export PATH=\"$INSTALL_DIR:\$PATH\""
else
  path_marker="# agent-groups node installer: PATH for ag / agent-groups"
  path_line="case \":\$PATH:\" in *\":$INSTALL_DIR:\"*) ;; *) export PATH=\"$INSTALL_DIR:\$PATH\" ;; esac"
  if [ -f "$rc_file" ] && grep -qF -- "$path_marker" "$rc_file"; then
    say "PATH block already present in $rc_file"
  elif [ "$DRY_RUN" = "1" ]; then
    say "would append the PATH block for $INSTALL_DIR to $rc_file"
  else
    printf '\n%s\n%s\n' "$path_marker" "$path_line" >>"$rc_file"
    say "added PATH block to $rc_file"
  fi
fi

# --- 5. service file + load -------------------------------------------------
service_changed=0
service_path=""

write_service_if_needed() { # <path>: stdin = desired content
  local path="$1" desired
  desired="$(cat)"
  service_path="$path"
  if [ -f "$path" ] && [ "$(cat "$path")" = "$desired" ]; then
    say "service file unchanged: $path"
    service_changed=0
    return 0
  fi
  if [ -f "$path" ] && [ "$FORCE" != "1" ]; then
    warn "service file exists with different content, keeping it: $path (pass --force to overwrite)"
    service_changed=0
    return 0
  fi
  if [ "$DRY_RUN" = "1" ]; then
    say "would write service file: $path"
    service_changed=1
    return 0
  fi
  mkdir -p -- "$(dirname -- "$path")"
  printf '%s\n' "$desired" >"$path"
  say "wrote service file: $path"
  service_changed=1
}

if [ "$OS" = "darwin" ]; then
  plist="$HOME/Library/LaunchAgents/com.agent-groups.node.plist"
  service_path="$plist"
  write_service_if_needed "$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.agent-groups.node</string>
  <key>ProgramArguments</key>
  <array>
    <string>$ag_bin</string>
    <string>node</string>
    <string>run</string>
    <string>--data-dir</string>
    <string>$DATA_DIR</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>$INSTALL_DIR:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>$DATA_DIR/logs/node.out.log</string>
  <key>StandardErrorPath</key>
  <string>$DATA_DIR/logs/node.err.log</string>
</dict>
</plist>
EOF
  if [ "$service_changed" = "1" ]; then
    if command -v launchctl >/dev/null 2>&1; then
      if [ "$DRY_RUN" = "1" ]; then
        say "would run: launchctl bootout gui/$(id -u)/com.agent-groups.node; launchctl bootstrap gui/$(id -u) $plist"
      else
        launchctl bootout "gui/$(id -u)/com.agent-groups.node" >/dev/null 2>&1 || true
        if launchctl bootstrap "gui/$(id -u)" "$plist"; then
          say "loaded LaunchAgent: com.agent-groups.node"
        else
          warn "launchctl bootstrap failed; load it manually: launchctl bootstrap gui/$(id -u) $plist"
        fi
      fi
    else
      warn "launchctl not found; service file installed at $plist (load it in a macOS GUI session)"
    fi
  fi
else
  if [ "$SYSTEM_UNIT" = "1" ]; then
    unit_path="/etc/systemd/system/agent-groups-node.service"
    wanted_by="multi-user.target"
    systemctl_cmd=(systemctl)
    scope="system"
  else
    unit_path="$HOME/.config/systemd/user/agent-groups-node.service"
    wanted_by="default.target"
    systemctl_cmd=(systemctl --user)
    scope="user"
  fi
  write_service_if_needed "$unit_path" <<EOF
[Unit]
Description=Agent Groups Node
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=$ag_bin node run --data-dir $DATA_DIR
Environment=PATH=$INSTALL_DIR:/usr/local/bin:/usr/bin:/bin
Restart=on-failure
RestartSec=5
KillMode=mixed

[Install]
WantedBy=$wanted_by
EOF
  if [ "$service_changed" = "1" ]; then
    if command -v systemctl >/dev/null 2>&1; then
      if [ "$DRY_RUN" = "1" ]; then
        say "would run: ${systemctl_cmd[*]} daemon-reload; ${systemctl_cmd[*]} enable --now agent-groups-node.service"
      else
        if "${systemctl_cmd[@]}" daemon-reload && "${systemctl_cmd[@]}" enable --now agent-groups-node.service; then
          say "enabled systemd unit ($scope): agent-groups-node.service"
        else
          warn "systemctl ($scope) enable failed; run: ${systemctl_cmd[*]} daemon-reload && ${systemctl_cmd[*]} enable --now agent-groups-node.service"
        fi
      fi
    else
      warn "systemctl not found; unit installed at $unit_path (enable it manually)"
    fi
  fi
fi

say "done: cli=$ag_bin, data-dir=$DATA_DIR, service=$service_path"
if [ ! -f "$node_json" ] && [ "$DRY_RUN" != "1" ]; then
  say "next: run 'ag node join --hub <hub-url> --token <join-token> --name <node-name>' (or re-run this script with --hub-url/--join-token), then the service will connect"
fi
