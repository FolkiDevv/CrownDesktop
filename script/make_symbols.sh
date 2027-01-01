#!/usr/bin/env bash
# Crown: the symbol indexes of one build for the telemetry backend, which names the addresses of crashes by them
# (docs/agents/release.md, «Символы падений»): one file <build-id>.gz for the client and one for the core of each
# platform, made by tools/symindex from the binaries the users get and the debug files built with them. Linux x64, Go
# and curl. .github/workflows/symbols.yml runs it.
#
#   make_symbols.sh <apps> <out> <windows|linux|macos>...
#     <apps>   the artifacts app-windows-x64, app-linux-x64 and app-macos-arm64 of crown-build.yml, a folder each
#
# A binary that gives no index (no debug file, one of another build, no lines) is an ::error:: and the exit code is 1;
# the others are still written.
set -euo pipefail

USAGE="usage: make_symbols.sh <apps> <out> <windows|linux|macos>..."
APPS="$(cd "${1:?$USAGE}" && pwd)"
OUT="${2:?$USAGE}"
shift 2
[ $# -gt 0 ] || { echo "$USAGE" >&2; exit 2; }
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
REPO="${GITHUB_REPOSITORY:-FolkiDevv/CrownDesktop}"
REPO="${REPO#*/}"

# Mozilla's dump_syms reads PDB, DWARF and dSYM alike. Pinned; update the version and the SHA-256 together.
DUMP_SYMS_VERSION=2.3.9
DUMP_SYMS_SHA256=0fc852a86b00337407d9d423cc388a24c3b489ccaaedcf92623cad57af5ca8ad

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
name=dump_syms-x86_64-unknown-linux-gnu
curl -fLsS --retry 3 -o "$work/$name.tar.xz" \
    "https://github.com/mozilla/dump_syms/releases/download/v$DUMP_SYMS_VERSION/$name.tar.xz"
"$ROOT/script/verify_sha256.sh" "$DUMP_SYMS_SHA256" "$work/$name.tar.xz" "dump_syms $DUMP_SYMS_VERSION"
tar xJf "$work/$name.tar.xz" -C "$work"
go build -C "$ROOT/tools/symindex" -buildvcs=false -o "$work/symindex" .

FAILED=0
# index <what> <binary> <symindex arguments...>: writes $OUT/<build-id>.gz.
index() {
    local what=$1 binary=$2 id command=$3
    shift 3
    if id="$("$work/symindex" id "$binary")" &&
        "$work/symindex" "$command" "$@" -o "$OUT/$id.gz" "$binary"; then
        return
    fi
    echo "::error::No symbols of the $what: its crashes will stay addresses (docs/agents/release.md)"
    FAILED=1
}

# client <platform> <binary> <debug file> <checkout of the build>
client() {
    "$work/$name/dump_syms" --inlines "$3" -o "$work/client.sym" || rm -f "$work/client.sym"
    index "$1 client" "$2" client -sym "$work/client.sym" -root "$4" \
        -expect 'Crown::CrashRecord::Render=src/crown/telemetry/CrashRecord.cpp'
    rm -f "$work/client.sym"
}

core() {
    index "$1 core" "$2" core -expect 'main.main=ThroneCore/main.go'
}

for platform in "$@"; do
    case "$platform" in
    windows)
        app="$APPS/app-windows-x64"
        client windows "$app/Crown.exe" "$app/Crown.pdb" "D:\\a\\$REPO\\$REPO"
        core windows "$app/ThroneCore.exe"
        ;;
    linux)
        tar xzf "$APPS/app-linux-x64/app-linux-x64.tgz" -C "$work"
        app="$work/linux-amd64"
        # The build runs in a container, where the checkout is under /__w.
        client linux "$app/Crown" "$app/Crown.debug" "/__w/$REPO/$REPO"
        core linux "$app/ThroneCore"
        rm -rf "$app"
        ;;
    macos)
        tar xzf "$APPS/app-macos-arm64/app-macos-arm64.tgz" -C "$work"
        app="$work/darwin-arm64"
        client macos "$app/Crown.app/Contents/MacOS/Crown" "$app/Crown.dSYM/Contents/Resources/DWARF/Crown" \
            "/Users/runner/work/$REPO/$REPO"
        core macos "$app/Crown.app/Contents/MacOS/ThroneCore"
        rm -rf "$app"
        ;;
    *)
        echo "$USAGE" >&2
        exit 2
        ;;
    esac
done
exit "$FAILED"
