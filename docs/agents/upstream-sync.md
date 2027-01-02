# Синхронизация с апстримом Throne

CrownDesktop — синхронизируемый форк [throneproj/Throne](https://github.com/throneproj/Throne). Изменения апстрима вливаются в наш `dev` merge-коммитом через PR. Rebase не делаем: история `dev` не переписывается, а следующий merge находит общую базу сам. Почему так — `docs/adr/0001-synced-fork-of-throne.md`.

Для работы после отказа от Qt владелец выбрал [новый порядок синхронизации](../design/migration/retirement.md). До отказа от Qt сохраняем полное слияние в `dev` через PR.

## Когда сливать

- Перед каждым релизом CrownDesktop (PR `dev → main`).
- Когда в апстриме вышел важный фикс sing-box или ядра (`core/`).

В остальное время апстрим не трогаем.

## Remote апстрима

Один раз на клон:

```bash
git remote add upstream https://github.com/throneproj/Throne
git config remote.upstream.tagOpt --no-tags
gh repo set-default FolkiDevv/CrownDesktop
```

- Ветка апстрима — `dev`.
- `--no-tags` держит теги Throne (`1.4.6` и т. п.) вне `refs/tags`, где живут наши `1.0.0-pre.N`.
- Без `gh repo set-default` после появления `upstream` команды `gh pr …` и `gh issue …` могут уйти в `throneproj/Throne`. Проверка: `gh repo set-default --view` печатает `FolkiDevv/CrownDesktop`.

## Как сливать

1. Проверить, что `gh repo set-default --view` печатает `FolkiDevv/CrownDesktop` (иначе — раздел выше). Обновить обе стороны и посмотреть, есть ли что сливать:

   ```bash
   git fetch origin dev
   git fetch upstream dev
   git fetch upstream '+refs/tags/*:refs/upstream-tags/*'
   git log --oneline origin/dev..upstream/dev
   ```

   Пустой вывод — апстрим уже влит, дальше идти не нужно.

2. Узнать версию Throne, до которой обновляемся (последний тег апстрима в сливаемой истории):

   ```bash
   git for-each-ref --merged upstream/dev --sort=-creatordate --count=1 \
     --format='%(refname:lstrip=2)' refs/upstream-tags
   ```

   Если после этого тега в `upstream/dev` есть ещё коммиты, версия записывается как `<тег>+<короткий SHA upstream/dev>`, например `1.4.6+8ef707e1`. Тег — чужие данные: если он не похож на `1.4.6` (только цифры и точки), вместо него взять короткий SHA `upstream/dev`. Версию в командах писать в одинарных кавычках.

3. Ветка от свежего `dev` и merge без rebase, без squash и без автокоммита:

   ```bash
   git switch -c chore/upstream-sync-$(date +%Y-%m-%d) origin/dev
   git merge --no-ff --no-commit upstream/dev
   ```

   Заранее увидеть конфликты, ничего не трогая в рабочем дереве: `git merge-tree --write-tree --name-only origin/dev upstream/dev`. Код выхода 0 — merge чистый, 1 — после первой строки (id дерева) идёт список файлов с конфликтами.

4. Вернуть `.github/` к нашей версии. Это обязательно и при чистом merge: новый или изменённый workflow апстрима не даёт конфликта, но запустится в нашем репозитории с нашими секретами.

   ```bash
   git rm -r -q -f .github && git checkout HEAD -- .github
   git diff --cached --name-status HEAD -- .github   # должно быть пусто
   ```

5. Разрешить остальные конфликты (раздел ниже), затем `git diff --check --cached` (ловит забытые маркеры `<<<<<<<`; `git commit` их не ловит) и `git commit -m 'Слияние с Throne <версия>'`.

6. Проверки после merge (раздел ниже), запись в `CROWN_CHANGELOG.md`, отдельным коммитом в той же ветке.

7. PR в `dev` (раздел «PR»). Мерджить **merge-коммитом**, не squash и не rebase: иначе связь с историей апстрима теряется и следующий sync снова принесёт те же коммиты с конфликтами.

## Типовые конфликты

Список файлов с конфликтами: `git diff --name-only --diff-filter=U`. Ниже вывод `git merge` и разрешения проверены пробным merge.

### Workflow апстрима: «изменено у них / удалено у нас»

У нас свой CI, `.github/workflows/build.yml` апстрима удаляется (CrownDesktop#6). Когда апстрим правит удалённый у нас workflow:

```
CONFLICT (modify/delete): .github/workflows/build.yml deleted in HEAD and modified in upstream/dev.  Version upstream/dev of .github/workflows/build.yml left in tree.
```

Разрешение — оставить файл удалённым. Шаг 4 «Как сливать» делает это для всего `.github/` разом; для одного файла:

```bash
git rm .github/workflows/build.yml
```

### Брендинг: оставляем свою версию

Имена и тексты, инсталлятор (`script/windows_installer.iss`), `res/MacOSXBundleInfo.plist`. Конфликт выглядит как обычный `CONFLICT (content)`.

```bash
git checkout --ours -- script/windows_installer.iss res/MacOSXBundleInfo.plist
git add script/windows_installer.iss res/MacOSXBundleInfo.plist
```

Иконки Crown лежат в `res/crown/` и генерируются `script/crown/gen_icons.py`, апстрим их не трогает. Иконки Throne (`res/Throne.ico`, `res/Throne.icns`, `res/public/*.png`) у нас удалены. Если апстрим их поменял, будет `CONFLICT (modify/delete)` — оставить удалёнными: `git rm res/Throne.ico`. Тексты с «Throne» в исходниках и переводах не правим: их переименовывает переводчик `src/crown/brand` во время работы.

`--ours` при merge — это наша сторона (`dev`). Перед этим прочитать изменение апстрима (`git diff ...upstream/dev -- <файл>`, три точки — от общей базы). Если оно не про брендинг, а, например, новый файл в инсталляторе или новая зависимость, перенести его в нашу версию руками.

### Точки подключения Crown в общем коде

Код Crown живёт в `src/crown/` и `core/crown/`. В общий код Throne добавлены только вызовы в него. Если апстрим поменял код вокруг такого вызова:

```
<<<<<<< HEAD
project(Throne VERSION 0.1)
# вызов Crown
=======
project(Throne VERSION 0.2)
>>>>>>> upstream/dev
```

Разрешение — взять версию апстрима и вернуть в неё наш вызов:

```
project(Throne VERSION 0.2)
# вызов Crown
```

Не принимать целиком ни одну сторону: `--ours` теряет фикс апстрима, `--theirs` — вызов Crown. Если апстрим переписал место так, что вызову больше некуда встать, перенести его в ближайшее равноценное место и описать это в PR.

Удобнее видеть общую базу: `git checkout --conflict=diff3 -- <файл>` добавляет блок `|||||||` с исходной версией.

### Ничего из перечисленного

Остальные конфликты — в коде, который мы не трогали намеренно. Как правило, верна версия апстрима (`git checkout --theirs -- <файл>`), но сначала проверить `git log origin/dev --not upstream/dev -- <файл>`: если там есть наши коммиты, разрешать руками и сохранить их смысл.

## Проверки после merge

1. **Патчи sing-box.** Посмотреть, обновил ли апстрим sing-box:

   ```bash
   git diff origin/dev HEAD -- core/go.mod | grep -E 'sing-box|sagernet/sing '
   ```

   Наши патчи лежат в `core-patches/sing-box/` и накладываются `core-patches/apply.sh` при `script/build_go.sh` (CrownDesktop#5). Сборка ядра (шаг 2) падает, если патч не встал. Если версия sing-box (`require` или `replace` на `throneproj/sing-box`) изменилась — перечитать каждый патч: апстрим мог уже исправить то же самое (тогда патч удалить) или изменить код рядом (тогда обновить патч).

2. **Ядро.** Сборка генерирует `core/gen/*.pb.go`; без них `go test` в `core/` падает с `package ThroneCore/gen is not in std`. Нужны `protoc` и плагины версий из CI (`.github/workflows/`).

   ```bash
   DEST="$PWD/deployment/<os>-amd64" GOOS=<os> GOARCH=amd64 ./script/build_go.sh
   cd core && go vet ./... && go test ./...
   ```

3. **GUI.** Полная сборка `cmake -GNinja .. && ninja`, как в CI. CI в PR собирает все три ОС — дождаться зелёных проверок.

4. **Закреплённые загрузки.** Загрузки из таблицы ниже закреплены по SHA-256 и проверяются `script/verify_sha256.sh` до использования (Inno Setup — своим `sha256sum -c` в `crown-build.yml`). Несовпадение валит сборку с ошибкой `SHA-256 mismatch for <файл>: expected …, got …`. Шаг 4 «Как сливать» возвращает наш `.github/`, поэтому новые версии апстрима сами не приходят: переносить их руками, вместе с хешами. Где лежат хеши:

   | Что | Где | Ссылка |
   |---|---|---|
   | Qt для Windows и Linux | `QT_WINDOWS_*`, `QT_LINUX_*` в `.github/workflows/crown-build.yml` | релиз `Qt_<версия>` в `throneproj/buildqt` |
   | OpenSSL для Windows | `OPENSSL_WINDOWS_*` там же | `throneproj/env_windows_legacy`, тег `latest`: других релизов нет, закрепляет только хеш |
   | `srslist.h` | `SRSLIST_*` там же | коммит ветки `rule-set` в `throneproj/routeprofiles` |
   | `protoc` | `case` в `.github/actions/core-toolchain/action.yml` | `PROTOC_VERSION` в `crown-build.yml` |
   | `cronet-go` для ядра Linux | `CRONET_GO_REF` в `crown-build.yml`, то же значение, что в `.github/workflows/build.yml` апстрима | коммит `throneproj/cronet-go`; хеша нет, закрепляет SHA коммита |
   | Qt для macOS | `jurplel/install-qt-action` по SHA коммита, `aqtversion` и `py7zrversion` — точные версии | хеши архивов Qt проверяет aqtinstall; зависимости aqtinstall с PyPI не закреплены |

   Не закреплены только наборы правил, которые `script/fetch_rulesets.sh` кладёт в сборку (`rule-sets/`): их ветки обновляются каждый день с перезаписью истории. Это те же ссылки из закреплённого `srslist.h`, по которым приложение скачивает наборы само; ядро берёт копию из сборки, только пока не скачало свою.

   Когда апстрим поменял версию (`QT_VERSION` и URL Qt, `PROTOC_VERSION`) или нужен свежий `srslist.h`, скачать новый файл и взять хеш. У ассетов релизов GitHub он есть в `digest`; сверить его со своим `sha256sum`:

   ```bash
   gh release view Qt_<версия> -R throneproj/buildqt --json assets -q '.assets[]|.name+" "+.digest'
   gh api repos/throneproj/routeprofiles/commits/rule-set -q .sha   # коммит для SRSLIST_URL
   curl -fLo f '<URL>' && sha256sum f
   ```

   Ссылку и хеш менять одним коммитом. Если `throneproj/env_windows_legacy` перезалил OpenSSL под `latest`, сборка Windows упадёт на проверке: сравнить новый архив со старым и только потом обновить хеш.

## Запись в `CROWN_CHANGELOG.md`

В раздел `#### Unreleased` добавить строку (без неё проверка «Release plan» в CI не пропустит PR):

```
* Обновлено до Throne <версия>
```

`<версия>` — из шага 2 «Как сливать».

## PR

- Создавать с явным репозиторием: `gh pr create -R FolkiDevv/CrownDesktop --base dev`.
- Заголовок: `Синхронизация с Throne <версия>`.
- В теле: диапазон `origin/dev..upstream/dev` (сколько коммитов), список конфликтов и как каждый разрешён, обновился ли sing-box и что стало с патчами.
