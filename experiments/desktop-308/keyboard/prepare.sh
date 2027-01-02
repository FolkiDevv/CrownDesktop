#!/usr/bin/env bash
# Stage the keyboard trial in a new source tree. No build or app launch.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd -P)
case $# in
    0) ui=$(bash "$here/../prepare-ui.sh" --counters) ;;
    1) ui=$(bash "$here/../prepare-macos-ui.sh" "$1") ;;
    *) echo "Usage: bash $0 [path/to/softbuffer-0.4.8.crate]" >&2; exit 2 ;;
esac
cd "$ui/../.."
git apply --no-index --check --whitespace=error "$here/navigation.patch"
git apply --no-index "$here/navigation.patch"
cp "$here/keyboard.rs" "$ui/src/"
printf '%s\n' "$ui"
