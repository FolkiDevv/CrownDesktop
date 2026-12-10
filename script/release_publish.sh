#!/bin/bash
# Crown: publishes a release that release.yml assembled (docs/agents/release.md).
#
#   release_publish.sh <stable|preview> <tag> <dist dir> <notes file>
#
# <dist dir> holds the three assets of <tag> and SHA256SUMS. Needs gh with GH_TOKEN (contents: write) and GH_REPO; the
# tag is created at $GITHUB_SHA.
#   stable   the release <tag>, marked Latest.
#   preview  the pre-release <tag>; then the pre-release $PREVIEW_TAG (preview) is replaced by one with the same assets
#            under names without the version, so releases/download/preview/Crown-Setup-windows-x64.exe and the others
#            always give the newest preview; then only the newest $KEEP_PREVIEWS (3) v*-pre.* pre-releases are kept,
#            the older ones are deleted with their tags.
# RELEASE_DRAFT=true creates drafts instead (no tags, nothing public) and deletes nothing: a test of this script.
set -euo pipefail

USAGE="usage: release_publish.sh <stable|preview> <tag> <dist dir> <notes file>"
CHANNEL="${1:?$USAGE}"
TAG="${2:?$USAGE}"
DIST="${3:?$USAGE}"
NOTES="${4:?$USAGE}"
: "${GH_REPO:?set GH_REPO to owner/repo}" "${GITHUB_SHA:?set GITHUB_SHA to the commit to release}"
KEEP_PREVIEWS="${KEEP_PREVIEWS:-3}"
[[ "$KEEP_PREVIEWS" =~ ^[1-9][0-9]*$ ]] || { echo "KEEP_PREVIEWS must be a positive number" >&2; exit 2; }
PREVIEW_TAG="${PREVIEW_TAG:-preview}"
DRAFT="${RELEASE_DRAFT:-false}"
VERSION="${TAG#v}"
ASSETS=("Crown-Setup-$VERSION-windows-x64.exe" "Crown-$VERSION-linux-x64.zip" "Crown-$VERSION-macos-arm64.zip")
# The same assets in the preview release: the version taken out of the name.
STABLE_NAMES=("Crown-Setup-windows-x64.exe" "Crown-linux-x64.zip" "Crown-macos-arm64.zip")

DRAFT_FLAG=()
if [ "$DRAFT" = true ]; then DRAFT_FLAG=(--draft); fi

# Every asset and its checksum, before anything is published.
for asset in "${ASSETS[@]}"; do
    [ -s "$DIST/$asset" ] || { echo "::error::$DIST/$asset is missing" >&2; exit 1; }
done
(cd "$DIST" && sha256sum -c SHA256SUMS)
FILES=("${ASSETS[@]/#/$DIST/}" "$DIST/SHA256SUMS")

case "$CHANNEL" in
stable)
    gh release create "$TAG" "${FILES[@]}" "${DRAFT_FLAG[@]}" --latest --target "$GITHUB_SHA" --title "Crown $VERSION" \
        --notes-file "$NOTES"
    exit 0
    ;;
preview)
    gh release create "$TAG" "${FILES[@]}" "${DRAFT_FLAG[@]}" --prerelease --latest=false --target "$GITHUB_SHA" \
        --title "Crown $VERSION" --notes-file "$NOTES"
    ;;
*)
    echo "$USAGE" >&2
    exit 2
    ;;
esac

# The preview release: the same files under the names without the version, and their own SHA256SUMS.
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
for i in "${!ASSETS[@]}"; do
    cp "$DIST/${ASSETS[$i]}" "$work/${STABLE_NAMES[$i]}"
done
(cd "$work" && sha256sum "${STABLE_NAMES[@]}" > SHA256SUMS)
cat > "$work/notes.md" << EOF
Последняя предварительная версия Crown — [$TAG](https://github.com/$GH_REPO/releases/tag/$TAG): что в ней нового и как установить, написано там.

Каждая новая предварительная версия заменяет этот релиз, поэтому ссылки на его файлы не меняются:
- https://github.com/$GH_REPO/releases/download/$PREVIEW_TAG/Crown-Setup-windows-x64.exe
- https://github.com/$GH_REPO/releases/download/$PREVIEW_TAG/Crown-linux-x64.zip
- https://github.com/$GH_REPO/releases/download/$PREVIEW_TAG/Crown-macos-arm64.zip
EOF
if [ "$DRAFT" = true ]; then
    echo "Draft run: the existing $PREVIEW_TAG release is kept"
else
    if gh release view "$PREVIEW_TAG" > /dev/null 2>&1; then
        gh release delete "$PREVIEW_TAG" --cleanup-tag --yes
    fi
    # A tag left without its release (deleted in the web UI) would keep the new release on its old commit.
    if gh api "repos/$GH_REPO/git/ref/tags/$PREVIEW_TAG" > /dev/null 2>&1; then
        gh api -X DELETE "repos/$GH_REPO/git/refs/tags/$PREVIEW_TAG"
    fi
fi
gh release create "$PREVIEW_TAG" "${STABLE_NAMES[@]/#/$work/}" "$work/SHA256SUMS" "${DRAFT_FLAG[@]}" --prerelease \
    --latest=false --target "$GITHUB_SHA" --title "Crown preview ($TAG)" --notes-file "$work/notes.md"

# The newest $KEEP_PREVIEWS published previews stay; drafts and the preview release are not counted.
gh release list --limit 200 --exclude-drafts --json tagName,isPrerelease,createdAt --jq "
    [.[] | select(.isPrerelease and (.tagName | test(\"^v[0-9]+\\\\.[0-9]+\\\\.[0-9]+-pre\\\\.[0-9]+\$\")))]
    | sort_by(.createdAt) | reverse | .[${KEEP_PREVIEWS}:] | .[].tagName" |
    while read -r old; do
        if [ "$DRAFT" = true ]; then
            echo "Draft run: would delete the old preview $old"
        else
            echo "Deleting the old preview $old"
            gh release delete "$old" --cleanup-tag --yes
        fi
    done
