#!/bin/bash
# Builds CrownDesktop for windows-amd64 on this machine the way CI does. Paths: kit/machine.env (reference/BUILD.md).
#
#   build-crown.sh <worktree> [core|gui|deploy|all|run|clean]...   (default: all)
#
#   core    Go core (script/build_go.sh)          -> <wt>/build-crown/core/deployment/windows-amd64/
#   gui     Qt/C++ GUI (CMake + Ninja, MSVC 14.44) -> <wt>/build/Crown.exe (Throne.exe before PR #47)
#   deploy  script/deploy_windows.sh: exe + core   -> <wt>/build-crown/deployment/windows-amd64/
#   all     core gui deploy
#   run     starts the deployed Crown.exe (detached) and prints its PID
#   clean   removes <wt>/build and <wt>/build-crown
#
# Env: CROWN_JOBS (default 6), CROWN_BUILD_TYPE (default RelWithDebInfo), CROWN_DASHBOARD=1 to embed the
# sing-box web dashboard (fetched into <wt>/res/dashboard, untracked), CROWN_NO_SCCACHE=1.
set -euo pipefail

die() { echo "build-crown: $*" >&2; exit 1; }
[[ $# -ge 1 ]] || die "usage: build-crown.sh <worktree> [core|gui|deploy|all|run|clean]..."
WT=$(cd "$1" && pwd) || die "no such worktree: $1"
shift
[[ -f "$WT/CMakeLists.txt" && -f "$WT/script/build_go.sh" ]] || die "$WT is not a CrownDesktop checkout"
STEPS=("${@:-all}")

# shellcheck source=/dev/null
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
# shellcheck source=/dev/null
. "$CROWN_TOOLCHAINS/env.sh"

# Build trees live on the NVMe C: drive (user decision 2026-12-10): <wt>/build and <wt>/build-crown are junctions to
# $CROWN_BUILD_ROOT/<worktree name>/. Removing the junction (rm -rf <wt>/build) leaves the target on C:.
# Cleanup at the end of the project: rm -rf $CROWN_BUILD_ROOT and the GOCACHE that env.sh sets.
BUILD_ROOT=$CROWN_BUILD_ROOT
link_to_c() { # link_to_c <path inside wt>
  local p=$1 target
  if [[ -e "$p" || -L "$p" ]]; then return 0; fi   # existing dir or junction: keep (old builds stay on D:)
  target="$BUILD_ROOT/$(basename "$WT")/$(basename "$p")"
  mkdir -p "$target"
  powershell.exe -NoProfile -Command "New-Item -ItemType Junction -Path '$(cygpath -w "$p")' -Target '$(cygpath -w "$target")' | Out-Null" \
    || die "junction $p -> $target failed"
}
link_to_c "$WT/build"
link_to_c "$WT/build-crown"

JOBS=${CROWN_JOBS:-6}
BUILD_TYPE=${CROWN_BUILD_TYPE:-RelWithDebInfo}
OUT="$WT/build-crown"                       # gitignored (/build-*)
CORE_DEST="$OUT/core/deployment/windows-amd64"
DEPLOY_DEST="$OUT/deployment/windows-amd64"
LOGS="$OUT/logs"
mkdir -p "$LOGS"

timed() { # timed <name> <cmd...>: runs cmd with its output in $LOGS/<name>.log
  local name=$1 start rc=0; shift
  start=$(date +%s)
  mkdir -p "$LOGS"
  echo "==> $name (log: $LOGS/$name.log)"
  "$@" > "$LOGS/$name.log" 2>&1 || rc=$?
  if [[ $rc -ne 0 ]]; then
    tail -n 40 "$LOGS/$name.log" >&2
    die "$name failed (exit $rc), full log: $LOGS/$name.log"
  fi
  echo "    $name done in $(( $(date +%s) - start ))s"
}

core_build() {
  cd "$WT"
  GOOS=windows GOARCH=amd64 DEST="$CORE_DEST" ./script/build_go.sh
}

gui_configure() {
  local launcher=()
  [[ -z "${CROWN_NO_SCCACHE:-}" ]] && launcher=(-DCMAKE_C_COMPILER_LAUNCHER=sccache -DCMAKE_CXX_COMPILER_LAUNCHER=sccache)
  # CC=clang is set in this user's environment: without explicit cl, CMake builds with clang-cl's GNU driver and fails.
  cmake -S "$WT" -B "$WT/build" -GNinja -DCMAKE_BUILD_TYPE="$BUILD_TYPE" \
    -DCMAKE_C_COMPILER=cl -DCMAKE_CXX_COMPILER=cl "${launcher[@]}"
}

gui_build() {
  crown_msvc_env
  unset CC CXX
  mkdir -p "$WT/build"
  # CI downloads the rule-set list next to the build; the sources #include <srslist.h>.
  if [[ ! -s "$WT/build/srslist.h" ]]; then
    curl -fLso "$WT/build/srslist.h" "https://raw.githubusercontent.com/throneproj/routeprofiles/rule-set/srslist.h"
  fi
  if [[ -n "${CROWN_DASHBOARD:-}" && ! -f "$WT/res/dashboard/index.html" ]]; then
    local tmp; tmp=$(mktemp -d)
    git clone -q --depth 1 -b gh-pages https://github.com/SagerNet/sing-box-dashboard.git "$tmp/d"
    rm -rf "$tmp/d/.git" && cp -R "$tmp/d/." "$WT/res/dashboard/" && rm -rf "$tmp"
  fi
  # Configure once; CMake re-runs itself from ninja when CMakeLists change. res/dashboard is globbed at configure.
  if [[ ! -f "$WT/build/build.ninja" ]] || ! grep -qi '^CMAKE_CXX_COMPILER:[A-Z]*=.*/cl\.exe$' "$WT/build/CMakeCache.txt"; then
    rm -rf "$WT/build/CMakeCache.txt" "$WT/build/CMakeFiles"
    gui_configure
  fi
  cmake --build "$WT/build" --parallel "$JOBS"
}

app_exe() { if [[ -f "$1/Crown.exe" ]]; then echo Crown.exe; else echo Throne.exe; fi; }

deploy() {
  [[ -f "$WT/build/$(app_exe "$WT/build")" ]] || die "no $WT/build/Crown.exe (or Throne.exe), run the gui step first"
  [[ -f "$CORE_DEST/ThroneCore.exe" ]] || die "no $CORE_DEST/ThroneCore.exe, run the core step first"
  # deploy_windows.sh takes the exe from $GITHUB_WORKSPACE/build and the core from download-artifact/artifacts.tgz,
  # unpacked into the current directory; run it from $OUT so nothing lands in the source tree.
  mkdir -p "$OUT/download-artifact"
  tar -C "$OUT/core" -czf "$OUT/download-artifact/artifacts.tgz" ./deployment
  cd "$OUT"
  GITHUB_WORKSPACE="$WT" DEST="$DEPLOY_DEST" bash "$WT/script/deploy_windows.sh"
  ls -la "$DEPLOY_DEST"
}

run_app() {
  local exe; exe=$(app_exe "$DEPLOY_DEST")
  [[ -f "$DEPLOY_DEST/$exe" ]] || die "no $DEPLOY_DEST/Crown.exe (or Throne.exe), run the deploy step first"
  # Throne keeps its config next to the exe (config/), so each worktree's deployment has its own profile.
  powershell.exe -NoProfile -Command "(Start-Process -FilePath '$(cygpath -w "$DEPLOY_DEST/$exe")' -WorkingDirectory '$(cygpath -w "$DEPLOY_DEST")' -PassThru).Id"
}

for step in "${STEPS[@]}"; do
  case "$step" in
    core)   timed core core_build ;;
    gui)    timed gui gui_build ;;
    deploy) timed deploy deploy ;;
    all)    timed core core_build; timed gui gui_build; timed deploy deploy ;;
    run)    run_app ;;
    clean)  rm -rf "$WT/build" "$OUT"; echo "removed $WT/build and $OUT" ;;
    *)      die "unknown step: $step" ;;
  esac
done
