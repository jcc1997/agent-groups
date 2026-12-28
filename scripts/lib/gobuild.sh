#!/usr/bin/env bash
# Shared reproducible Go build helper for every agent-groups binary: local
# `make build`, `make build-linux`, `make release` and `make node-dist`.
# Keep all build flags here so local helpers, CI release and node-dist can
# never drift apart.
#
# Usage: source this file, then:
#   ag_go_build <goos> <goarch> <version> <output>
#
# Reproducibility: CGO_ENABLED=0 (no host C library/linker), -trimpath (no
# checkout paths), -buildvcs=false (no checkout/VCS metadata) and one fixed
# -ldflags convention (-s -w -X main.version=<version>). Commit/toolchain
# metadata is recorded outside the binary (dist/build-info.json).

ag_build_ldflags() {
  printf '%s' "-s -w -X main.version=$1"
}

ag_go_build() {
  if [ $# -ne 4 ]; then
    echo "ag_go_build: usage: ag_go_build <goos> <goarch> <version> <output>" >&2
    return 2
  fi
  local goos="$1" goarch="$2" version="$3" out="$4"
  case "$version" in
    ""|"."|".."|*[!A-Za-z0-9._-]*)
      echo "ag_go_build: invalid version label: $version" >&2
      return 2
      ;;
  esac
  case "$goos" in
    linux|darwin) ;;
    *) echo "ag_go_build: unsupported GOOS: $goos" >&2; return 2 ;;
  esac
  case "$goarch" in
    amd64|arm64) ;;
    *) echo "ag_go_build: unsupported GOARCH: $goarch" >&2; return 2 ;;
  esac
  mkdir -p "$(dirname "$out")"
  GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
    go build \
      -trimpath \
      -buildvcs=false \
      -ldflags "$(ag_build_ldflags "$version")" \
      -o "$out" \
      ./cmd/agent-groups
}
