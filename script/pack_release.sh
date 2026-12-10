#!/bin/bash
# Crown: the release asset of one platform, packed from its deployed folder (deployment/<target>, as the deploy_*.sh
# scripts lay it out). .github/workflows/crown-build.yml runs it after each app build; release.yml publishes what it
# writes.
#
#   pack_release.sh windows <version>   Crown-Setup-windows-x64.exe: the installer of <version>
#                                       (script/build_windows_installer.sh); Git Bash on Windows with Inno Setup 6
#   pack_release.sh linux               Crown-linux-x64.zip: a Crown/ folder with Crown, ThroneCore and the bundled Qt;
#                                       needs zip
#   pack_release.sh macos               Crown-macos-arm64.zip: Crown.app at the root, ad-hoc signed only (the release
#                                       notes tell how to lift the quarantine); macOS only, needs ditto
#
# The asset names carry no version, so that releases/latest/download/<name> and releases/download/preview/<name> are
# fixed download links, and the updater (CrownDesktop#9) finds its asset by them: they are a contract. The version is in
# the release tag, the app (NKR_VERSION) and the installer's version info. <version> is the tag without the v
# (1.0.0-pre.3, 1.0.0). The asset goes to $OUT (default dist/ under the repository root). Debug symbols (Crown.pdb,
# Crown.debug, Crown.dSYM) stay out of every asset.
set -euo pipefail

USAGE="usage: pack_release.sh <windows <version>|linux|macos>"
TARGET="${1:?$USAGE}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DEPLOY="$ROOT/deployment"
OUT="${OUT:-$ROOT/dist}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"

need() {
    [[ -e "$1" ]] || {
        echo "$1 not found: build and deploy the app first" >&2
        exit 1
    }
}

case "$TARGET" in
windows)
    VERSION="${2:?$USAGE}"
    VERSION="${VERSION#v}"
    ASSET="$OUT/Crown-Setup-windows-x64.exe"
    # build_windows_installer.sh names its output with the version; the installer leaves *.pdb out itself.
    built="$(bash "$ROOT/script/build_windows_installer.sh" "$VERSION" "$DEPLOY/windows-amd64" "$OUT" | tail -n 1)"
    mv -f "$built" "$ASSET"
    ;;
linux)
    need "$DEPLOY/linux-amd64/Crown"
    need "$DEPLOY/linux-amd64/ThroneCore"
    ASSET="$OUT/Crown-linux-x64.zip"
    work="$(mktemp -d)"
    trap 'rm -rf "$work"' EXIT
    # A copy under the Crown/ root, without the debug symbols; -a keeps the executable bits and symlinks.
    cp -a "$DEPLOY/linux-amd64" "$work/Crown"
    rm -f "$work/Crown/Crown.debug"
    rm -f "$ASSET"
    (cd "$work" && zip -q -r -y "$ASSET" Crown)
    ;;
macos)
    need "$DEPLOY/darwin-arm64/Crown.app/Contents/MacOS/Crown"
    need "$DEPLOY/darwin-arm64/Crown.app/Contents/MacOS/ThroneCore"
    ASSET="$OUT/Crown-macos-arm64.zip"
    rm -f "$ASSET"
    # ditto keeps the bundle's symlinks, modes and ad-hoc signature as Archive Utility expects them.
    ditto -c -k --sequesterRsrc --keepParent "$DEPLOY/darwin-arm64/Crown.app" "$ASSET"
    ;;
*)
    echo "$USAGE" >&2
    exit 1
    ;;
esac

need "$ASSET"
echo "$ASSET"
