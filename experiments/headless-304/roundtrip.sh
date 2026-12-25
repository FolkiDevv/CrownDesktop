#!/usr/bin/env bash
# Only in a fresh Linux test VM. Run from the directory with the extracted releases.
set -euo pipefail
umask 077
export LC_ALL=C.UTF-8

crown=$PWD/crown/Crown/Crown
throne=$PWD/throne/Throne/Throne
client=$PWD/thronectl-v0.4.0-linux-amd64/thronectl
work=$(mktemp -d "$PWD/trial.XXXXXXXX")
echo "Private test files: $work"
[[ $EUID -ne 0 ]]
"$crown" --headless --version
"$throne" --headless --version
"$client" version

python3 "$(dirname "$0")/probe.py" &
probe=$!
cleanup() {
    if [[ -n ${pid:-} ]]; then kill "$pid" 2>/dev/null || true; fi
    kill "$probe" 2>/dev/null || true
}
trap cleanup EXIT

ctl() {
    "$client" --addr "$addr" --key-file "$data/config/api.key" "$@"
}

wait_for_health() {
    for _ in {1..100}; do
        kill -0 "$pid"
        if "$app" --health --data-dir "$data" >/dev/null 2>&1; then break; fi
        sleep .1
    done
    "$app" --health --data-dir "$data"
}

start() {
    app=$1 data=$work/$2 addr=127.0.0.1:$3
    local options=(--data-dir "$data" --api-listen "$addr" --no-resume)
    echo "Starting $2"
    "$app" --check "${options[@]}" >"$data.check" 2>&1
    grep -E '^\[WARN\]|^result:' "$data.check"
    "$app" --headless "${options[@]}" >"$data.log" 2>&1 &
    pid=$!
    wait_for_health
    [[ $(stat -c %a "$data/config/api.key") == 600 ]]
    "$app" --print-connection --data-dir "$data" | grep -Fx "export THRONE_ADDR=$addr"
    ctl status
}

exercise() {
    local port=$1 id=$2 rc=0
    ctl routes
    ctl profiles
    ctl --json profiles | python3 -c '
import json, sys
ids = [p["id"] for p in json.load(sys.stdin)["profiles"] if p["name"] == "lab-304"]
sys.exit(ids != [int(sys.argv[1])])
' "$id"
    ctl proxy on >"$data.proxy" 2>&1 || rc=$?
    [[ $rc == 1 ]]
    grep -F system_proxy_unsupported "$data.proxy"
    ctl connect "$id"
    kill -0 "$probe"
    local reply
    reply=$(curl -fsS --noproxy '' --proxy "http://127.0.0.1:$port" --max-time 6 http://192.0.2.1:18080/probe)
    [[ $reply == crown-304 ]]
    echo "Profile $id, proxy $port, reply $reply"
    ctl disconnect
    ctl shutdown --yes
    wait "$pid"
    pid=
    rc=0
    "$app" --health --data-dir "$data" >/dev/null 2>&1 || rc=$?
    [[ $rc == 2 ]]
    echo "Stopped, health exit $rc"
}

printf '%s\n' 'http://127.0.0.1:19081#lab-304' >"$work/profile.txt"
start "$crown" original 19095
ctl settings set inbound_port=19080 dns_in_port=19533
ctl import - <"$work/profile.txt"
exercise 19080 1
cp -a "$work/original" "$work/snapshot"

start "$throne" separate 19096
[[ -s $data/config/throne.db && -s $work/original/config/crown.db ]]
if cmp -s "$work/original/config/api.key" "$data/config/api.key"; then exit 1; fi
ctl settings set inbound_port=19090 dns_in_port=19534
# Reserve the old ID. Selecting profile 1 without looking it up would be wrong.
printf '%s\n' 'http://127.0.0.1:19082#other' | ctl import -
ctl import - <"$work/profile.txt"
exercise 19090 2

# A connection hint alone is not proof of a running API. Check both false positives.
"$app" --print-connection --data-dir "$data" 2>"$data.fallback" | grep -Fx 'export THRONE_ADDR=127.0.0.1:9095'
"$app" --headless --data-dir "$data" --no-resume --api-listen off >"$data.off" 2>&1 &
pid=$!
wait_for_health | grep -F '"api":"off"'
rc=0
"$app" --print-connection --data-dir "$data" >"$data.disabled" 2>&1 || rc=$?
[[ $rc == 2 ]]
echo "API off, print-connection exit $rc"
kill -TERM "$pid"
wait "$pid"
pid=

diff -qr "$work/original" "$work/snapshot"
cp -a "$work/snapshot" "$work/restored"
start "$crown" restored 19095
exercise 19080 1
diff -qr "$work/original" "$work/snapshot"
echo 'PASS Crown -> Throne -> restored Crown'
