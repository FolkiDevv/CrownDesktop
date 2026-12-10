#!/bin/bash
# Crown: the notes of a GitHub release, for .github/workflows/release.yml. The changes come from CROWN_CHANGELOG.md:
# a stable release takes its "#### <version>" section, a preview the "#### Unreleased" section (what the next stable
# release will bring so far). Without such a section the notes list the commits since the previous release, with a
# warning. Below the changes come the downloads and how to install them.
#
#   release_notes.sh <stable|preview> <version> <tag>
#
# <version> is MAJOR.MINOR.PATCH and <tag> the release tag (v1.0.0, v1.0.0-pre.3). Run it at the commit being released,
# with the history and the tags (git describe finds the previous release).
set -euo pipefail

USAGE="usage: release_notes.sh <stable|preview> <version> <tag>"
CHANNEL="${1:?$USAGE}"
VERSION="${2:?$USAGE}"
TAG="${3:?$USAGE}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CHANGELOG="$ROOT/CROWN_CHANGELOG.md"
ASSET_VERSION="${TAG#v}"

# The lines of one "#### <heading>" section, without the blank lines around it.
section() {
    awk -v heading="$1" '
        { sub(/\r$/, "") }
        /^#### / {
            if (found) exit
            title = substr($0, 6)
            gsub(/^[ \t]+|[ \t]+$/, "", title)
            found = title == heading
            next
        }
        found && (started || NF) { started = 1; lines[++n] = $0 }
        END {
            while (n > 0 && lines[n] ~ /^[ \t]*$/) n--
            for (i = 1; i <= n; i++) print lines[i]
        }
    ' "$CHANGELOG"
}

# At most $2 commit subjects since $1 (or since the start).
commits() {
    local range="${1:+$1..}HEAD" total
    total=$(git -C "$ROOT" rev-list --count --no-merges "$range")
    git -C "$ROOT" log --no-merges --format='* %s' -n "$2" "$range"
    if [ "$total" -gt "$2" ]; then echo "* … и ещё $((total - $2))"; fi
}

case "$CHANNEL" in
stable)
    HEADING="$VERSION"
    # The previous stable release: v<x.y.z> without a suffix.
    PREV=$(git -C "$ROOT" describe --tags --abbrev=0 --match 'v[0-9]*' --exclude '*-*' HEAD^ 2>/dev/null || true)
    ;;
preview)
    HEADING=Unreleased
    PREV=$(git -C "$ROOT" describe --tags --abbrev=0 --match 'v[0-9]*' HEAD^ 2>/dev/null || true)
    ;;
*)
    echo "$USAGE" >&2
    exit 2
    ;;
esac

CHANGES="$(section "$HEADING")"
if [ -z "${CHANGES//[[:space:]]/}" ]; then
    echo "::warning::No '#### $HEADING' section in CROWN_CHANGELOG.md: the release notes list the commits instead" >&2
    CHANGES="$(commits "$PREV" 50)"
fi

if [ "$CHANNEL" = preview ]; then
    echo "Предварительная версия Crown **$ASSET_VERSION**: может содержать ошибки. Стабильные версии помечены как Latest."
    echo
fi
echo "## Что нового"
echo
printf '%s\n' "$CHANGES"
if [ -n "$PREV" ] && [ -n "${GITHUB_REPOSITORY:-}" ]; then
    echo
    echo "Все изменения: https://github.com/$GITHUB_REPOSITORY/compare/$PREV...$TAG"
fi
cat << EOF

## Установка

| Система | Файл |
|---|---|
| Windows 10 1809+ x64 | \`Crown-Setup-$ASSET_VERSION-windows-x64.exe\` |
| Linux x64 (glibc 2.28+) | \`Crown-$ASSET_VERSION-linux-x64.zip\` |
| macOS 14.4+ Apple Silicon | \`Crown-$ASSET_VERSION-macos-arm64.zip\` |

- **Windows.** Запустите установщик. Он не подписан, поэтому SmartScreen может показать «Система Windows защитила ваш компьютер»: нажмите «Подробнее» → «Выполнить в любом случае».
- **Linux.** Распакуйте архив и запустите \`Crown/Crown\`. Qt уже внутри архива.
- **macOS.** Распакуйте архив и перенесите \`Crown.app\` в «Программы». Приложение не подписано Apple, поэтому при первом запуске macOS сообщит, что не может проверить разработчика, или что приложение повреждено. Снимите карантин в Терминале:

  \`\`\`
  xattr -dr com.apple.quarantine /Applications/Crown.app
  \`\`\`

  Или откройте «Системные настройки» → «Конфиденциальность и безопасность» и нажмите «Всё равно открыть».

Контрольные суммы SHA-256 файлов — в \`SHA256SUMS\`. Проверка в папке со скачанным файлом: \`sha256sum -c SHA256SUMS --ignore-missing\`.
EOF
