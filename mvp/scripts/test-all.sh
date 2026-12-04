#!/usr/bin/env bash
# 全量检查：类型 + 各模块测试 + M0 冒烟。集成前必须全绿。
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

echo '== typecheck =='
./node_modules/.bin/tsc --noEmit

echo '== module tests =='
shopt -s nullglob
files=(tests/*.test.ts)
if [ ${#files[@]} -eq 0 ]; then
  echo '（暂无模块测试）'
else
  bash scripts/run-node.sh --test "${files[@]}"
fi

echo '== driver handshake =='
bash scripts/run-node.sh --test driver/test/handshake.test.mjs

echo '== agent module =='
bash scripts/run-node.sh modules/agent/test/agent.test.mjs

echo '== m0 smoke =='
bash scripts/run-node.sh scripts/smoke-m0.mjs

echo '== web build =='
npm run build:web

echo '== m2 team =='
bash scripts/run-node.sh scripts/m2-team-test.mjs

echo '== m3 subscription =='
bash scripts/run-node.sh scripts/m3-subscription-test.mjs

echo '== m5 todos =='
bash scripts/run-node.sh scripts/m5-todos-test.mjs

echo '== m4 runtime =='
bash scripts/run-node.sh scripts/m4-runtime-test.mjs

echo '== m1 api =='
bash scripts/run-node.sh scripts/m1-api-test.mjs

echo '== ALL PASS =='
