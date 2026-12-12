#!/bin/bash
# Builds Crown-Setup-<version>-windows-x64.exe with Inno Setup 6 from a deployed windows-amd64 folder (Crown.exe, ThroneCore.exe
# and the rest, as script/deploy_windows.sh lays them out). Git Bash on Windows.
#   script/build_windows_installer.sh <version> [deploy dir] [output dir]
# The deploy dir defaults to deployment/windows-amd64 and the output dir to deployment, both under the repository root.
# The compiler comes from $ISCC, then from PATH, then from the default install folder.
set -euo pipefail

USAGE="usage: build_windows_installer.sh <version> [deploy dir] [output dir]"
VERSION="${1:?$USAGE}"
VERSION="${VERSION#v}"
VERSION="${VERSION#V}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DEPLOY="$(cd "${2:-$ROOT/deployment/windows-amd64}" && pwd)"
OUT="${3:-$ROOT/deployment}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"

for file in Crown.exe ThroneCore.exe; do
    [[ -f "$DEPLOY/$file" ]] || {
        echo "$DEPLOY/$file not found" >&2
        exit 1
    }
done

# 1.0.0-pre.3 -> 1.0.0.0: Windows file versions take four numbers only.
IFS='.' read -r -a parts <<<"${VERSION%%-*}"
ISCC="${ISCC:-$(command -v iscc.exe || command -v ISCC.exe || echo '/c/Program Files (x86)/Inno Setup 6/ISCC.exe')}"

# ISCC is a native Windows program: stop MSYS from rewriting its /-switches as paths.
MSYS_NO_PATHCONV=1 "$ISCC" /Q \
    "/DAppVersion=$VERSION" \
    "/DAppVersionMajor=${parts[0]:-0}" \
    "/DAppVersionMinor=${parts[1]:-0}" \
    "/DAppVersionPatch=${parts[2]:-0}" \
    "/DAppVersionBuild=${parts[3]:-0}" \
    "/DDeployDir=$(cygpath -w "$DEPLOY")" \
    "/O$(cygpath -w "$OUT")" \
    "$(cygpath -w "$ROOT/script/windows_installer.iss")"

echo "$OUT/Crown-Setup-$VERSION-windows-x64.exe"
