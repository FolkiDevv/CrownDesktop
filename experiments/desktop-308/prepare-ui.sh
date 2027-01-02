#!/usr/bin/env bash
# Prepare an isolated renderer source tree. No git checkout, build or launch.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd -P)
if [[ $# -gt 1 || ( $# -eq 1 && $1 != --counters ) ]]; then
    echo "Usage: bash $0 [--counters]" >&2
    exit 2
fi
root=$(cd "$here/../.." && pwd -P)
work=$(mktemp -d "${TMPDIR:-/tmp}/crown-ui-308.XXXXXXXX")
cd "$work"
mkdir -p desktop/ui
for file in Cargo.toml Cargo.lock rust-toolchain.toml build.rs src schema README.md .cargo .gitattributes .gitignore; do
    cp -R "$root/desktop/ui/$file" desktop/ui/
done
git apply --no-index --check "$here/renderer.patch"
git apply --no-index "$here/renderer.patch"
cp "$here/catalog.rs" desktop/ui/src/
if [[ $# -eq 1 ]]; then
    git apply --no-index --check --whitespace=error "$here/counters.patch"
    git apply --no-index "$here/counters.patch"
fi
printf '%s/desktop/ui\n' "$PWD"
