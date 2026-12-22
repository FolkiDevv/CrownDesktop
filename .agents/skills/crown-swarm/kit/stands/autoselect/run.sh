#!/usr/bin/env bash
# Runs the «Авто» measurements in the test VM and brings the results back (HOST side, Git Bash).
#   kit/stands/autoselect/run.sh <s1,s2,...|all> <results folder on the host> [measure.py options]
#   e.g. run.sh s1,s6 "$CROWN_TMP/203/base" --runs 10 --label "dev 53f7b041, auto-selector"
# Before: the caller holds the VM lock (vm-lock), the whitelist stand runs (start-stand.ps1 [-Ordinary N]),
# Crown is connected through «Авто» with the stand's subscription (STANDS.md). The run goes on in the VM's user
# session, so a lost host shell does not stop it; this script polls every 30 s until it is done.
set -euo pipefail
scen=${1:?scenarios: s1..s11, comma separated, or all (all leaves out s10)}
out=${2:?results folder on the host}
shift 2
T=$(cd "$(dirname "$0")/../../testvm" && pwd)
HERE=$(cd "$(dirname "$0")" && pwd)
stamp=$(date +%Y%m%d-%H%M%S)
vmout="C:\\testvm\\measure-out\\$stamp"
# The copy back replaces the folder as a whole: each batch gets its own.
if [ -n "$(ls -A "$out" 2>/dev/null)" ]; then echo "$out is not empty: give each batch its own folder" >&2; exit 2; fi
mkdir -p "$out"

# The options go into a PowerShell command line in the VM: plain characters only.
args=""
for a in "$scen" "$@"; do
  case "$a" in *[!A-Za-z0-9\ ._,:+/=\(\)-]*) echo "unsupported characters in option: $a" >&2; exit 2;; esac
done
for a in "$@"; do args="$args \`\"$a\`\""; done

if "$T/vm-run" "if (Get-CimInstance Win32_Process -Filter \"Name='python.exe'\" | ? CommandLine -match 'measure.py') { exit 1 }"; then :; else
  echo "measure.py already runs in the VM: wait for it or stop it first" >&2; exit 2
fi

"$T/vm-copy" "$HERE" 'C:\testvm\measure'
"$T/vm-run-interactive" "New-Item -ItemType Directory -Force '$vmout' | Out-Null; Start-Process python -ArgumentList \"C:\\testvm\\measure\\measure.py $scen --out \`\"$vmout\`\"$args\" -WindowStyle Hidden -RedirectStandardOutput '$vmout\\console.log' -RedirectStandardError '$vmout\\console.err'"
echo "started: $scen, VM folder $vmout"

last=""
rc=0
while true; do
  sleep 30
  state=$("$T/vm-run" "if (Test-Path '$vmout\\done') { 'DONE' }; if (Test-Path '$vmout\\progress.log') { Get-Content '$vmout\\progress.log' -Tail 1 }; if (-not (Get-CimInstance Win32_Process -Filter \"Name='python.exe'\" | ? CommandLine -match 'measure.py')) { 'NOPROC' }" 2>&1 || true)
  line=$(printf '%s\n' "$state" | grep -v '^DONE$\|^NOPROC$' | tail -1 || true)
  [ "$line" != "$last" ] && printf '%s\n' "$line" | cut -c1-300
  last=$line
  if printf '%s\n' "$state" | grep -q '^DONE$'; then break; fi
  if printf '%s\n' "$state" | grep -q '^NOPROC$'; then echo "measure.py is gone before 'done'" >&2; rc=1; break; fi
done

"$T/vm-copy" -FromGuest "$vmout" "$(cygpath -w "$out")"
[ -s "$out/console.err" ] && { echo "--- console.err"; tail -20 "$out/console.err"; }
[ -f "$out/summary.md" ] && cat "$out/summary.md"
exit $rc
