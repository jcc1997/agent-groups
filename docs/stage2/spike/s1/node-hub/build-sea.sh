#!/usr/bin/env bash
# S1 Node SEA 构建：macOS arm64 本机构建；Linux amd64 用 node:24 容器构建。
# 注意：系统 PATH 上的 `node` 是 DSH 桌面壳自带的运行时，SEA 被裁剪；必须用官方 Node 构建。
set -euo pipefail
cd "$(dirname "$0")"
ROOT="$(cd .. && pwd)"
ART="$ROOT/artifacts"
TOOLS="$ROOT/tools"
mkdir -p "$ART" "$TOOLS"

FUSE="NODE_SEA_FUSE_fce680ab2cc467b6e072b8b5df1996b2"

resolve_node() {
  if [ -n "${SEA_NODE:-}" ] && [ -x "$SEA_NODE" ]; then echo "$SEA_NODE"; return; fi
  local candidates=(
    "$HOME/.local/share/fnm/node-versions/v24.22.3/installation/bin/node"
    "$HOME/.local/share/fnm/node-versions/v24.14.0/installation/bin/node"
    "/opt/homebrew/opt/node/bin/node"
    "/usr/local/bin/node"
  )
  for candidate in "${candidates[@]}"; do
    if [ -x "$candidate" ]; then echo "$candidate"; return; fi
  done
  echo "[build] no official Node found (PATH node may be DSH runtime); set SEA_NODE" >&2
  exit 1
}
NODE_BIN="$(resolve_node)"
NODE_DIR="$(cd "$(dirname "$NODE_BIN")" && pwd)"
NPM_CLI="$NODE_DIR/../lib/node_modules/npm/bin/npm-cli.js"
echo "[build] node: $NODE_BIN ($("$NODE_BIN" -v))"

ensure_postject() {
  if [ ! -f "$TOOLS/node_modules/postject/dist/cli.js" ]; then
    echo "[build] installing postject into $TOOLS"
    if [ -f "$NPM_CLI" ]; then
      "$NODE_BIN" "$NPM_CLI" install --prefix "$TOOLS" --no-save --no-package-lock postject >/dev/null
    else
      npm install --prefix "$TOOLS" --no-save --no-package-lock postject >/dev/null
    fi
  fi
}

build_darwin() {
  ensure_postject
  echo "[build] sea-config macOS"
  rm -f "$ART/hub-node-darwin-arm64"
  "$NODE_BIN" --experimental-sea-config sea-config.json
  local out="$ART/hub-node-darwin-arm64"
  cp "$NODE_BIN" "$out"
  codesign --remove-signature "$out" 2>/dev/null || true
  "$NODE_BIN" "$TOOLS/node_modules/postject/dist/cli.js" "$out" NODE_SEA_BLOB sea-prep.blob \
    --sentinel-fuse "$FUSE" --macho-segment-name NODE_SEA
  codesign --sign - "$out"
  chmod +x "$out"
  echo "[build] $out ($(du -h "$out" | cut -f1))"
}

build_linux() {
  ensure_postject
  echo "[build] sea-config Linux (docker node:24-bookworm-slim)"
  docker run --rm -v "$ROOT:/w" -w /w/node-hub node:24-bookworm-slim bash -lc '
    set -e
    node --experimental-sea-config sea-config.json
    cp "$(command -v node)" /w/artifacts/hub-node-linux-amd64
    node /w/tools/node_modules/postject/dist/cli.js /w/artifacts/hub-node-linux-amd64 NODE_SEA_BLOB sea-prep.blob \
      --sentinel-fuse NODE_SEA_FUSE_fce680ab2cc467b6e072b8b5df1996b2
  '
  chmod +x "$ART/hub-node-linux-amd64"
  echo "[build] $ART/hub-node-linux-amd64 ($(du -h "$ART/hub-node-linux-amd64" | cut -f1))"
}

case "${1:-all}" in
  darwin) build_darwin ;;
  linux) build_linux ;;
  all) build_darwin; build_linux ;;
  *) echo "usage: $0 [darwin|linux|all]"; exit 2 ;;
esac
