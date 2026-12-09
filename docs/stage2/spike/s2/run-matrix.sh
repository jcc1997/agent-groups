#!/usr/bin/env bash
# S2 矩阵：构建 hub + adapters，起 hub，跑 4 runtime × 最便宜模型 × 一条回合。
set -euo pipefail
cd "$(dirname "$0")"
ROOT="$(cd ../.. && pwd)"

# 从 DSH 凭据里取 opencode-go key（不打印）
eval "$(python3 - <<'EOF'
import os, re
cred=os.path.expanduser('~/.dsh/.credentials.yaml')
key=None
if os.path.exists(cred):
    for line in open(cred):
        m=re.match(r'\s*OPENCODE_GO_API_KEY:\s*(\S+)', line)
        if m: key=m.group(1)
if key:
    print(f"export OPENCODE_GO_API_KEY={key}")
    print(f"export OPENCODE_API_KEY={key}")
else:
    print('echo "[matrix] OPENCODE_GO_API_KEY not found" >&2')
EOF
)"

echo "[matrix] building hub + adapters"
(cd hub && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o hub .)
(cd adapters/dsh && bash build.sh)
for rt in codex claude pi; do
  if [ ! -x "adapters/$rt/adapter" ]; then
    echo "[matrix] missing adapter: adapters/$rt/adapter (build it first)" >&2
    exit 1
  fi
done

PORT="${S2_PORT:-18099}"
./hub/hub --port "$PORT" --adapters "$PWD/adapters" > artifacts/hub.log 2>&1 &
HUB_PID=$!
trap 'kill $HUB_PID 2>/dev/null || true' EXIT
for i in $(seq 1 50); do
  if curl -s "http://127.0.0.1:$PORT/api/health" >/dev/null 2>&1; then break; fi
  sleep 0.2
done
echo "[matrix] hub pid=$HUB_PID port=$PORT"

S2_HUB="http://127.0.0.1:$PORT" node tools/matrix.mjs
