#!/bin/bash
# Crown: builds the stand coordinator, or the private preview with CROWN_SIMPLE_LIBRARY=1. Pure Go
# (CGO_ENABLED=0), so one machine builds it for every target; CI builds all three on Linux.
#
#   script/simple/build_coordinator.sh <target> <file>   from the repository root, Go and protoc on PATH
#
# Before it builds, it does what script/build_go.sh does first: sing-box with core-patches/ (core/go.work) and the
# gRPC code of core/gen. Both are idempotent. The telemetry build values are never read: the coordinator has none.
set -euo pipefail

USAGE="usage: build_coordinator.sh <target> <file>"
TARGET="${1:?$USAGE}"
OUTPUT="${2:?$USAGE}"
# shellcheck source=script/simple/lib.sh
. "$(dirname "$0")/lib.sh"
simple_target "$TARGET"

case "${CROWN_SIMPLE_LIBRARY:-0}" in
    0) owner=crown-simple ;;
    1) owner=crown-library ;;
    *) simple_fail "CROWN_SIMPLE_LIBRARY must be 0 or 1" ;;
esac
[ -f "core/cmd/$owner/main.go" ] || simple_fail "run from the repository root"
mkdir -p "$(dirname "$OUTPUT")"
OUTPUT="$(cd "$(dirname "$OUTPUT")" && pwd)/$(basename "$OUTPUT")"

bash core-patches/apply.sh
(cd core/gen && protoc -I . --go_out=. --go-grpc_out=. libcore.proto)

cd core
env -u CROWN_TELEMETRY_URL -u CROWN_TELEMETRY_DOMAINS -u CROWN_TELEMETRY_KEYS \
    GOOS="$GOOS" GOARCH="$GOARCH" CGO_ENABLED=0 \
    go build -trimpath -ldflags "-s -w" -o "$OUTPUT" "./cmd/$owner"
echo "Coordinator $owner $TARGET: $OUTPUT"
