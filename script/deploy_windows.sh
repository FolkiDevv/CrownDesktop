#!/bin/bash
set -e

rm -rf $DEST
mkdir -p $DEST

#### copy exe ####
cp $GITHUB_WORKSPACE/build/Crown.exe $DEST
cp $GITHUB_WORKSPACE/build/Crown.pdb $DEST || true

source "$(dirname "$0")/extract_core_artifact.sh"
