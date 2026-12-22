#!/bin/bash
# Crown: whether a pull request into dev needs the app built and the core checked. ci.yml skips both when every changed
# file is one no build or test reads: docs, the agents' skills, the review settings. Any other file, a new kind of file
# included, needs the build.
#
#   ci_needs_build.sh <base> <head>   prints build=true or build=false for GITHUB_OUTPUT
set -euo pipefail

USAGE="usage: ci_needs_build.sh <base> <head>"
BASE="${1:?$USAGE}"
HEAD="${2:?$USAGE}"
# Not every .md: the ones under core/ and core-patches/ are in the cache key of the core, some lie in its test data.
NO_BUILD_FILES='^(docs|\.agents|\.claude)/|^[^/]+\.md$|^src/.*\.md$|^\.github/workflows/pr-review\.yml$'

changed="$(git -c core.quotePath=false diff --name-only --no-renames "$BASE" "$HEAD")"
build_files="$(grep -Ev "$NO_BUILD_FILES" <<< "$changed" || true)"
if [ -n "$build_files" ]; then
    echo "Building, these files need it:" >&2
    printf '%s\n' "$build_files" >&2
    echo "build=true"
else
    echo "::notice::Only docs, agent skills or review settings changed: the app build and the core checks are skipped" >&2
    echo "build=false"
fi
