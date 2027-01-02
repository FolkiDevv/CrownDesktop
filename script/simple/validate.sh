#!/bin/bash
# Crown: checks a simple test build without running any of its programs.
#
#   script/simple/validate.sh <target> <folder>   <folder> holds the archive's top folder (Crown/ or Crown.app)
#   script/simple/validate.sh <target> <zip>      the same inside the zip, which must hold that folder alone
#
# Checks: the three executables are there, non-empty, executable and built for the target; ThroneCore's companion
# libraries are there when it needs them; nothing of Qt or of the user's data (config/, update/) is inside; on
# Windows CrownUI and Crown need no Visual C++ runtime; the licenses and the build note; on macOS Info.plist and,
# when codesign exists, the ad-hoc signature. Prints every failure, exits 1 if there was one.
set -euo pipefail

USAGE="usage: validate.sh <target> <folder|zip>"
TARGET="${1:?$USAGE}"
INPUT="${2:?$USAGE}"
# shellcheck source=script/simple/lib.sh
. "$(dirname "$0")/lib.sh"
simple_target "$TARGET"

errors=0
bad() {
    echo "::error::$TARGET: $*" >&2
    errors=$((errors + 1))
}

if [ -f "$INPUT" ]; then
    command -v unzip > /dev/null || simple_fail "unzip is needed to check $INPUT"
    TMP="$(mktemp -d)"
    trap 'rm -rf "$TMP"' EXIT
    # A path that leaves the archive's folder is refused before anything is unpacked.
    if unzip -Z1 "$INPUT" | grep -Eq '(^|/)\.\.(/|$)|^/'; then
        simple_fail "$INPUT has a path outside its folder"
    fi
    tops="$(unzip -Z1 "$INPUT" | sed 's|/.*||' | sort -u)"
    [ "$tops" = "$ROOT" ] || bad "the zip must hold $ROOT alone, it holds: $(tr '\n' ' ' <<< "$tops")"
    unzip -q "$INPUT" -d "$TMP"
    DIR="$TMP"
elif [ -d "$INPUT" ]; then
    DIR="$INPUT"
else
    simple_fail "no such folder or zip: $INPUT"
fi
[ -d "$DIR/$ROOT" ] || simple_fail "no $ROOT in $INPUT"

case "$TARGET" in
    windows-x64) want=4d5a ;;      # MZ
    linux-x64) want=7f454c46 ;;    # ELF
    macos-arm64) want=cffaedfe ;;  # Mach-O 64-bit, little endian
esac
for name in Crown CrownUI ThroneCore; do
    file="$DIR/$BIN/$name$EXE"
    if [ ! -f "$file" ]; then
        bad "missing $BIN/$name$EXE"
        continue
    fi
    [ -s "$file" ] || bad "$BIN/$name$EXE is empty"
    # Windows has no executable bit: Git Bash makes one up from the name and first bytes, so only a Linux or macOS
    # host checks it.
    case "$(uname -s)" in
        MINGW* | MSYS* | CYGWIN*) ;;
        *) [ "$GOOS" = windows ] || [ -x "$file" ] || bad "$BIN/$name$EXE is not executable" ;;
    esac
    magic="$(simple_magic "$file")"
    case "$magic" in
        "$want"*) ;;
        *) bad "$BIN/$name$EXE is not a $TARGET executable (starts with $magic)" ;;
    esac
done

# Match the updater's mode check. On some shared volumes chmod appears
# to succeed but every file is still marked executable in the ZIP.
if [ "$GOOS" != windows ]; then
    while IFS= read -r -d '' file; do
        case "$file" in
            "$DIR/$BIN/Crown" | "$DIR/$BIN/CrownUI" | "$DIR/$BIN/ThroneCore") continue ;;
        esac
        bad "${file#"$DIR/"} is executable: use a filesystem with Unix permissions"
    done < <(find "$DIR/$ROOT" -type f \( -perm -100 -o -perm -010 -o -perm -001 \) -print0)
fi

# What a static CRT leaves out: a clean Windows need not have the Visual C++ redistributable (desktop/ui/.cargo).
if [ "$GOOS" = windows ]; then
    for name in Crown CrownUI; do
        file="$DIR/$BIN/$name$EXE"
        [ -f "$file" ] || continue
        if grep -aiqE 'vcruntime140(_1)?\.dll|msvcp140\.dll|api-ms-win-crt-' "$file"; then
            bad "$name$EXE imports the Visual C++ runtime: build CrownUI from desktop/ui, where .cargo/config.toml links it statically"
        fi
    done
    [ -f "$DIR/$BIN/libcronet.dll" ] || bad "missing $BIN/libcronet.dll, ThroneCore's naive outbound"
fi

# The simple build runs without Qt: no Qt library, plugin or translation, and no binary that loads one.
qt="$(find "$DIR/$ROOT" \( -iname 'Qt6*' -o -iname 'libQt6*' -o -iname '*.qm' -o -name platforms -o -name imageformats \
    -o -name Frameworks -o -name PlugIns -o -iname 'Throne.exe' \) -print)"
[ -z "$qt" ] || bad "Qt files in the simple build: $(tr '\n' ' ' <<< "$qt")"
for name in Crown CrownUI; do
    file="$DIR/$BIN/$name$EXE"
    [ -f "$file" ] || continue
    if grep -aqE 'Qt6Core|libQt6Core|QtCore\.framework' "$file"; then
        bad "$name$EXE references Qt"
    fi
done

# The updater keeps these in an installation; an archive never carries them, nor user data.
for name in config update; do
    [ ! -e "$DIR/$ROOT/$name" ] || bad "$ROOT/$name must not be in the build: it is the user's"
done
# Profile IPC directories also carry a numeric uid on Unix.
data="$(find "$DIR/$ROOT" \( -iname '*.db' -o -iname 'crown.json' -o -iname '*.log' \
    -o -iname '*.sqlite' -o -iname '*.sqlite-*' \
    -o \( -type d \( -iname CrownSimplePreview -o -iname CrownSimplePreviewVM \
        -o -iname CrownSimplePreview-ipc -o -iname CrownSimplePreviewVM-ipc \
        -o -iname 'CrownSimplePreview-ipc-[0-9]*' -o -iname 'CrownSimplePreviewVM-ipc-[0-9]*' \
        -o -iname CrownSimplePreview-transition -o -iname CrownSimplePreviewVM-transition \) \) \) -print)"
[ -z "$data" ] || bad "user data in the build: $(tr '\n' ' ' <<< "$data")"

for file in LICENSE licenses/rust-crates.txt licenses/go-modules.txt crown-simple-test.txt; do
    [ -s "$DIR/$RES/$file" ] || bad "missing or empty $RES/$file"
done
if [ -f "$DIR/$RES/licenses/rust-crates.txt" ]; then
    # cargo tree prints a crate without a license field with nothing after its version.
    unlicensed="$(awk 'NF < 3' "$DIR/$RES/licenses/rust-crates.txt")"
    [ -z "$unlicensed" ] || bad "Rust crates without a license: $(tr '\n' ' ' <<< "$unlicensed")"
fi
if [ -f "$DIR/$RES/crown-simple-test.txt" ] && ! grep -qx "target: $TARGET" "$DIR/$RES/crown-simple-test.txt"; then
    bad "$RES/crown-simple-test.txt is not for $TARGET"
fi

if [ "$GOOS" = darwin ]; then
    plist="$DIR/$ROOT/Contents/Info.plist"
    if [ ! -s "$plist" ]; then
        bad "missing Crown.app/Contents/Info.plist"
    else
        for pair in "CFBundleExecutable=Crown" "CFBundleIdentifier=$SIMPLE_BUNDLE_ID" "CFBundlePackageType=APPL"; do
            key="${pair%%=*}"
            value="${pair#*=}"
            tr -d '\n\t ' < "$plist" | grep -qF "<key>$key</key><string>$value</string>" \
                || bad "Info.plist: $key is not $value"
        done
    fi
    [ -s "$DIR/$ROOT/Contents/Resources/Crown.icns" ] || bad "missing Crown.app/Contents/Resources/Crown.icns"
    # CROWN_SIMPLE_NO_CODESIGN=1: the synthetic checks (script/simple/test.sh), whose files are no real programs.
    if [ -z "${CROWN_SIMPLE_NO_CODESIGN:-}" ] && command -v codesign > /dev/null; then
        codesign --verify --deep --strict "$DIR/$ROOT" || bad "Crown.app: codesign --verify failed"
    fi
fi

if [ "$errors" -gt 0 ]; then
    echo "$TARGET: $errors problem(s) in $INPUT" >&2
    exit 1
fi
echo "$TARGET: $INPUT is a valid simple test build"
