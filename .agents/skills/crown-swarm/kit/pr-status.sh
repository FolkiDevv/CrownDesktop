#!/bin/bash
# usage: pr-status.sh <PR number> [--verdict]
# One screen for the merge gate of a CrownDesktop PR: head, merge state, checks, approval, open review threads.
# --verdict shows the status attached to this exact head.
set -uo pipefail
N=${1:?PR number}; R=FolkiDevv/CrownDesktop
gh pr view "$N" -R "$R" --json number,state,headRefOid,mergeStateStatus,reviewDecision,isDraft,labels \
  --jq '"#\(.number) \(.state) head \(.headRefOid[0:10]) merge=\(.mergeStateStatus) review=\(.reviewDecision // "none") draft=\(.isDraft) labels=\([.labels[].name] | join(","))"'
echo "checks: $(gh pr checks "$N" -R "$R" --json bucket --jq 'group_by(.bucket) | map("\(.[0].bucket)=\(length)") | join(" ")' 2>/dev/null)"
gh pr checks "$N" -R "$R" --json name,bucket --jq '.[] | select(.bucket == "fail" or .bucket == "cancel") | "  \(.bucket): \(.name)"' 2>/dev/null
open=$(gh api graphql -F n="$N" -f query='query($n:Int!){repository(owner:"FolkiDevv",name:"CrownDesktop"){pullRequest(number:$n){reviewThreads(first:100){nodes{isResolved}}}}}' \
  --jq '[.data.repository.pullRequest.reviewThreads.nodes[] | select(.isResolved | not)] | length')
echo "open review threads: $open"
if [ "${2:-}" = "--verdict" ]; then
  head=$(gh pr view "$N" -R "$R" --json headRefOid --jq .headRefOid) || exit 1
  gh api "repos/$R/commits/$head/status" --jq '[.statuses[] | select(.context == "Scored review")][0] |
    if . then "\(.state) \(.description) \(.target_url)" else "No scored review on this head" end'
fi
