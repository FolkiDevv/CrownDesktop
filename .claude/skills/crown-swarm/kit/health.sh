#!/bin/bash
# usage: health.sh <run-dir>
# One screen for the coordinator at every wake: silent issues, locks, builds, host load. Lines that need an action
# start with "!!".
set -uo pipefail
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"
RUN=${1:?run-dir}
STALL=${STALL_MIN:-40}
echo "now $(date +%H:%M)"

echo "-- issues (last file written in the run folder)"
for d in "$RUN"/issues/*/; do
  [ -d "$d" ] || continue
  f=$(find "$d" -type f -printf '%T@ %P\n' 2>/dev/null | sort -n | tail -1 | cut -d' ' -f2-)
  [ -n "$f" ] || { echo "   $(basename "$d"): nothing written yet"; continue; }
  a=$(age_min "$d$f"); m="  "; [ "$a" -ge "$STALL" ] && m="!!"
  echo "$m $(basename "$d"): $a min ago  $f"
done

echo "-- locks"
for l in "$CROWN_TESTVM_STATE"/lock*; do
  [ -d "$l" ] || continue
  a=$(age_min "$l"); m="  "; [ "$a" -ge 30 ] && m="!!"
  echo "$m VM $(basename "$l"): $a min  $(cat "$l/owner" 2>/dev/null)"
done
[ -f "$CROWN_TESTVM_STATE/READY" ] || echo "!! no $CROWN_TESTVM_STATE/READY: test VMs are not ready"
if [ -d "$CROWN_UI_LOCK" ]; then
  a=$(age_min "$CROWN_UI_LOCK"); m="  "; [ "$a" -ge 15 ] && m="!!"
  echo "$m host ui-lock: $a min  $(cat "$CROWN_UI_LOCK/owner" 2>/dev/null)"
fi

echo "-- processes"
procs=$(tasklist //FO CSV //NH 2>/dev/null | tr -d '\r')
for p in cl.exe ninja.exe go.exe Crown.exe ThroneCore.exe vmwp.exe; do
  n=$(grep -ci "^\"$p\"" <<< "$procs"); [ "$n" -gt 0 ] && echo "   $p x$n"
done
grep -qiE '^"(Throne|Crown|ThroneCore)\.exe"' <<< "$procs" && echo "   the owner's VPN (an installed Crown or Throne) may be among these: stop only the PIDs you started, never by name"

echo "-- host"
ram=$(powershell.exe -NoProfile -Command "[math]::Round((Get-CimInstance Win32_OperatingSystem).FreePhysicalMemory/1MB,1)" 2>/dev/null | tr -d '\r')
m="  "; [ "${ram%%[.,]*}" -lt 4 ] 2>/dev/null && m="!!"
echo "$m free RAM: ${ram:-?} GB (under 4: stop a VM with vm-reset -Stop before starting anything)"
for p in "$CROWN_BUILD_ROOT" "$CROWN_SWARM_HOME"; do
  g=$(df -BG --output=avail "$p" 2>/dev/null | tail -1 | tr -dc 0-9); m="  "; [ "${g:-99}" -lt 15 ] && m="!!"
  echo "$m free disk at $(winpath "$p"): ${g:-?} GB (under 15: remove build trees of merged branches)"
done
[ -d "$CROWN_BUILD_ROOT" ] && echo "   build trees: $(ls "$CROWN_BUILD_ROOT" | wc -l) in $(winpath "$CROWN_BUILD_ROOT"), $(du -sh "$CROWN_BUILD_ROOT" 2>/dev/null | cut -f1)"
