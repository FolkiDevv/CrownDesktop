#!/bin/bash
# Crown: builds the Go coordinator of the simple test build (core/cmd/crown-simple) as one file. Pure Go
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

[ -f core/cmd/crown-simple/main.go ] || simple_fail "run from the repository root"
mkdir -p "$(dirname "$OUTPUT")"
OUTPUT="$(cd "$(dirname "$OUTPUT")" && pwd)/$(basename "$OUTPUT")"

bash core-patches/apply.sh
(cd core/gen && protoc -I . --go_out=. --go-grpc_out=. libcore.proto)

cd core
env -u CROWN_TELEMETRY_URL -u CROWN_TELEMETRY_DOMAINS -u CROWN_TELEMETRY_KEYS \
    GOOS="$GOOS" GOARCH="$GOARCH" CGO_ENABLED=0 \
    go build -trimpath -ldflags "-s -w" -o "$OUTPUT" ./cmd/crown-simple
echo "Coordinator $TARGET: $OUTPUT"
