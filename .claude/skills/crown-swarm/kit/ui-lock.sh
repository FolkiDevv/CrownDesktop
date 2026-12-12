#!/bin/bash
# usage: ui-lock.sh take <task> [wait-min=30] | drop | show
# The host has one desktop for every agent: clicks and keys go to whatever window is on top. Hold this lock for any
# live UI action on the host (clicks, typing, screen captures, UIA), as briefly as one series of checks.
# Test VMs have their own desktops and their own locks (testvm/vm-lock): this lock is for the host only.
set -uo pipefail
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"
L=$CROWN_UI_LOCK
case "${1:-}" in
  take)
    task=${2:?task}; wait=${3:-30}; valid_name "$task" || exit 2
    end=$(( $(date +%s) + wait * 60 ))
    until mkdir "$L" 2>/dev/null; do
      [ "$(date +%s)" -lt "$end" ] || { echo "ui-lock busy after $wait min: $(cat "$L/owner" 2>/dev/null) ($(age_min "$L") min old)" >&2; exit 1; }
      sleep 20
    done
    lock_owner "$task" > "$L/owner"; echo "ui-lock taken: $task" ;;
  drop) rm -rf "$L"; echo "ui-lock free" ;;
  show) if [ -d "$L" ]; then echo "held $(age_min "$L") min: $(cat "$L/owner" 2>/dev/null)"; else echo "free"; fi ;;
  *) echo "usage: ui-lock.sh take <task> [wait-min] | drop | show" >&2; exit 2 ;;
esac
