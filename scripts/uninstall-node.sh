#!/usr/bin/env bash
# Uninstall the Agent Groups Node from the current user (#107 T107c), the
# counterpart to scripts/install-node.sh:
#   - stop and remove the node service (macOS LaunchAgent plist; Linux systemd
#     --user unit by default, or the system unit with --system);
#   - remove <install-dir>/ag (symlink) and <install-dir>/agent-groups
#     (--keep-binary keeps both);
#   - remove the PATH block the installer added to the shell rc
#     (--keep-path keeps it);
#   - KEEP node data (data dir + workspace root) by default and print where it
#     is and how to delete it; only --purge-data deletes them (printing the
#     paths first; --dry-run only prints).
#
# The script is non-interactive (it never prompts) and idempotent: a missing
# service, binary or PATH block is fine (exit 0). It never talks to the Hub:
# revoke the node there first (the hint at the end says where).
#
# Usage: scripts/uninstall-node.sh [options]
set -euo pipefail

usage() {
  cat <<'EOF'
usage: scripts/uninstall-node.sh [options]

  --install-dir <dir>    where the CLI was installed (default ~/.local/bin)
  --data-dir <dir>       node data dir
                         (default $AG_NODE_HOME or ~/.agent-groups-node)
  --workspace-root <dir> agent workspace root
                         (default $AG_NODE_WORKSPACE_ROOT or ~/.agent-groups-workspace)
  --keep-binary          keep <install-dir>/ag and <install-dir>/agent-groups
  --keep-path            keep the installer PATH block in the shell rc
  --purge-data           DELETE the data dir and the workspace root
                         (default: keep them; only this flag deletes data)
  --system               Linux only: remove the /etc/systemd/system unit
                         instead of the --user unit
  --dry-run              print what would change; touch nothing
  --yes                  non-interactive (the script never prompts; accepted
                         so copy-pasted commands can include it)
  -h, --help             show this help

Uninstalling does not revoke the node in the Hub. Revoke it first:
Hub -> 设置 -> 执行节点 -> 撤销, or DELETE /api/v1/nodes/<node-id> with a boss
token; otherwise the Hub keeps an offline node row.
EOF
}

INSTALL_DIR=""
DATA_DIR=""
WORKSPACE_ROOT=""
KEEP_BINARY=0
KEEP_PATH=0
PURGE_DATA=0
SYSTEM_UNIT=0
DRY_RUN=0

while [ $# -gt 0 ]; do
  case "$1" in
    --install-dir) INSTALL_DIR=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --install-dir=*) INSTALL_DIR=${1#*=}; shift ;;
    --data-dir) DATA_DIR=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --data-dir=*) DATA_DIR=${1#*=}; shift ;;
    --workspace-root) WORKSPACE_ROOT=${2:-}; shift 2 || { usage >&2; exit 2; } ;;
    --workspace-root=*) WORKSPACE_ROOT=${1#*=}; shift ;;
    --keep-binary) KEEP_BINARY=1; shift ;;
    --keep-path) KEEP_PATH=1; shift ;;
    --purge-data) PURGE_DATA=1; shift ;;
    --system) SYSTEM_UNIT=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    --yes) shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "uninstall-node: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

say() { printf 'uninstall-node: %s\n' "$*"; }
warn() { printf 'uninstall-node: WARN: %s\n' "$*" >&2; }
die() { printf 'uninstall-node: %s\n' "$*" >&2; exit 1; }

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

# Refuse obviously wrong purge targets before touching anything: never delete
# /, $HOME or an empty path (data is only removed with --purge-data).
if [ "$PURGE_DATA" = "1" ]; then
  for dir in "$DATA_DIR" "$WORKSPACE_ROOT"; do
    case "$dir" in
      ""|"/"|"$HOME") die "refusing to purge unsafe data path: '${dir}'" ;;
    esac
  done
fi

# --- 1. stop + remove the service -------------------------------------------
remove_service_file() { # <path>
  local path="$1"
  if [ "$DRY_RUN" = "1" ]; then
    say "would remove service file: $path"
    return 0
  fi
  rm -f -- "$path"
  say "removed service file: $path"
}

if [ "$OS" = "darwin" ]; then
  plist="$HOME/Library/LaunchAgents/com.agent-groups.node.plist"
  label="com.agent-groups.node"
  if [ -f "$plist" ]; then
    if [ "$DRY_RUN" = "1" ]; then
      say "would run: launchctl bootout gui/$(id -u)/$label"
    elif command -v launchctl >/dev/null 2>&1; then
      launchctl bootout "gui/$(id -u)/$label" >/dev/null 2>&1 || true
      say "stopped LaunchAgent: $label"
    else
      warn "launchctl not found; remove the service manually: launchctl bootout gui/$(id -u)/$label"
    fi
    remove_service_file "$plist"
  else
    say "no LaunchAgent service file: $plist (nothing to stop)"
  fi
else
  if [ "$SYSTEM_UNIT" = "1" ]; then
    unit_path="/etc/systemd/system/agent-groups-node.service"
    systemctl_cmd=(systemctl)
    scope="system"
  else
    unit_path="$HOME/.config/systemd/user/agent-groups-node.service"
    systemctl_cmd=(systemctl --user)
    scope="user"
  fi
  if [ -f "$unit_path" ]; then
    if [ "$DRY_RUN" = "1" ]; then
      say "would run: ${systemctl_cmd[*]} disable --now agent-groups-node.service"
    elif command -v systemctl >/dev/null 2>&1; then
      "${systemctl_cmd[@]}" disable --now agent-groups-node.service >/dev/null 2>&1 || true
      say "stopped systemd unit ($scope): agent-groups-node.service"
    else
      warn "systemctl not found; stop the unit manually: ${systemctl_cmd[*]} disable --now agent-groups-node.service"
    fi
    remove_service_file "$unit_path"
    if command -v systemctl >/dev/null 2>&1; then
      if [ "$DRY_RUN" = "1" ]; then
        say "would run: ${systemctl_cmd[*]} daemon-reload"
      else
        "${systemctl_cmd[@]}" daemon-reload >/dev/null 2>&1 || true
      fi
    fi
  else
    say "no systemd unit: $unit_path (nothing to stop)"
  fi
fi

# --- 2. remove the CLI (unless --keep-binary) -------------------------------
ag_bin="$INSTALL_DIR/ag"
ag_target="$INSTALL_DIR/agent-groups"
if [ "$KEEP_BINARY" = "1" ]; then
  say "kept CLI binaries (--keep-binary): $ag_bin, $ag_target"
else
  for path in "$ag_bin" "$ag_target"; do
    if [ -L "$path" ] || [ -e "$path" ]; then
      if [ "$DRY_RUN" = "1" ]; then
        say "would remove: $path"
      else
        rm -f -- "$path"
        say "removed: $path"
      fi
    else
      say "not installed: $path"
    fi
  done
fi

# --- 3. remove the installer PATH block (unless --keep-path) ----------------
rc_file=""
case "${SHELL:-}" in
  */zsh) rc_file="$HOME/.zshrc" ;;
  */bash) rc_file="$HOME/.bashrc" ;;
  *) rc_file="$HOME/.profile" ;;
esac
path_marker="# agent-groups node installer: PATH for ag / agent-groups"
if [ "$KEEP_PATH" = "1" ]; then
  say "kept PATH block (--keep-path) in $rc_file"
elif [ -f "$rc_file" ] && grep -qF -- "$path_marker" "$rc_file"; then
  if [ "$DRY_RUN" = "1" ]; then
    say "would remove the installer PATH block from $rc_file"
  else
    tmp_rc="$(mktemp "${TMPDIR:-/tmp}/agent-groups-rc.XXXXXX")"
    # Drop the marker line and the single `case ... PATH ...` line right after.
    awk -v marker="$path_marker" '
      skip_next { skip_next = 0; next }
      $0 == marker { skip_next = 1; next }
      { print }
    ' "$rc_file" >"$tmp_rc"
    cat -- "$tmp_rc" >"$rc_file"
    rm -f -- "$tmp_rc"
    say "removed installer PATH block from $rc_file"
  fi
else
  say "no installer PATH block in $rc_file"
fi

# --- 4. node data: kept by default, deleted only with --purge-data ---------
node_json="$DATA_DIR/node.json"

json_field() { # <file> <key>: print a top-level string field without printing tokens
  local f="$1" key="$2"
  if command -v python3 >/dev/null 2>&1; then
    python3 -c 'import json,sys
try:
    v = json.load(open(sys.argv[1])).get(sys.argv[2], "")
    print(v if isinstance(v, str) else "")
except Exception:
    pass' "$f" "$key" 2>/dev/null
  else
    sed -n "s/.*\"$key\"[[:space:]]*:[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p" "$f" | head -n 1
  fi
}

if [ -f "$node_json" ]; then
  node_id="$(json_field "$node_json" nodeId)"
  hub_url="$(json_field "$node_json" hubUrl)"
  say "revoke this node in the Hub first: Hub -> 设置 -> 执行节点 -> 撤销 (or DELETE /api/v1/nodes/<node-id> with a boss token)"
  if [ -n "$node_id" ]; then
    say "  node id: $node_id${hub_url:+ (hub: $hub_url)}"
  fi
else
  say "revoke this node in the Hub first if it was joined (Hub -> 设置 -> 执行节点 -> 撤销)"
fi

if [ "$PURGE_DATA" != "1" ]; then
  for dir in "$DATA_DIR" "$WORKSPACE_ROOT"; do
    if [ -e "$dir" ]; then
      say "data kept: $dir (pass --purge-data to delete; node.json holds the node token)"
    else
      say "no data at: $dir"
    fi
  done
else
  for dir in "$DATA_DIR" "$WORKSPACE_ROOT"; do
    if [ -e "$dir" ]; then
      if [ "$DRY_RUN" = "1" ]; then
        say "would delete: $dir"
      else
        rm -rf -- "$dir"
        say "deleted: $dir"
      fi
    else
      say "not present: $dir"
    fi
  done
fi

say "done: service=$([ "$OS" = "darwin" ] && echo "$HOME/Library/LaunchAgents/com.agent-groups.node.plist" || echo "${unit_path:-}"), install-dir=$INSTALL_DIR, data-dir=$DATA_DIR"
