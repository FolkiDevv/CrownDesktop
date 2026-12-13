#!/bin/bash
# usage: init.sh <run-slug>          (run inside a CrownDesktop worktree)
# Creates the durable run folder with the briefs filled in, STATE.md and journal.md. Safe to run again.
set -euo pipefail
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"
[ $# -eq 1 ] || { echo "usage: init.sh <run-slug>" >&2; exit 2; }
valid_name "$1" || exit 2
H=$CROWN_SWARM_HOME; RUN="$H/runs/$1"
mkdir -p "$H/shared" "$RUN/brief" "$RUN/issues"

[ -f "$H/shared/README.md" ] || cat > "$H/shared/README.md" <<'MD'
# Shared swarm notes

What the next agent needs and the repository does not hold: stand states, tool traps found on this machine, which
VM image is current. No secrets. Proven scripts go into the skill's kit through a pull request, not here.
MD

for f in COMMON.md EXECUTOR.md LIVE-CHECK.md; do
  sed -e "s|{{RUN}}|$(winpath "$RUN")|g" -e "s|{{KIT}}|$(winpath "$KIT")|g" -e "s|{{SWARM}}|$(winpath "$H")|g" \
      -e "s|{{REPO}}|$(winpath "$(crown_repo)")|g" -e "s|{{SKILL}}|$(winpath "$(cd "$KIT/.." && pwd)")|g" \
      "$KIT/../briefs/$f" > "$RUN/brief/$f"
done

[ -f "$RUN/STATE.md" ] || cat > "$RUN/STATE.md" <<'MD'
# Swarm state

One row per issue, rewritten in place. History goes to journal.md, which nobody reads back.

Owner's answers: <scope, approver, merge rights (--admin?), agents at once, fast mode, autonomy>
Base: origin/dev <sha>

| issue | lane | executor thread | branch, head | VM / live check | PR | state | next step |
|---|---|---|---|---|---|---|---|
MD
touch "$RUN/journal.md"

echo "RUN=$(winpath "$RUN")"
echo "KIT=$(winpath "$KIT")"
