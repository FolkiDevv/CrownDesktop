#!/usr/bin/env bash
# Checks a downloaded file against its pinned SHA-256 and fails the build when they differ.
# Usage: script/verify_sha256.sh <sha256> <file> [<what it is, for the error>]
# The pins live next to their URLs: .github/workflows/crown-build.yml, .github/actions/core-toolchain/action.yml and
# script/build_go.sh. docs/agents/upstream-sync.md says when and how to update them.
set -euo pipefail

if [[ $# -lt 2 || $# -gt 3 ]]; then
  echo "usage: $0 <sha256> <file> [<what it is>]" >&2
  exit 2
fi
expected=$(printf '%s' "$1" | tr 'A-F' 'a-f')
file=$2
what=${3:-$file}

if [[ ! "$expected" =~ ^[0-9a-f]{64}$ ]]; then
  echo "::error::$what: the pinned SHA-256 '$1' is not 64 hex digits" >&2
  exit 1
fi
if [[ ! -f "$file" ]]; then
  echo "::error::$what: $file does not exist" >&2
  exit 1
fi

# sha256sum on Linux and Git Bash, shasum on macOS.
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum -b "$file" | cut -d' ' -f1)
else
  actual=$(shasum -a 256 -b "$file" | cut -d' ' -f1)
fi

if [[ "$actual" != "$expected" ]]; then
  echo "::error::$what: SHA-256 mismatch for $file: expected $expected, got $actual. The file changed upstream or was tampered with; check it and update the pin." >&2
  exit 1
fi
echo "$what: SHA-256 OK ($actual)"
