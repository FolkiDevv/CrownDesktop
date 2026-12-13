#!/bin/bash
# Crown: publishes a release that release.yml assembled (docs/agents/release.md).
#
#   release_publish.sh <stable|preview> <tag> <dist dir> <notes file>
#
# <dist dir> holds the three assets, SHA256SUMS and the version file crown-update.json (script/release_version_file.py).
# The asset names carry no version (script/pack_release.sh), so releases/latest/download/<name> gives the newest stable
# release and releases/download/preview/<name> the newest preview: the updater reads crown-update.json there (#110).
# Needs gh with GH_TOKEN (contents: write) and GH_REPO; the tag is created at $GITHUB_SHA.
#   stable   the release <tag>, marked Latest.
#   preview  the pre-release <tag>; then the pre-release $PREVIEW_TAG (preview) is replaced by one with the same files;
#            then only the newest $KEEP_PREVIEWS (3) v*-pre.* pre-releases are kept, the older ones are deleted with
#            their tags.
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
ASSETS=(Crown-Setup-windows-x64.exe Crown-linux-x64.zip Crown-macos-arm64.zip)
VERSION_FILE=crown-update.json

case "$DRAFT" in true | false) ;; *) echo "RELEASE_DRAFT must be true or false" >&2; exit 2 ;; esac
case "$CHANNEL" in
stable) KIND=(--latest) ;;
preview) KIND=(--prerelease --latest=false) ;;
*)
    echo "$USAGE" >&2
    exit 2
    ;;
esac

# Every asset, its checksum and the version file, before anything is published.
for asset in "${ASSETS[@]}"; do
    [ -s "$DIST/$asset" ] || { echo "::error::$DIST/$asset is missing" >&2; exit 1; }
done
(cd "$DIST" && sha256sum -c SHA256SUMS)
python3 "$(dirname "$0")/release_version_file.py" check "$CHANNEL" "$TAG" "$DIST"
FILES=("${ASSETS[@]/#/$DIST/}" "$DIST/SHA256SUMS" "$DIST/$VERSION_FILE")

# A rerun of a publish that failed after this step finds the release in place and goes on with the rest. gh creates a
# release as a draft, uploads the files and publishes it last, so a run killed during the upload leaves a draft: it goes.
existing="$(gh release view "$TAG" --json isDraft --jq .isDraft 2> /dev/null || true)"
if [ "$DRAFT" = false ] && [ "$existing" = false ]; then
    echo "$TAG is already published: a rerun, only the steps after it run"
else
    if [ "$DRAFT" = false ] && [ "$existing" = true ]; then gh release delete "$TAG" --yes; fi
    gh release create "$TAG" "${FILES[@]}" --draft="$DRAFT" "${KIND[@]}" --target "$GITHUB_SHA" --title "Crown $VERSION" \
        --notes-file "$NOTES"
fi
[ "$CHANNEL" = preview ] || exit 0

# The preview release: the same files and SHA256SUMS, with a link to the release of $TAG.
NOTES_PREVIEW="$(mktemp)"
trap 'rm -f "$NOTES_PREVIEW"' EXIT
cat > "$NOTES_PREVIEW" << EON
Последняя предварительная версия Crown — [$TAG](https://github.com/$GH_REPO/releases/tag/$TAG): что в ней нового и как установить, написано там.

Каждая новая предварительная версия заменяет этот релиз, поэтому ссылки на его файлы не меняются:
- https://github.com/$GH_REPO/releases/download/$PREVIEW_TAG/Crown-Setup-windows-x64.exe
- https://github.com/$GH_REPO/releases/download/$PREVIEW_TAG/Crown-linux-x64.zip
- https://github.com/$GH_REPO/releases/download/$PREVIEW_TAG/Crown-macos-arm64.zip
EON
if [ "$DRAFT" = true ]; then
    echo "Draft run: the existing $PREVIEW_TAG release is kept"
else
    if gh release view "$PREVIEW_TAG" > /dev/null 2>&1; then
        gh release delete "$PREVIEW_TAG" --yes
    fi
    # The tag goes on its own: a draft left by a killed upload has none, and a tag left without its release (deleted in
    # the web UI) would keep the new release on its old commit.
    if gh api "repos/$GH_REPO/git/ref/tags/$PREVIEW_TAG" > /dev/null 2>&1; then
        gh api -X DELETE "repos/$GH_REPO/git/refs/tags/$PREVIEW_TAG"
    fi
fi
gh release create "$PREVIEW_TAG" "${FILES[@]}" --draft="$DRAFT" --prerelease --latest=false --target "$GITHUB_SHA" \
    --title "Crown preview ($TAG)" --notes-file "$NOTES_PREVIEW"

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
