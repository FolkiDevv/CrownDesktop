#!/usr/bin/env bash
# Build the isolated Linux test pair only. Nothing here runs the binaries.
set -euo pipefail
umask 077
if [[ $# != 1 || "$1" != /* || -e "$1" || -L "$1" ]]; then
    echo "Expected a new absolute output directory" >&2
    exit 2
fi
out="$1"
cd "$(dirname "$0")/../../../.."
test -f go.work
test -f ../experiments/qt-296/schema.sql
mkdir "$out"
export GOENV=off GOWORK="$PWD/go.work" GOTOOLCHAIN=local GOTELEMETRY=off
export GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOPROXY=off GOSUMDB=off GOVCS='*:off'
unset GOFLAGS
fixture=./crown/desktop/testdata/telemetry-peer
flags=(-trimpath -mod=readonly -buildvcs=false)
go vet -mod=readonly -tags=crown_peer_vm ./crown/desktop "$fixture"
go build "${flags[@]}" -ldflags '-s -w' -o "$out/ThroneCore" "$fixture"
pin=$(sha256sum < "$out/ThroneCore" | cut -d' ' -f1)
[[ "$pin" =~ ^[0-9a-f]{64}$ ]]
domain=b486017f13a0a70694a888d203f232732a53283c8fa10418dd085b626eb5c69c
go test -c "${flags[@]}" -tags=crown_peer_vm \
    -ldflags "-s -w -X ThroneCore/crown/desktop.isolatedPeerDigest=$pin -X ThroneCore/crown/telemetry.buildURL=https://127.0.0.1:4141 -X ThroneCore/crown/telemetry.buildDomains=$domain" \
    -o "$out/linked-guest" ./crown/desktop
schema=experiments/qt-296/schema.sql
mkdir -p "$out/experiments/qt-296"
cp "../$schema" "$out/$schema"
cp "$fixture/guest.py" "$out/guest.py"
cd "$out"
sha256sum "$schema" guest.py linked-guest ThroneCore > SHA256SUMS
sha256sum --check SHA256SUMS
