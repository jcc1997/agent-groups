#!/usr/bin/env bash
# Portable SHA-256 helper shared by deploy/backup/restore scripts.
# Source this file and call: hash="$(sha256_file "$path")"
# Order: sha256sum (Linux coreutils), shasum -a 256 (macOS), openssl dgst -sha256.

sha256_file() {
  if [ $# -ne 1 ] || [ ! -f "$1" ]; then
    echo "sha256_file: file not found: ${1:-}" >&2
    return 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$1" | awk '{print $NF}'
  else
    echo "sha256_file: no SHA-256 tool found (need sha256sum, shasum or openssl)" >&2
    return 1
  fi
}
