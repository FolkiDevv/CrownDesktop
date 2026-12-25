#!/usr/bin/env bash
# Run in a disposable macOS source directory after the release benchmark.
set -eu
[ "$(uname)" = Darwin ] && [ "$(id -un)" = farm ] && [ "$1" = --farm ] || exit 2
export PATH="$HOME/.cargo/bin:$PATH"
source_dir="$PWD"
mkdir menu
cp -R Cargo.toml Cargo.lock model reopen iced slint gpui tray menu/
cd menu
clang -fobjc-arc -Wall -c "$source_dir/mac-menu.m" -o probe.o
for name in slint iced gpui; do
    printf 'fn main() { println!("cargo:rustc-link-arg=%s/probe.o"); }\n' "$PWD" > "$name/build.rs"
done
CARGO_TARGET_DIR="$source_dir/target" cargo +1.101.0 build --release --workspace --locked -j 3
for name in slint iced gpui; do
    bundle="$PWD/Test-$name.app"
    mkdir -p "$bundle/Contents/MacOS"
    cp "$source_dir/target/release/crown-$name" "$bundle/Contents/MacOS/"
    cat > "$bundle/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>crown-$name</string>
<key>CFBundleIdentifier</key><string>test.crown.ui298.$name</string>
<key>CFBundleName</key><string>Test-$name</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
</dict></plist>
PLIST
    codesign -s - --force "$bundle"
    codesign --verify "$bundle"
    open -n --stderr "$PWD/$name.err" --env CROWN_LAB_APPKIT=1 \
        --env "CROWN_LAB_LOG=$PWD/$name.log" --env "CROWN_LAB_SCRIPT=4000:hide,10000:quit" \
        "$bundle" --args --en --tray
    sleep 2
    open "$bundle"
    sleep 10
    grep '^probe' "$name.err" || true
    cat "$name.log"
    grep -q "^probe tray main=1 policy=0 windows=0 icons=1" "$name.err"
    grep -q "^probe hidden main=1 policy=0 windows=0 icons=1" "$name.err"
    grep -q "^probe menu 3 main=1" "$name.err"
    grep -q "^probe reopen main=1 policy=0 windows=1 icons=1" "$name.err"
    grep -q "^probe restored main=1 policy=0 windows=1 icons=1" "$name.err"
    grep -q "^probe menu 2 main=1 server=Next · Helsinki .*mode=Mode · Smart" "$name.err"
    grep -q "Mode Home Off hidden=true server=1 mode=1" "$name.log"
    pid=$(head -1 "$name.log" | cut -d" " -f1)
    if kill -0 "$pid" 2>/dev/null; then echo "Quit failed for $name"; exit 1; fi
    echo "PASS $name"
done
