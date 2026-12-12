#!/bin/bash
set -e

rm -rf $DEST
mkdir -p $DEST

#### copy binary ####
cp $GITHUB_WORKSPACE/build/Crown $DEST

#### copy Crown.png ####
cp $GITHUB_WORKSPACE/res/crown/Crown.png $DEST

#### copy Core ####
source "$(dirname "$0")/extract_core_artifact.sh"
cp deployment/${DEST_SUFFIX%-system-qt}/ThroneCore $DEST
rm -rf deployment/${DEST_SUFFIX%-system-qt}

# handle debug info
objcopy --only-keep-debug $DEST/Crown $DEST/Crown.debug
strip --strip-debug --strip-unneeded $DEST/Crown
objcopy --add-gnu-debuglink=$DEST/Crown.debug $DEST/Crown
