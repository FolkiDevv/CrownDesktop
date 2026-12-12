#!/bin/bash
# Crown: the release a merge into main publishes, as buildScript/release_plan.sh in FolkiDevv/Crown. crown.properties
# declares the version (VERSION_NAME) and the channel (RELEASE): preview publishes v<VERSION_NAME>-pre.<N>, N being one
# above the newest preview of that version on origin; stable publishes v<VERSION_NAME>. ci.yml checks it on pull
# requests.
#
#   release_plan.sh           the plan as key=value lines for $GITHUB_OUTPUT: version, channel (stable/preview), build
#                             (N for a preview, empty for stable), tag and exists (the stable tag is already on origin;
#                             a preview always gets a new tag). Fails when the declaration cannot be published.
#   release_plan.sh --check   pull request check: prints what merging into main publishes (also to $GITHUB_STEP_SUMMARY)
#                             and fails when it cannot be published: malformed declaration, a stable release that is
#                             already out, a preview of a released version, a tag not above every published one.
#   release_plan.sh --check --warn
#                             the same, but only warns (pull requests into dev: main is still far away).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CHANGELOG="$ROOT/CROWN_CHANGELOG.md"
CHECK=false
WARN=false
for arg in "$@"; do
    case "$arg" in
        --check) CHECK=true ;;
        --warn) WARN=true ;;
        *) echo "usage: release_plan.sh [--check [--warn]]" >&2; exit 2 ;;
    esac
done

summary() {
    printf '%s\n' "$*"
    if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then printf '%s\n' "$*" >> "$GITHUB_STEP_SUMMARY"; fi
}

fail() {
    if [ "$CHECK" = true ]; then
        summary "Release plan: $*"
        if [ "$WARN" = true ]; then
            echo "::warning::$*"
            exit 0
        fi
    fi
    echo "::error::$*" >&2
    exit 1
}

# The order of releases as one number: a version's previews (build 1..998) come before its stable release (999).
order() {
    [[ "$1" =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})$ ]] || return 1
    local major=$((10#${BASH_REMATCH[1]})) minor=$((10#${BASH_REMATCH[2]})) patch=$((10#${BASH_REMATCH[3]}))
    if [ "$major" -gt 999 ] || [ "$minor" -gt 999 ] || [ "$patch" -gt 999 ]; then return 1; fi
    echo $((((major * 1000 + minor) * 1000 + patch) * 1000 + $2))
}

text="$(cat "$ROOT/crown.properties")"
VERSION_NAME="$(printf '%s\n' "$text" | sed -n 's/^VERSION_NAME=//p' | tr -d '\r[:space:]')"
RELEASE="$(printf '%s\n' "$text" | sed -n 's/^RELEASE=//p' | tr -d '\r[:space:]')"
order "$VERSION_NAME" 0 > /dev/null ||
    fail "crown.properties: VERSION_NAME must be MAJOR.MINOR.PATCH (each 0..999), got '$VERSION_NAME'"

# The tags already on origin: vX.Y.Z and vX.Y.Z-pre.N. Throne's tags (1.4.6) are not fetched into refs/tags
# (docs/agents/upstream-sync.md) and have no v anyway.
TAGS="$(git -C "$ROOT" ls-remote --tags origin 'refs/tags/v*' | sed -n 's#.*refs/tags/\(v[^^]*\)$#\1#p')" ||
    fail "git ls-remote origin failed"
STABLE_EXISTS=false
if grep -qxF "v$VERSION_NAME" <<< "$TAGS"; then STABLE_EXISTS=true; fi
MAX_ORDER=0
MAX_TAG=
LAST_PRE=0
while read -r tag; do
    [ -n "$tag" ] || continue
    if [[ "$tag" =~ ^v([0-9]+\.[0-9]+\.[0-9]+)$ ]]; then
        n="$(order "${BASH_REMATCH[1]}" 999)" || continue
    elif [[ "$tag" =~ ^v([0-9]+\.[0-9]+\.[0-9]+)-pre\.([0-9]{1,3})$ ]]; then
        [ "$((10#${BASH_REMATCH[2]}))" -le 998 ] || continue
        n="$(order "${BASH_REMATCH[1]}" "$((10#${BASH_REMATCH[2]}))")" || continue
        if [ "${BASH_REMATCH[1]}" = "$VERSION_NAME" ] && [ "$((10#${BASH_REMATCH[2]}))" -gt "$LAST_PRE" ]; then
            LAST_PRE=$((10#${BASH_REMATCH[2]}))
        fi
    else
        continue
    fi
    if [ "$n" -gt "$MAX_ORDER" ]; then MAX_ORDER="$n" MAX_TAG="$tag"; fi
done <<< "$TAGS"

case "$RELEASE" in
    stable)
        CHANNEL=stable
        BUILD=
        TAG="v$VERSION_NAME"
        EXISTS="$STABLE_EXISTS"
        ORDER="$(order "$VERSION_NAME" 999)"
        ;;
    preview)
        if [ "$STABLE_EXISTS" = true ]; then
            fail "v$VERSION_NAME is already released: raise VERSION_NAME in crown.properties (dev) for previews of the next version"
        fi
        CHANNEL=preview
        BUILD=$((LAST_PRE + 1))
        if [ "$BUILD" -gt 998 ]; then
            fail "998 previews of $VERSION_NAME: release it or raise VERSION_NAME in crown.properties"
        fi
        TAG="v$VERSION_NAME-pre.$BUILD"
        EXISTS=false
        ORDER="$(order "$VERSION_NAME" "$BUILD")"
        ;;
    *)
        fail "crown.properties: RELEASE must be 'preview' or 'stable', got '$RELEASE'"
        ;;
esac

if [ "$CHECK" = false ]; then
    printf '%s\n' "version=$VERSION_NAME" "channel=$CHANNEL" "build=$BUILD" "tag=$TAG" "exists=$EXISTS"
    exit 0
fi

if [ "$EXISTS" = true ]; then
    fail "v$VERSION_NAME is already released: raise VERSION_NAME in crown.properties and set RELEASE=preview (or stable)"
fi
if [ "$ORDER" -le "$MAX_ORDER" ]; then
    fail "$TAG is not above the published $MAX_TAG: the updater would not take it as an update"
fi
summary "Release plan: merging into main publishes the $CHANNEL release \`$TAG\`."
if [ "$CHANNEL" = stable ] && ! tr -d '\r' < "$CHANGELOG" | grep -xF "#### $VERSION_NAME" > /dev/null; then
    echo "::warning::No '#### $VERSION_NAME' section in CROWN_CHANGELOG.md: move the Unreleased entries into it"
    summary "No \`#### $VERSION_NAME\` section in CROWN_CHANGELOG.md: move the Unreleased entries into it."
fi
