#!/usr/bin/env bash
# Stage the opt-in Core Animation experiment outside the checkout. Never start the UI.
set -euo pipefail
if [[ $(uname -s) != Darwin || $# != 1 || ! -f $1 ]]; then
    echo "Usage on macOS: bash $0 /path/to/softbuffer-0.4.8.crate" >&2
    exit 2
fi
here=$(cd "$(dirname "$0")" && pwd -P)
ui=$(bash "$here/prepare-ui.sh" --counters)
work=$(cd "$ui/../.." && pwd -P)

# Verify the private copy before extraction. No writes to the Cargo registry.
cp -- "$1" "$work/softbuffer.crate"
cd "$work"
echo 'aac18da81ebbf05109ab275b157c22a653bb3c12cf884450179942f81bcbf6c3  softbuffer.crate' |
    shasum -a 256 -c - >&2
mkdir softbuffer
tar -xzf softbuffer.crate -C softbuffer --strip-components=1
git apply --no-index --check --whitespace=error "$here/macos-buffer.patch"
git apply --no-index "$here/macos-buffer.patch"
printf '%s/desktop/ui\n' "$PWD"
