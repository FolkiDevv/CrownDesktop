#!/bin/bash
set -e

rm -rf $DEST
mkdir -p $DEST

#### copy golang => .app ####
source "$(dirname "$0")/extract_core_artifact.sh"

mv deployment/$DEST_SUFFIX/* $GITHUB_WORKSPACE/build/Crown.app/Contents/MacOS

# Before macdeployqt: it strips the executable, and dsymutil needs the map of the object files the linker left there.
# Outside the bundle: pack_release.sh leaves it out of the zip, which must not break the seal.
dsymutil "$GITHUB_WORKSPACE/build/Crown.app/Contents/MacOS/Crown" -o "$DEST/Crown.dSYM"

#### deploy qt & Dylib runtime => .app ####
pushd $GITHUB_WORKSPACE/build
macdeployqt Crown.app -verbose=3
popd

APP=$GITHUB_WORKSPACE/build/Crown.app

# Resources, not MacOS: codesign expects only code in MacOS and seals Resources as data.
bash "$(dirname "$0")/fetch_rulesets.sh" "$APP/Contents/Resources/rule-sets" "$GITHUB_WORKSPACE/build/srslist.h"

# The Qt frameworks are universal; keep only the architecture this build targets.
find "$APP/Contents/Frameworks" "$APP/Contents/PlugIns" -type f | while read -r f; do
    [ "$(lipo -archs "$f" 2>/dev/null | wc -w)" -gt 1 ] || continue
    lipo "$f" -thin "$ARCH" -output "$f.thin"
    mv "$f.thin" "$f"
done

strip -S "$APP/Contents/MacOS/Crown"

# Last: rewriting any binary after this invalidates its signature.
codesign --force --deep --sign - "$APP"

mv "$APP" $DEST
