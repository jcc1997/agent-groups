#!/usr/bin/env bash
# scripts/lib/node.sh — 解析能跑 hub 的 Node（必须支持 node:sqlite，Node ≥ 22.5）。
#
# 默认 PATH 上的 node 可能是 v20（没有 node:sqlite）；DSH 本身要求 Node ≥ 24.9。
# 解析顺序：AG_NODE_BIN → DSH_NODE_EXECUTABLE → PATH node → fnm v22+ 安装目录（倒序）
#           → Homebrew/系统路径。第一个能 `require('node:sqlite')` 的胜出。
#
# 用法：. "$ROOT/scripts/lib/node.sh"; NODE_BIN="$(ag_resolve_node)" || exit 2

ag_node_can_sqlite() {
  local bin="$1"
  [ -n "$bin" ] && [ -x "$bin" ] || return 1
  "$bin" -e 'require("node:sqlite")' >/dev/null 2>&1
}

ag_resolve_node() {
  local candidates=()
  local bin version fnm_root

  [ -n "${AG_NODE_BIN:-}" ] && candidates+=("$AG_NODE_BIN")
  [ -n "${DSH_NODE_EXECUTABLE:-}" ] && candidates+=("$DSH_NODE_EXECUTABLE")

  if command -v node >/dev/null 2>&1; then
    candidates+=("$(command -v node)")
  fi

  fnm_root="${HOME}/.local/share/fnm/node-versions"
  if [ -d "$fnm_root" ]; then
    while IFS= read -r version; do
      [ -n "$version" ] && candidates+=("$fnm_root/$version/installation/bin/node")
    done < <(ls -1 "$fnm_root" 2>/dev/null | grep -E '^v(2[2-9]|[3-9][0-9])\.' | sort -r)
  fi

  candidates+=("/opt/homebrew/bin/node" "/usr/local/bin/node")

  for bin in "${candidates[@]}"; do
    if ag_node_can_sqlite "$bin"; then
      printf '%s\n' "$bin"
      return 0
    fi
  done

  {
    echo "[node] 找不到支持 node:sqlite 的 Node（需要 Node ≥ 22.5）。"
    echo "[node] 当前 PATH node: $(command -v node 2>/dev/null || echo '<none>') ($(node --version 2>/dev/null || echo '?'))"
    echo "[node] 修复：export AG_NODE_BIN=/path/to/node24，或用 fnm 安装 Node 24（DSH 要求 ≥ 24.9）。"
    echo "[node] 本机可用示例：$HOME/.local/share/fnm/node-versions/v24.14.0/installation/bin/node"
  } >&2
  return 1
}
