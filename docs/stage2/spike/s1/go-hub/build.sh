#!/usr/bin/env bash
# 构建 S1 Go hub 单文件二进制：
#   - darwin/arm64（本机原生冒烟）
#   - linux/amd64（Docker 冒烟、跨平台交付验证）
# 纯 Go SQLite 驱动 + CGO_ENABLED=0，产物静态链接、无运行时依赖。
set -euo pipefail

cd "$(dirname "$0")"

ARTIFACTS_DIR="${ARTIFACTS_DIR:-../artifacts}"
mkdir -p "$ARTIFACTS_DIR"

export CGO_ENABLED=0
LDFLAGS="-s -w"

echo "==> go build darwin/arm64"
GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$LDFLAGS" -o "$ARTIFACTS_DIR/hub-go-darwin-arm64" .

echo "==> go build linux/amd64"
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o "$ARTIFACTS_DIR/hub-go-linux-amd64" .

echo "==> artifacts"
ls -lh "$ARTIFACTS_DIR"/hub-go-darwin-arm64 "$ARTIFACTS_DIR"/hub-go-linux-amd64
