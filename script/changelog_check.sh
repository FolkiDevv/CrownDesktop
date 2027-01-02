#!/bin/bash
# Crown: a change to the app needs a line under "#### Unreleased" in CROWN_CHANGELOG.md, the release notes of the next
# release (the release moves them under its version). ci.yml runs it on pull requests into dev; a pull request that
# changes app files without changing what the user gets (a refactoring) takes the no-changelog label instead.
#
#   changelog_check.sh <base> <head>   fails when <base>..<head> changes app files but adds no line under Unreleased
#
# App files: what goes into the app or its core (sources, resources, sing-box patches, the build and deploy scripts),
# the simple interface's CrownUI (desktop/) and its test build (script/build_simple.sh, script/simple/) included.
# Tests, docs and CI are not.
set -euo pipefail

USAGE="usage: changelog_check.sh <base> <head>"
BASE="${1:?$USAGE}"
HEAD="${2:?$USAGE}"
CHANGELOG=CROWN_CHANGELOG.md
APP_FILES='^(src|include|core|core-patches|res|3rdparty|cmake|desktop)/|^CMakeLists\.txt$|^script/(build_go\.sh|build_simple\.sh|deploy_[^/]*\.sh|windows_installer\.iss|simple/.*)$'
NOT_APP_FILES='_test\.go$|/testdata/|\.md$|^script/simple/(test\.sh|windows/(test_installer\.sh|vm_check\.ps1))$'

summary() {
    printf '%s\n' "$*"
    if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then printf '%s\n' "$*" >> "$GITHUB_STEP_SUMMARY"; fi
}

# The non-empty lines of the Unreleased section of CROWN_CHANGELOG.md at a commit; nothing when it has no file.
unreleased() {
    { git show "$1:$CHANGELOG" 2>/dev/null || true; } | awk '
        { sub(/\r$/, "") }
        /^#### / { found = $0 == "#### Unreleased"; next }
        found && NF { print }
    '
}

# grep without -q: an early exit would kill the writer with SIGPIPE, which pipefail reports as a failure.
if ! git show "$HEAD:$CHANGELOG" 2>/dev/null | tr -d '\r' | grep -xF '#### Unreleased' > /dev/null; then
    echo "::error::$CHANGELOG has no '#### Unreleased' section: it heads the file, above the released versions" >&2
    exit 1
fi

changed="$(git -c core.quotePath=false diff --name-only --no-renames "$BASE" "$HEAD")"
app_files="$(grep -E "$APP_FILES" <<< "$changed" | grep -Ev "$NOT_APP_FILES" || true)"
if [ -z "$app_files" ]; then
    summary "Changelog: no app files changed, no entry needed."
    exit 0
fi

added="$(grep -Fxv -f <(unreleased "$BASE") <(unreleased "$HEAD") || true)"
if [ -n "$added" ]; then
    summary "Changelog: the entry under Unreleased:"
    summary "$added"
    exit 0
fi

summary "Changelog: app files changed, but no entry under Unreleased in $CHANGELOG:"
summary "$app_files"
echo "::error::This pull request changes the app but adds no line under '#### Unreleased' in $CHANGELOG. Add what the user gets there; a change the user does not see (a refactoring) takes the no-changelog label instead, then rerun this job." >&2
exit 1
