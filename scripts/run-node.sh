#!/usr/bin/env bash
# 用支持 node:sqlite 的 Node 运行脚本（默认 PATH 可能是 v20）。
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/node.sh
. "$ROOT/scripts/lib/node.sh"
NODE_BIN="$(ag_resolve_node)" || { echo "找不到 Node ≥ 22.5" >&2; exit 2; }
exec "$NODE_BIN" "$@"
