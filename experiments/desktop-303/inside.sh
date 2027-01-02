#!/bin/bash
set -euo pipefail
umask 022
trap 'printf "stage failed line=%s\n" "$LINENO" >&2' ERR
test "$(readlink /proc/self/ns/net)" != "$3"
test "$(readlink /proc/self/ns/mnt)" != "$4"
test "$(readlink /proc/self/ns/pid)" != "$6"
test "$$" = 1
test "$(id -u)" = 0
test "$1" -gt 0
test "$2" -gt 0
test "$(cat /proc/sys/net/ipv4/ip_forward)" = 0
test "$(cat /proc/sys/net/ipv6/conf/all/forwarding)" = 0
echo 'isolated network and mount namespaces, forwarding off'
python3 -I -B setup.py lo "$3" "$4"
test -c /dev/net/tun || { echo 'missing /dev/net/tun'; exit 1; }
mount -t tmpfs -o size=384m,nodev,mode=755 tmpfs /run
root=/run/root
mkdir -p "$root"/{proc,sys,dev/net,usr,etc,run/lab,tmp}
chmod 1777 "$root/tmp"
mount -t sysfs -o ro,nosuid,nodev,noexec sysfs "$root/sys"
mount -t proc -o ro,nosuid,nodev,noexec proc "$root/proc"
mount --bind /usr "$root/usr"
mount -o remount,bind,ro,nosuid,nodev "$root/usr"
for sub in bin sbin lib lib64; do ln -s usr/"$sub" "$root/$sub"; done
for dev in null urandom random zero net/tun; do
  touch "$root/dev/$dev"
  mount --bind "/dev/$dev" "$root/dev/$dev"
done
touch "$root/etc/resolv.conf"
printf '127.0.0.1 localhost\n::1 localhost\n' > "$root/etc/hosts"
install -m 755 Crown ThroneCore "$root/run/lab/"
install -m 644 config.json lab.py observer.py setup.py SHA256SUMS "$root/run/lab/"
install -m 700 -d -o "$1" -g "$2" "$root/run/lab/state"
install -m 600 -o "$1" -g "$2" config.json "$root/run/lab/state/config.json"
cd "$root/run/lab"
sha256sum --ignore-missing -c SHA256SUMS
sha256sum ThroneCore Crown config.json
python3 -I -B setup.py grant "$3" "$4"
trap 'python3 -I -B setup.py remove "$3" "$4"' EXIT
python3 -IBu observer.py "$1" "$2" "$5" "$3" "$4"
