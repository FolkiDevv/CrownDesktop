#!/usr/bin/env bash
# Crown: sends the symbol indexes of a published release (script/make_symbols.sh) to the telemetry backend: PUT
# /v1/upload/desktop-symbols/{build_id} of its contract (1.5.0), as buildScript/telemetry_upload.sh in FolkiDevv/Crown.
#
#   upload_symbols.sh <dir of <build-id>.gz> <version>     1.0.0-pre.8 or 1.0.0
#   environment   CROWN_TELEMETRY_URL (https://host[:port]) and TELEMETRY_UPLOAD_TOKEN
#
# Every index goes with every release, the backend answers 200 for a binary it has (a core that did not change) and adds
# the release to it. Every problem is an ::error:: and a line of the job summary, the rest still uploads, and the exit
# code is then 1: the release is already out, and "Re-run failed jobs" repeats the upload alone. It never prints the
# backend's address or the token: curl runs silent, the token goes in a header file.
set -uo pipefail

DIR=${1:-}
VERSION=${2:-}
BASE=${CROWN_TELEMETRY_URL:-}
BASE=${BASE%/}
TOKEN=${TELEMETRY_UPLOAD_TOKEN:-}

FAILED=0
fail() {
    FAILED=1
    echo "::error::Crash symbols: $*"
    [ -z "${GITHUB_STEP_SUMMARY:-}" ] || echo "- Crash symbols: $*" >> "$GITHUB_STEP_SUMMARY"
}
stop() {
    fail "$*, nothing uploaded"
    exit 1
}

# telemetry.VersionCode (core/crown/telemetry/event.go).
[[ "$VERSION" =~ ^([0-9]{1,2})\.([0-9]{1,2})\.([0-9]{1,2})(-pre\.([0-9]{1,3}))?$ ]] ||
    stop "unexpected version '$VERSION'"
VC=$((((10#${BASH_REMATCH[1]} * 100 + 10#${BASH_REMATCH[2]}) * 100 + 10#${BASH_REMATCH[3]}) * 1000 + 10#${BASH_REMATCH[5]:-999}))

[ -n "$BASE" ] || stop "no CROWN_TELEMETRY_URL in the release environment"
[[ "$BASE" == https://* ]] || stop "CROWN_TELEMETRY_URL is not https://"
[ -n "$TOKEN" ] || stop "no TELEMETRY_UPLOAD_TOKEN in the telemetry environment (docs/agents/release.md)"
[[ ! "$TOKEN" =~ [[:space:][:cntrl:]] ]] || stop "TELEMETRY_UPLOAD_TOKEN contains whitespace"
shopt -s nullglob
indexes=("$DIR"/*.gz)
[ ${#indexes[@]} -gt 0 ] || stop "no symbol indexes in '$DIR'"

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
(umask 077 && printf 'Authorization: Bearer %s\n' "$TOKEN" > "$work/auth")

for index in "${indexes[@]}"; do
    id=$(basename "$index" .gz)
    if ! [[ "$id" =~ ^[0-9a-f]{32,64}$ ]]; then
        fail "unexpected file $(basename "$index")"
        continue
    fi
    # "crownsym 1 build-id=<id> os=windows arch=amd64 module=Crown.exe"
    what=$(gzip -dc "$index" 2> /dev/null | head -n 1 | sed -n 's/^crownsym 1 build-id=[0-9a-f]* \([a-zA-Z0-9=._ -]*\)$/\1/p')
    : > "$work/body"
    # -q first: a ~/.curlrc cannot change where the token goes. A retry waits as long as Retry-After says.
    code=$(curl -q -s -o "$work/body" -w '%{http_code}' -X PUT -H "@$work/auth" -H 'Content-Type: text/plain' \
        -H 'Content-Encoding: gzip' -H "Crown-Version-Code: $VC" --data-binary "@$index" --proto =https \
        --connect-timeout 20 --max-time 120 --retry 4 --retry-max-time 300 \
        "$BASE/v1/upload/desktop-symbols/$id" 2> /dev/null) || true
    case "$code" in
    201) echo "$what ($id): stored" ;;
    200) echo "$what ($id): already stored, version $VC added" ;;
    *)
        [[ "$code" =~ ^[1-5][0-9][0-9]$ ]] || code="nothing"
        error=$(sed -n 's/^{"error": *"\([a-z_]\{1,40\}\)".*/ (\1)/p' "$work/body" | head -n 1)
        fail "$what ($id): the backend answered $code$error"
        ;;
    esac
done
exit "$FAILED"
