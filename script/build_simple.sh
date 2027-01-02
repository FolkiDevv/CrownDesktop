#!/bin/bash
# Crown: builds the simple test build (FolkiDevv/CrownDesktop#300, #309) for this machine's platform into a folder
# of its own: the Go coordinator Crown (core/cmd/crown-library), the Rust and Slint window CrownUI (desktop/ui) and
# the production core ThroneCore (script/build_go.sh with core-patches/). Never published: the zip's name is not a
# release asset's (docs/agents/release.md), no channel or version file points at it, and the core carries no
# telemetry build values. Qt's build, its workflows and its release stay as they are.
#
#   script/build_simple.sh <out> [target]    from the repository root; target: the host's by default
#
# <out> must be a new or empty folder, or one this script made (it holds .crown-simple-out): only such a folder is
# emptied. Results:
#   <out>/stage/Crown/ or <out>/stage/Crown.app      what the archive holds, checked by script/simple/validate.sh
#   <out>/Crown-simple-test-<target>.zip              Linux and macOS, with zip (Linux) or ditto (macOS)
#   <out>/SHA256SUMS                                  of the zip and the executables
#
# Prebuilt parts, for CI and repeated local builds:
#   CROWN_SIMPLE_CORE=<folder>          ThroneCore and its libcronet from a script/build_go.sh run for this target
#   CROWN_SIMPLE_COORDINATOR=<file>     Crown from script/simple/build_coordinator.sh for this target
#   CROWN_SIMPLE_LIBRARY=0              build the older stand coordinator instead of the full private preview
# Without them the core is built here with script/build_go.sh (its toolchain: Go, protoc, on Linux the Chromium
# toolchain of crown-build.yml) and the coordinator with build_coordinator.sh. CrownUI is always built here, with the
# Rust of desktop/ui/rust-toolchain.toml, from desktop/ui: its .cargo/config.toml links the Windows CRT statically.
# CARGO_TARGET_DIR is honoured.
set -euo pipefail

USAGE="usage: build_simple.sh <out> [target]"
OUT="${1:?$USAGE}"
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=script/simple/lib.sh
. "$HERE/simple/lib.sh"
TARGET="${2:-$(simple_host_target)}"
simple_target "$TARGET"
[ "$TARGET" = "$(simple_host_target)" ] || simple_fail "CrownUI builds natively only: $TARGET on $(simple_host_target)"

REPO="$(cd "$HERE/.." && pwd)"
[ "$(pwd)" = "$REPO" ] || simple_fail "run from the repository root, $REPO"

OUT="$(simple_claim_out "$OUT" "$REPO")"

# Nothing of the telemetry build values reaches any step.
unset CROWN_TELEMETRY_URL CROWN_TELEMETRY_DOMAINS CROWN_TELEMETRY_KEYS

#### ThroneCore ####
if [ -n "${CROWN_SIMPLE_CORE:-}" ]; then
    CORE="$(cd "$CROWN_SIMPLE_CORE" && pwd)"
else
    CORE="$OUT/core"
    # build_go.sh empties DEST first: DEST is inside <out>.
    DEST="$CORE" GOOS="$GOOS" GOARCH="$GOARCH" bash script/build_go.sh
fi
[ -f "$CORE/ThroneCore$EXE" ] || simple_fail "no ThroneCore$EXE in $CORE"

#### Crown, the Go coordinator ####
if [ -n "${CROWN_SIMPLE_COORDINATOR:-}" ]; then
    COORDINATOR="$CROWN_SIMPLE_COORDINATOR"
else
    COORDINATOR="$OUT/coordinator/Crown$EXE"
    CROWN_SIMPLE_LIBRARY="${CROWN_SIMPLE_LIBRARY:-1}" bash "$HERE/simple/build_coordinator.sh" "$TARGET" "$COORDINATOR"
fi
[ -s "$COORDINATOR" ] || simple_fail "no coordinator at $COORDINATOR"

#### CrownUI ####
rust="$(cd desktop/ui && rustc --version)"
want_rust="rustc $(tr -d '\r' < desktop/ui/rust-toolchain.toml | sed -n 's/^channel = "\(.*\)"$/\1/p')"
case "$rust" in
    "$want_rust "*) ;;
    *) simple_fail "desktop/ui wants $want_rust, rustup gives $rust" ;;
esac
TARGET_DIR="${CARGO_TARGET_DIR:-$REPO/desktop/ui/target}"
(
    cd desktop/ui
    # The same floor as the Qt app on macOS (script/build_go.sh).
    [ "$GOOS" != darwin ] || export MACOSX_DEPLOYMENT_TARGET=14.4
    cargo build --release --locked
)
UI="$TARGET_DIR/release/CrownUI$EXE"
[ -s "$UI" ] || simple_fail "cargo built no $UI"

#### Stage ####
STAGE="$OUT/stage"
mkdir -p "$STAGE/$BIN" "$STAGE/$RES/licenses"
install -m 755 "$COORDINATOR" "$STAGE/$BIN/Crown$EXE"
install -m 755 "$UI" "$STAGE/$BIN/CrownUI$EXE"
install -m 755 "$CORE/ThroneCore$EXE" "$STAGE/$BIN/ThroneCore$EXE"
for lib in "$CORE"/libcronet.*; do
    [ ! -f "$lib" ] || install -m 644 "$lib" "$STAGE/$BIN/"
done

install -m 644 LICENSE "$STAGE/$RES/LICENSE"
# The licenses of what is linked in: the Rust crates CrownUI is built from, the Go modules of both Go programs.
(cd desktop/ui && cargo tree --locked -e normal --prefix none --target "$RUST_TRIPLE" --format '{p} {l}') \
    | sed -E 's/ \((\*|proc-macro|[A-Za-z]:[^)]*|\/[^)]*)\)//g' | sort -u > "$STAGE/$RES/licenses/rust-crates.txt"
for prog in Crown ThroneCore; do
    go version -m "$STAGE/$BIN/$prog$EXE" | awk -v p="$prog" '$1 == "dep" || $1 == "=>" { print p, $2, $3 }'
done | sort -u > "$STAGE/$RES/licenses/go-modules.txt"
{
    echo "Crown simple test build: for test machines only, not a release."
    echo "target: $TARGET"
    echo "commit: $(git rev-parse HEAD 2>/dev/null || echo unknown)"
    echo "go: $(go env GOVERSION)"
    echo "rust: $rust"
} > "$STAGE/$RES/crown-simple-test.txt"

if [ "$GOOS" = darwin ]; then
    install -m 644 res/crown/Crown.icns "$STAGE/$RES/Crown.icns"
    cat > "$STAGE/Crown.app/Contents/Info.plist" << EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleExecutable</key>
	<string>Crown</string>
	<key>CFBundleIdentifier</key>
	<string>$SIMPLE_BUNDLE_ID</string>
	<key>CFBundleName</key>
	<string>Crown</string>
	<key>CFBundleDisplayName</key>
	<string>Crown (test)</string>
	<key>CFBundleIconFile</key>
	<string>Crown</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>0.0.0</string>
	<key>CFBundleVersion</key>
	<string>0</string>
	<key>LSMinimumSystemVersion</key>
	<string>14.4</string>
	<key>NSHighResolutionCapable</key>
	<true/>
</dict>
</plist>
EOF
    # Last: rewriting any binary after this breaks the seal.
    codesign --force --deep --sign - "$STAGE/Crown.app"
fi

bash "$HERE/simple/validate.sh" "$TARGET" "$STAGE"

#### Zip and sums ####
ZIP="$OUT/Crown-simple-test-$TARGET.zip"
case "$GOOS" in
    linux)
        if command -v zip > /dev/null; then (cd "$STAGE" && zip -qry -X "$ZIP" "$ROOT"); fi
        ;;
    darwin)
        # Keep the signed app alone at the archive root, without AppleDouble sidecars.
        ditto -c -k --norsrc --keepParent "$STAGE/$ROOT" "$ZIP"
        ;;
esac
if [ -f "$ZIP" ]; then
    bash "$HERE/simple/validate.sh" "$TARGET" "$ZIP"
fi
(
    cd "$OUT"
    for f in "${ZIP##*/}" "stage/$BIN/Crown$EXE" "stage/$BIN/CrownUI$EXE" "stage/$BIN/ThroneCore$EXE"; do
        [ ! -f "$f" ] || sha256sum "$f" 2> /dev/null || shasum -a 256 "$f"
    done
) > "$OUT/SHA256SUMS"
cat "$OUT/SHA256SUMS"
echo "Simple test build $TARGET: $OUT"
