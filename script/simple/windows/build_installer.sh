#!/bin/bash
# Crown: builds the isolated test installer of the Simple Windows x64 build (FolkiDevv/CrownDesktop#309),
# Crown-simple-test-setup-windows-x64.exe, from a script/build_simple.sh windows-x64 build. Git Bash on Windows.
# For test machines only: it is no release asset (docs/agents/release.md), no channel or crown-update.json points at it,
# and Qt's installer (script/windows_installer.iss), build_windows_installer.sh and the workflows stay as they are.
# See docs/design/migration/windows-test-installer.md.
#
#   script/simple/windows/build_installer.sh <package> <out>     from the repository root
#
# <package> is the <out> of build_simple.sh (its stage/Crown is used) or a Crown folder itself. It is checked with
# script/simple/validate.sh first. <out> must be a new or empty folder, or one a build script of the simple build made
# (it holds .crown-simple-out): only such a folder is emptied. Results:
#   <out>/Crown-simple-test-setup-windows-x64.exe
#   <out>/crown-simple-test.ico      the installer's icon, made from res/crown/Crown.png by make_test_icon.ps1
#   <out>/SHA256SUMS                 of the setup and of the three programs it carries
# The compiler comes from $ISCC, then from PATH, then from the default install folder.
set -euo pipefail

USAGE="usage: build_installer.sh <package> <out>"
PACKAGE="${1:?$USAGE}"
OUT="${2:?$USAGE}"
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=script/simple/lib.sh
. "$HERE/../lib.sh"
simple_target windows-x64

REPO="$(cd "$HERE/../../.." && pwd)"
[ "$(pwd)" = "$REPO" ] || simple_fail "run from the repository root, $REPO"
case "$(uname -s)" in
    MINGW* | MSYS* | CYGWIN*) ;;
    *) simple_fail "the Windows installer is built on Windows (Git Bash): Inno Setup and System.Drawing" ;;
esac

[ -d "$PACKAGE" ] || simple_fail "no such folder: $PACKAGE"
PACKAGE="$(cd "$PACKAGE" && pwd)"
if [ -f "$PACKAGE/stage/$ROOT/Crown.exe" ]; then
    STAGE="$PACKAGE/stage"
elif [ -f "$PACKAGE/Crown.exe" ] && [ "$(basename "$PACKAGE")" = "$ROOT" ]; then
    STAGE="$(dirname "$PACKAGE")"
else
    simple_fail "$PACKAGE is neither a build_simple.sh output nor its $ROOT folder"
fi
bash "$REPO/script/simple/validate.sh" windows-x64 "$STAGE"

ISCC="${ISCC:-$(command -v iscc.exe || command -v ISCC.exe || echo '/c/Program Files (x86)/Inno Setup 6/ISCC.exe')}"
[ -f "$ISCC" ] || simple_fail "Inno Setup's ISCC.exe not found: set ISCC"

# Both paths are on Windows. Reject containment in either direction
# before simple_claim_out empties a previous build directory.
output="$(realpath -m "$OUT")"
stage="$(realpath "$STAGE")"
package="$(realpath "$PACKAGE")"
case "${output,,}/" in
    "${stage,,}"/* | "${package,,}"/*) simple_fail "$OUT is inside the package: choose a folder of its own" ;;
esac
case "${stage,,}/" in
    "${output,,}"/*) simple_fail "$OUT contains the package: choose a folder of its own" ;;
esac
OUT="$(simple_claim_out "$OUT" "$REPO")"

ICON="$OUT/crown-simple-test.ico"
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$(cygpath -w "$HERE/make_test_icon.ps1")" \
    "$(cygpath -w "$REPO/res/crown/Crown.png")" "$(cygpath -w "$ICON")"
[ -s "$ICON" ] || simple_fail "make_test_icon.ps1 made no $ICON"

COMMIT="$(tr -d '\r' < "$STAGE/$RES/crown-simple-test.txt" | sed -n 's/^commit: \([0-9a-f]\{7,40\}\)$/\1/p')"
[ -n "$COMMIT" ] || COMMIT=unknown

# ISCC is a native Windows program: stop MSYS from rewriting its /-switches as paths.
MSYS_NO_PATHCONV=1 "$ISCC" /Q \
    "/DStageDir=$(cygpath -w "$STAGE/$ROOT")" \
    "/DIconFile=$(cygpath -w "$ICON")" \
    "/DBuildCommit=$COMMIT" \
    "/DAppVersion=0.0.0-test+${COMMIT:0:12}" \
    "/O$(cygpath -w "$OUT")" \
    "$(cygpath -w "$HERE/crown_simple_test.iss")"

SETUP="$OUT/Crown-simple-test-setup-windows-x64.exe"
[ -s "$SETUP" ] || simple_fail "ISCC made no $SETUP"
(
    cd "$OUT"
    sha256sum "${SETUP##*/}"
    cd "$STAGE"
    sha256sum "$BIN/Crown$EXE" "$BIN/CrownUI$EXE" "$BIN/ThroneCore$EXE"
) > "$OUT/SHA256SUMS"
cat "$OUT/SHA256SUMS"
echo "commit: $COMMIT"
echo "$SETUP"
