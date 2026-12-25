#!/usr/bin/env bash
# Run only in a clean farm VM, from the isolated directory containing Crown,
# ThroneCore and client.rs. No installed copy or user profile is needed.
set -euo pipefail
export PATH="$HOME/.cargo/bin:$PATH"
uname -sm
id -u
rustc -V
rustc --edition 2021 --test client.rs -o client-test
./client-test
rustc --edition 2021 -O client.rs -o CrownUI
chmod +x Crown ThroneCore
parent=
cleanup() {
  if [ -n "$parent" ]; then kill "$parent" 2>/dev/null || true; fi
  if [ -f owner.log ]; then cat owner.log; fi
}
trap cleanup EXIT
wait_log() {
  for ((i=0;i<150;i++)); do
    if [ "$(grep -c "$1" owner.log)" -ge "${2:-1}" ]; then return; fi
    sleep .1
  done
  echo "timeout waiting for $1"
  return 1
}
gone() {
  for ((i=0;i<120;i++)); do
    if ! kill -0 "$1" 2>/dev/null; then return; fi
    if ps -o stat= -p "$1" | grep -q Z; then return; fi
    sleep .1
  done
  echo "process still alive: $1"
  return 1
}
child_pid() {
  sed -n "s/.*$1 pid=\\([0-9]*\\).*/\\1/p" owner.log | tail -1
}

./Crown -once
echo "PASS stock core, snapshot, duplicate, normal exit"
./Crown -tray 2>owner.log &
parent=$!
wait_log 'ui ready'
wait_log 'core_ready=true visible=false links=0'
core=$(child_pid 'core verified')
ui=$(child_pid 'ui started')
./Crown 'crown://test/fixture'
wait_log 'core_ready=true visible=true links=1'
! grep -q 'fixture' owner.log || exit 1
kill -9 "$ui"
wait_log 'attempt=2'
wait_log 'ui ready' 2
wait_log 'view revision=2 core_ready=true visible=true links=1'
kill -0 "$core"
kill -9 "$(child_pid 'ui started')"
wait_log 'ui ready' 3
kill -9 "$(child_pid 'ui started')"
wait_log 'ui lost' 3
./Crown -tray
test "$(grep -c 'ui started' owner.log)" = 3
./Crown
wait_log 'ui ready' 4
wait_log 'view revision=3 core_ready=true visible=true links=1'
kill -0 "$core"
echo "PASS explicit reactivation after automatic restart limit"
kill -9 "$core"
wait_log 'core_ready=false visible=true links=1'
./Crown -quit
wait "$parent"
parent=
gone "$(child_pid 'ui started')"
cat owner.log
echo "PASS tray, activation, UI restart, same core, core failure, shutdown"
./Crown 2>owner.log &
parent=$!
wait_log 'ui ready'
core=$(child_pid 'core verified')
ui=$(child_pid 'ui started')
kill -9 "$parent"
wait "$parent" 2>/dev/null || true
parent=
gone "$ui"
gone "$core"
wait_log 'ui closed core_ready=false'
cat owner.log
./Crown -once
echo "PASS parent failure, both children stopped, stale lock recovery"

for mode in version partial stall; do
  if ./Crown -once -probe="$mode" 2>owner.log; then exit 1; fi
  grep -q 'ui unavailable' owner.log
  test "$(grep -c 'ui started' owner.log)" = 3
  if [ "$mode" = version ]; then grep -q 'version rejected' owner.log; fi
  gone "$(child_pid 'ui started')"
  gone "$(child_pid 'core verified')"
  echo "PASS $mode, at most three launches"
done
