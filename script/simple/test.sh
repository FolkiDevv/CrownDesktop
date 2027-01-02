#!/bin/bash
# Crown: synthetic checks of script/simple/validate.sh and of the output folder guard (simple_claim_out), on fake
# builds of all three targets: files with the right first bytes, never real programs, never run. CI runs it on Linux;
# it runs in Git Bash too. The zip cases need zip and unzip and are skipped without them.
#
#   script/simple/test.sh
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=script/simple/lib.sh
. "$HERE/lib.sh"
VALIDATE="$HERE/validate.sh"
export CROWN_SIMPLE_NO_CODESIGN=1
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

passed=0
failed=0
check() {
    local want="$1" name="$2"
    shift 2
    if "$@" > "$TMP/log" 2>&1; then got=pass; else got=fail; fi
    if [ "$got" = "$want" ]; then
        passed=$((passed + 1))
    else
        failed=$((failed + 1))
        echo "FAIL: $name: expected $want, got $got" >&2
        sed 's/^/    /' "$TMP/log" >&2
    fi
}

# fake <target> <folder>: a build validate.sh accepts.
fake() {
    local target="$1" dir="$2" magic
    simple_target "$target"
    case "$target" in
        windows-x64) magic='MZ\220\0' ;;
        linux-x64) magic='\177ELF' ;;
        macos-arm64) magic='\317\372\355\376' ;;
    esac
    rm -rf "$dir"
    mkdir -p "$dir/$BIN" "$dir/$RES/licenses"
    for name in Crown CrownUI ThroneCore; do
        # shellcheck disable=SC2059 # the magic bytes are printf escapes
        printf "$magic"'synthetic %s\n' "$name" > "$dir/$BIN/$name$EXE"
        chmod 755 "$dir/$BIN/$name$EXE"
    done
    [ "$target" != windows-x64 ] || printf 'MZ\220\0dll\n' > "$dir/$BIN/libcronet.dll"
    echo "GPL-3.0" > "$dir/$RES/LICENSE"
    echo "slint v1.19.1 GPL-3.0-only OR LicenseRef-Slint-Royalty-free-2.0 OR LicenseRef-Slint-Software-3.0" \
        > "$dir/$RES/licenses/rust-crates.txt"
    echo "Crown github.com/sagernet/sing-box v1.0.0" > "$dir/$RES/licenses/go-modules.txt"
    printf 'Crown simple test build\ntarget: %s\n' "$target" > "$dir/$RES/crown-simple-test.txt"
    if [ "$target" = macos-arm64 ]; then
        echo icns > "$dir/Crown.app/Contents/Resources/Crown.icns"
        cat > "$dir/Crown.app/Contents/Info.plist" << EOF
<plist version="1.0"><dict>
	<key>CFBundleExecutable</key>
	<string>Crown</string>
	<key>CFBundleIdentifier</key>
	<string>$SIMPLE_BUNDLE_ID</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
</dict></plist>
EOF
    fi
}

for target in $SIMPLE_TARGETS; do
    simple_target "$target"
    d="$TMP/$target"
    fake "$target" "$d"
    check pass "$target: a complete build" bash "$VALIDATE" "$target" "$d"

    fake "$target" "$d" && rm "$d/$BIN/CrownUI$EXE"
    check fail "$target: no CrownUI" bash "$VALIDATE" "$target" "$d"

    fake "$target" "$d" && : > "$d/$BIN/ThroneCore$EXE"
    check fail "$target: empty ThroneCore" bash "$VALIDATE" "$target" "$d"

    fake "$target" "$d" && printf '#!/bin/sh\n' > "$d/$BIN/Crown$EXE"
    check fail "$target: Crown is no $target program" bash "$VALIDATE" "$target" "$d"

    # Each file or empty directory must be rejected on its own, even below Resources.
    for data in library.sqlite db.SQLITE-wal db.sqlite-shm db.sqlite-journal db.sqlite-other; do
        fake "$target" "$d" && : > "$d/$RES/licenses/$data"
        check fail "$target: $data inside" bash "$VALIDATE" "$target" "$d"
    done
    for library in CrownSimplePreview CrownSimplePreviewVM; do
        for data in "$library" "$library-ipc" "$library-ipc-1000" "$library-transition"; do
            fake "$target" "$d" && mkdir "$d/$RES/licenses/$data"
            check fail "$target: $data inside" bash "$VALIDATE" "$target" "$d"
        done
    done

    fake "$target" "$d" && mkdir "$d/$ROOT/config"
    check fail "$target: user config inside" bash "$VALIDATE" "$target" "$d"

    fake "$target" "$d" && echo qt > "$d/$BIN/Qt6Core.dll"
    check fail "$target: a Qt library inside" bash "$VALIDATE" "$target" "$d"

    fake "$target" "$d" && echo 'needs Qt6Core' >> "$d/$BIN/CrownUI$EXE"
    check fail "$target: CrownUI linked to Qt" bash "$VALIDATE" "$target" "$d"

    fake "$target" "$d" && rm "$d/$RES/licenses/go-modules.txt"
    check fail "$target: no Go module list" bash "$VALIDATE" "$target" "$d"

    fake "$target" "$d" && echo "unlicensed v0.1.0" >> "$d/$RES/licenses/rust-crates.txt"
    check fail "$target: a crate without a license" bash "$VALIDATE" "$target" "$d"

    fake "$target" "$d" && sed -i.bak "s/^target: .*/target: other/" "$d/$RES/crown-simple-test.txt"
    check fail "$target: the build note of another target" bash "$VALIDATE" "$target" "$d"

    for other in $SIMPLE_TARGETS; do
        [ "$other" != "$target" ] || continue
        fake "$other" "$TMP/other"
        check fail "$target: a $other build" bash "$VALIDATE" "$target" "$TMP/other"
    done

    # Only a Linux or macOS host checks the executable bit (validate.sh), and Windows has none.
    case "$(uname -s)-$target" in
        Linux-windows-x64 | Darwin-windows-x64) ;;
        Linux-* | Darwin-*)
            fake "$target" "$d" && chmod 644 "$d/$BIN/CrownUI$EXE"
            check fail "$target: CrownUI not executable" bash "$VALIDATE" "$target" "$d"
            fake "$target" "$d" && chmod 755 "$d/$RES/LICENSE"
            check fail "$target: executable license" bash "$VALIDATE" "$target" "$d"
            ;;
    esac
done

simple_target windows-x64
fake windows-x64 "$TMP/w" && printf 'import VCRUNTIME140.dll\n' >> "$TMP/w/Crown/CrownUI.exe"
check fail "windows-x64: CrownUI needs the Visual C++ runtime" bash "$VALIDATE" windows-x64 "$TMP/w"
fake windows-x64 "$TMP/w" && printf 'api-ms-win-crt-runtime-l1-1-0.dll\n' >> "$TMP/w/Crown/Crown.exe"
check fail "windows-x64: Crown needs the universal CRT" bash "$VALIDATE" windows-x64 "$TMP/w"
fake windows-x64 "$TMP/w" && rm "$TMP/w/Crown/libcronet.dll"
check fail "windows-x64: no libcronet.dll" bash "$VALIDATE" windows-x64 "$TMP/w"

simple_target macos-arm64
fake macos-arm64 "$TMP/m" && sed -i.bak "s/$SIMPLE_BUNDLE_ID/dev.folki.crown/" "$TMP/m/Crown.app/Contents/Info.plist"
check fail "macos-arm64: the app's own bundle identifier" bash "$VALIDATE" macos-arm64 "$TMP/m"
fake macos-arm64 "$TMP/m" && rm "$TMP/m/Crown.app/Contents/Info.plist"
check fail "macos-arm64: no Info.plist" bash "$VALIDATE" macos-arm64 "$TMP/m"
fake macos-arm64 "$TMP/m" && rm "$TMP/m/Crown.app/Contents/Resources/Crown.icns"
check fail "macos-arm64: no icon" bash "$VALIDATE" macos-arm64 "$TMP/m"

if command -v zip > /dev/null && command -v unzip > /dev/null; then
    simple_target linux-x64
    fake linux-x64 "$TMP/z"
    (cd "$TMP/z" && zip -qry -X ../good.zip Crown)
    check pass "linux-x64: a zip with Crown/" bash "$VALIDATE" linux-x64 "$TMP/good.zip"
    mkdir -p "$TMP/z/extra" && echo x > "$TMP/z/extra/file"
    (cd "$TMP/z" && zip -qry -X ../extra.zip Crown extra)
    check fail "linux-x64: a zip with a second folder" bash "$VALIDATE" linux-x64 "$TMP/extra.zip"
else
    echo "zip or unzip missing: the zip cases are skipped"
fi

# The output folder guard; a subshell, as simple_fail exits.
claim() { (simple_claim_out "$@"); }
repo="$TMP/repo"
mkdir -p "$repo/sub" "$TMP/foreign"
echo keep > "$TMP/foreign/file"
check fail "out: a folder holding the repository" claim "$TMP" "$repo"
check fail "out: the repository itself" claim "$repo" "$repo"
check fail "out: a foreign non-empty folder" claim "$TMP/foreign" "$repo"
check pass "out: a foreign file stays" test -f "$TMP/foreign/file"
check pass "out: a new folder" claim "$TMP/new" "$repo"
echo old > "$TMP/new/old"
check pass "out: our folder again" claim "$TMP/new" "$repo"
check fail "out: our folder is emptied" test -e "$TMP/new/old"

echo "simple checks: $passed passed, $failed failed"
[ "$failed" -eq 0 ]
