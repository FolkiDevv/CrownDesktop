#!/bin/bash
# Shared helpers of the crown-swarm kit. Source it: . "$KIT/lib.sh"
# Loads the machine paths (machine.env) into the environment and defines the helpers below.

KIT=${KIT:-$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)}
export KIT

load_machine_env() {
  local f=${CROWN_MACHINE_ENV:-$HOME/.crown-swarm/machine.env} line k
  [ -f "$f" ] || { echo "no $f: copy $KIT/machine.env.example there and fix the paths" >&2; return 1; }
  while IFS= read -r line || [ -n "$line" ]; do
    line=${line%$'\r'}
    [[ $line =~ ^[[:space:]]*([A-Z_][A-Z0-9_]*)=(.*)$ ]] || continue
    k=${BASH_REMATCH[1]}
    [ -n "${!k:-}" ] || export "$k=${BASH_REMATCH[2]}"
  done < "$f"
  for k in CROWN_TOOLCHAINS CROWN_SWARM_HOME CROWN_TMP CROWN_BUILD_ROOT CROWN_UI_LOCK CROWN_TESTVM_STATE; do
    [ -n "${!k:-}" ] || { echo "$f has no $k" >&2; return 1; }
  done
}
load_machine_env || { return 1 2>/dev/null || exit 1; }

# Main checkout of the repository. Worktrees share its objects.
crown_repo() {
  local c
  c=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null) || {
    echo "run this inside a CrownDesktop worktree" >&2; return 1; }
  dirname "$c"
}

# Path form Windows tools accept (D:/...), also when given /d/...
winpath() { cygpath -m "$1" 2>/dev/null || echo "$1"; }

# Age of a file or folder in whole minutes. A missing path is 0 minutes old: "not there" never reads as "very old".
age_min() { local t; t=$(stat -c %Y "$1" 2>/dev/null) || { echo 0; return 0; }; echo $(( ( $(date +%s) - t ) / 60 )); }

# Names become file and folder names: letters, digits, dot, dash, underscore only.
valid_name() {
  case "$1" in ""|.|..|*[!A-Za-z0-9._-]*) echo "bad name: '$1' (allowed: letters, digits, . _ -)" >&2; return 1;; esac
}

# Who holds a lock: the task name plus the agent's session key, as testvm/vm-lock writes it.
lock_owner() { echo "$1 session=${T3CODE_THREAD_ID:-${CLAUDE_CODE_SESSION_ID:-none}} $(date -Is)"; }
