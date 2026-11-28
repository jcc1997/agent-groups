#!/usr/bin/env bash
# scripts/slice1-smoke.sh — docs/slice-1.md 验收剧本入口（slice-1.1：会议禁线程 + SQLite 持久化）。
#
#   bash scripts/slice1-smoke.sh            # 真实竖切：真 hub + 真 DSH Host（需要 dsh 与模型凭据）
#   bash scripts/slice1-smoke.sh --stub     # 用假 agent 跑同一套断言（不需要 dsh / 模型）
#   bash scripts/slice1-smoke.sh --keep     # 失败时保留临时 AG_HOME
#
# 退出码：0 全部通过；1 断言失败；2 环境不满足（driver/dsh/凭据/node:sqlite 缺失）或启动失败。
# 具体步骤与断言在 scripts/slice1-smoke.mjs（Node 实现，便于解析 JSON / 轮询 / kill 重启）。
#
# hub 需要 node:sqlite（Node ≥ 22.5）；本机默认 PATH 上的 node 可能是 v20，
# 这里用 scripts/lib/node.sh 解析出正确的 Node 再跑。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# shellcheck source=lib/node.sh
. "$ROOT/scripts/lib/node.sh"

if ! NODE_BIN="$(ag_resolve_node)"; then
  exit 2
fi

echo "[slice1-smoke] node=${NODE_BIN} ($("$NODE_BIN" --version))"
exec "$NODE_BIN" --disable-warning=ExperimentalWarning "${ROOT}/scripts/slice1-smoke.mjs" "$@"
