# Выпуск релизов

Релизы CrownDesktop устроены как в [Crown для Android](https://github.com/FolkiDevv/Crown): фичи вливаются в `dev`, релиз — это PR `dev → main`. Каждый push в `main` запускает `.github/workflows/release.yml`, который собирает приложение и публикует релиз на GitHub.

## Версия и канал

Источник версии — `crown.properties` в корне:

```properties
VERSION_NAME=1.0.0
RELEASE=preview
```

- `VERSION_NAME` — `MAJOR.MINOR.PATCH`, своя линия CrownDesktop. С версиями Throne и Crown Android не связана.
- `RELEASE=preview` — merge в `main` публикует пре-релиз `v<VERSION_NAME>-pre.<N>`. `N` на единицу больше последнего опубликованного preview этой версии, его считает `script/release_plan.sh` по тегам на origin. Менять файл для следующего preview не нужно.
- `RELEASE=stable` — merge в `main` публикует релиз `v<VERSION_NAME>` с отметкой Latest. Если такой релиз уже есть, `release.yml` ничего не публикует.

Версия попадает в приложение без `v`: `1.0.0-pre.3` или `1.0.0`. `crown-build.yml` передаёт её в CMake через `INPUT_VERSION` (→ `NKR_VERSION`), а `script/build_windows_installer.sh` — в версию инсталлятора.

## Что публикуется

Три файла и `SHA256SUMS` с их SHA-256:

| Платформа | Файл | Внутри |
|---|---|---|
| Windows x64 | `Crown-Setup-<ver>-windows-x64.exe` | инсталлятор Inno Setup (`script/windows_installer.iss`) |
| Linux x64 | `Crown-<ver>-linux-x64.zip` | папка `Crown/`: `Crown`, `ThroneCore`, `updater` и Qt в `usr/` |
| macOS arm64 | `Crown-<ver>-macos-arm64.zip` | `Crown.app` с ad-hoc подписью, без подписи Apple |

`<ver>` — тег без `v`. **Имена файлов — контракт:** по ним апдейтер (#9) находит свой файл. Менять их можно только вместе с апдейтером.

Отладочные символы (`Crown.pdb`, `Crown.debug`, `Crown.dSYM`) в файлы не попадают.

**preview** публикует:

- пре-релиз `v<ver>-pre.N` с тремя файлами и `SHA256SUMS`;
- скользящий пре-релиз `preview`. Его пересоздают при каждом preview с теми же файлами, но под именами без версии: `Crown-Setup-windows-x64.exe`, `Crown-linux-x64.zip`, `Crown-macos-arm64.zip` и свой `SHA256SUMS`. Ссылки вида `https://github.com/FolkiDevv/CrownDesktop/releases/download/preview/Crown-Setup-windows-x64.exe` всегда ведут на последний preview. Тег `preview` — не версия: `release_plan.sh` его не учитывает, апдейтер должен пропускать его так же.

После этого из пре-релизов `v*-pre.*` остаются три самых новых. Более старые удаляются вместе с тегами.

**stable** публикует релиз `v<ver>` с отметкой Latest. Пре-релизы и `preview` не трогает.

**Заметки** собирает `script/release_notes.sh` из `CROWN_CHANGELOG.md`:

- stable берёт раздел `#### <ver>`;
- preview берёт раздел `#### Unreleased`, то есть всё, что войдёт в следующий stable;
- если нужного раздела нет, заметки перечисляют коммиты с предупреждением в логе.

Ниже изменений в заметках идут таблица файлов и инструкции по установке. Там, в частности, описано снятие карантина на macOS (`xattr -dr com.apple.quarantine /Applications/Crown.app`) и обход SmartScreen на Windows.

## Как устроен `release.yml`

1. **Release plan.** `script/release_plan.sh` определяет версию, канал и тег. Если stable с этим тегом уже вышел, остальные job пропускаются.
2. **Build.** Вызывает `crown-build.yml` с версией релиза. Это те же job, что в проверках PR (`ci.yml`): Go-проверки ядра, сборка трёх платформ и упаковка `script/pack_release.sh`.
3. **Assemble the release.** Проверяет, что собраны ровно три файла. Затем считает `SHA256SUMS`, пишет заметки и кладёт всё в артефакт `release-<tag>` на 30 дней.
4. **Publish.** Работает только на `main`, в environment `release`, с `contents: write`. Публикует релиз через `script/release_publish.sh`.

**Пробный прогон.** Actions → Release → Run workflow:

- на любой ветке, кроме `main`;
- или на `main` с флажком `dry-run`.

Пробный прогон выполняет шаги 1–3 и ничего не публикует. Результат лежит в артефакте `release-<tag>`: `dist/` с файлами и `SHA256SUMS`, `notes.md` с заметками.

`script/release_publish.sh` с `RELEASE_DRAFT=true` создаёт черновики вместо релизов и ничего не удаляет. Так скрипт проверяется на настоящем репозитории без публикации. Черновики потом удаляют вручную: `gh release delete <tag> --yes`.

## Выпуск preview

1. Влить апстрим, если пора: `docs/agents/upstream-sync.md`.
2. Убедиться, что CI на `dev` зелёный.
3. Открыть PR `dev → main` с заголовком «Выпуск v1.0.0-pre.N: <главное>». В теле — что войдёт: пункты «Unreleased» из `CROWN_CHANGELOG.md` со ссылками на PR. Job «Release plan» в `ci.yml` покажет тег, который опубликует merge. Если тег опубликовать нельзя, job упадёт.
4. Влить **merge-коммитом**, не squash: история `main` должна содержать коммиты `dev`, иначе следующий PR `dev → main` будет с конфликтами.
5. Дождаться `release.yml` на `main` (~25 мин) и проверить релиз и `preview`.

`crown.properties` для preview не меняется.

## Выпуск stable

1. В PR в `dev`:
   - `RELEASE=stable` в `crown.properties`;
   - в `CROWN_CHANGELOG.md` перенести пункты из «Unreleased» в новый раздел `#### <VERSION_NAME>` под ним. Заголовок `#### Unreleased` остаётся пустым сверху.

   Метка `no-changelog` не нужна: проверка changelog смотрит только файлы приложения.
2. PR `dev → main` «Выпуск v1.0.0: …», merge-коммитом. Если раздела `#### <VERSION_NAME>` нет, «Release plan» предупредит.
3. Сразу после выпуска — PR в `dev`: поднять `VERSION_NAME` (например, `1.1.0`) и вернуть `RELEASE=preview`. Пока этого нет, «Release plan» в PR `dev → main` будет падать: `v1.0.0` уже выпущен.

## Hotfix

Ветка `hotfix/<что>` от `main`, PR в `main`. Он тоже проходит «Release plan» и после merge выпускает релиз по `crown.properties`. После этого влить `main` обратно в `dev` merge-коммитом, чтобы исправление и тег попали в историю `dev`.

## Если публикация упала

- **Упала сборка или Assemble.** Ничего не опубликовано. Исправить причину и перезапустить: `gh run rerun <id> --failed`. Если macOS-раннер не выделился, хватит перезапуска.
- **Publish упал на середине.** Например, релиз `v…-pre.N` создан, а `preview` — нет. Варианты:
  - удалить созданное (`gh release delete <tag> --cleanup-tag --yes`) и перезапустить упавший job;
  - доделать оставшиеся шаги `release_publish.sh` вручную.

  Повторный запуск при уже существующем теге падает на `gh release create`.
- **Номер preview пропущен.** Это не ошибка: апдейтер сравнивает номера, а не ищет следующий подряд.

## Настройки репозитория (делает человек)

Токен агента не может менять настройки репозитория, поэтому их делает владелец. Один раз:

1. **Ветка `main`** уже есть на origin: старый коммит `b9e5cc58`, предок `dev`. Первый PR `dev → main` её догонит. Создавать заново не нужно.
2. **Защита `main`.** Settings → Rules → Rulesets → New branch ruleset:
   - Name: `main`, Enforcement: Active;
   - Target branches: `main`;
   - правила:
     - Restrict deletions;
     - Block force pushes;
     - Require a pull request before merging (Allowed merge methods: Merge);
     - Require status checks to pass:
       - `Build / Core: go vet, go test`;
       - `Build / Core windows-amd64`, `Build / Core linux-amd64`;
       - `Build / App windows-x64`, `Build / App linux-x64`, `Build / App macos-arm64`;
       - `Release plan`;
     - Require branches to be up to date — **выключить**, иначе каждый PR `dev → main` придётся догонять.
   - Bypass list — пусто.
3. **Защита `dev`.** Такой же ruleset для `dev`:
   - Restrict deletions;
   - Block force pushes;
   - Require a pull request (Allowed merge methods: Squash, Merge — merge нужен для синхронизации с апстримом и обратного merge hotfix);
   - те же обязательные проверки.
4. **Environment `release`.** Settings → Environments → New environment `release`. Deployment branches and tags: Selected branches → `main`. Секретов пока нет — пригодится для подписи.

   Если environment не создать заранее, GitHub создаст его при первом запуске Publish, но без ограничения веток.
5. **Права Actions.** Settings → Actions → General → Workflow permissions: оставить «Read repository contents». Нужное право job Publish запрашивает сам (`permissions: contents: write`).
