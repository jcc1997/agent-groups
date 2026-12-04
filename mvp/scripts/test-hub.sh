#!/usr/bin/env bash
# scripts/test-hub.sh — 用「支持 node:sqlite 的 Node」跑 hub 单测。
#
#   bash scripts/test-hub.sh            # node --test hub/
#   bash scripts/test-hub.sh --watch?   # 不支持；直接多余参数透传给 node --test
#
# 默认 PATH 上的 node 可能是 v20（没有 node:sqlite，store/server 测试会被 skip 或失败）；
# 这个脚本按 scripts/lib/node.sh 的规则解析出正确的 Node 再跑，所以：
#   - PATH node v24：全部测试真跑；
#   - PATH node v20：也会自动回退到 fnm 的 Node 24，全部测试真跑。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/node.sh
. "$ROOT/scripts/lib/node.sh"

if ! NODE_BIN="$(ag_resolve_node)"; then
  exit 2
fi

echo "[test-hub] node=${NODE_BIN} ($("$NODE_BIN" --version))"
exec "$NODE_BIN" --disable-warning=ExperimentalWarning --test "$ROOT/hub/**/*.test.js" "$@"
