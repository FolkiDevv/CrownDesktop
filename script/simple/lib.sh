#!/bin/bash
# shellcheck disable=SC2034 # the variables simple_target sets are read by the scripts that source this file
# Crown: shared definitions of the simple test build (script/build_simple.sh, script/simple/*). Sourced, not run.
#
# A target is one of the three platforms of the simple build. Its layout is what the Go updater expects of a simple
# archive (core/crown/update: ValidateSimpleArchive): Crown/ with Crown, CrownUI and ThroneCore on Windows and Linux,
# Crown.app with Contents/Info.plist and Contents/MacOS/{Crown,CrownUI,ThroneCore} on macOS.

SIMPLE_TARGETS="windows-x64 linux-x64 macos-arm64"
# The test bundle's identifier on macOS: not the app's dev.folki.crown, so a test run never shares its preferences,
# permissions or Launch Services record with an installed Crown.
SIMPLE_BUNDLE_ID="dev.folki.crown.simple-test"
# The marker of a folder build_simple.sh owns: only such a folder is ever emptied.
SIMPLE_OUT_MARKER=".crown-simple-out"

simple_fail() {
    echo "::error::$*" >&2
    exit 1
}

# simple_target <target>: sets GOOS, GOARCH, EXE (.exe or empty), ROOT (the archive's top folder), BIN (the folder of
# the executables inside the stage), RES (the folder of licenses and build info) and RUST_TRIPLE.
simple_target() {
    case "$1" in
        windows-x64)
            GOOS=windows GOARCH=amd64 EXE=.exe ROOT=Crown BIN=Crown RES=Crown RUST_TRIPLE=x86_64-pc-windows-msvc
            ;;
        linux-x64)
            GOOS=linux GOARCH=amd64 EXE='' ROOT=Crown BIN=Crown RES=Crown RUST_TRIPLE=x86_64-unknown-linux-gnu
            ;;
        macos-arm64)
            GOOS=darwin GOARCH=arm64 EXE='' ROOT=Crown.app BIN=Crown.app/Contents/MacOS RES=Crown.app/Contents/Resources
            RUST_TRIPLE=aarch64-apple-darwin
            ;;
        *) simple_fail "unknown target '$1': one of $SIMPLE_TARGETS" ;;
    esac
}

# simple_host_target: the target this machine builds natively.
simple_host_target() {
    case "$(uname -s)-$(uname -m)" in
        MINGW*-x86_64 | MSYS*-x86_64 | CYGWIN*-x86_64) echo windows-x64 ;;
        Linux-x86_64) echo linux-x64 ;;
        Darwin-arm64) echo macos-arm64 ;;
        *) simple_fail "no simple target for $(uname -s)-$(uname -m)" ;;
    esac
}

# simple_magic <file>: the first four bytes in hex, no spaces.
simple_magic() {
    od -An -tx1 -N4 "$1" | tr -d ' \n'
}

# simple_claim_out <folder> <repository>: makes <folder> ours and empty, prints its absolute path. Refuses a folder
# that holds the repository, and a non-empty one without the marker: only a folder build_simple.sh made is emptied.
simple_claim_out() {
    local out repo
    mkdir -p "$1"
    out="$(cd "$1" && pwd)"
    repo="$(cd "$2" && pwd)"
    case "$repo/" in
        "$out"/*) simple_fail "$out holds the repository: choose a folder of its own" ;;
    esac
    if [ -n "$(ls -A "$out")" ] && [ ! -f "$out/$SIMPLE_OUT_MARKER" ]; then
        simple_fail "$out is not empty and was not made by build_simple.sh: choose a new folder"
    fi
    find "$out" -mindepth 1 -maxdepth 1 ! -name "$SIMPLE_OUT_MARKER" -exec rm -rf {} +
    echo "Crown simple test build output, safe to delete" > "$out/$SIMPLE_OUT_MARKER"
    echo "$out"
}
