#!/bin/bash
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C
ulimit -c 0
test "$(id -un)" = farm
test "$(id -u)" -ne 0
test "$(uname -m)" = x86_64
[[ "$(cut -c67- SHA256SUMS)" == $'inside.sh\nlab.py\nlaunch.sh\nobserver.py\nsetup.py\nCrown\nThroneCore\nconfig.json' ]]
sha256sum -c SHA256SUMS
for tool in sudo unshare mount python3 chroot setpriv ip nft; do command -v "$tool"; done
state() {
    ip -o link show && ip -o addr show &&
    ip -4 route show table all && ip -6 route show table all &&
    ip -4 rule show && ip -6 rule show && cat /etc/resolv.conf
}
base=$(state)
for stage in A B C F; do
    echo "$stage private namespace start $(date -u +%FT%T.%NZ)"
    rc=0
    sudo -n env -i PATH="$PATH" LC_ALL=C timeout -k 3s 135s unshare --net --mount --pid --fork --mount-proc --kill-child --propagation private /bin/bash ./inside.sh "$(id -u)" "$(id -g)" "$(readlink /proc/self/ns/net)" "$(readlink /proc/self/ns/mnt)" "$stage" "$(readlink /proc/self/ns/pid)" </dev/null || rc=$?
    echo "$stage private namespaces closed rc=$rc $(date -u +%FT%T.%NZ)"
    after=$(state)
    [[ "$after" == "$base" ]] || { echo "FAIL outer guest state"; exit 91; }
    echo "$stage guest network unchanged"
    if (( rc )); then exit "$rc"; fi
done
