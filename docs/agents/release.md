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

Три файла, `SHA256SUMS` с их SHA-256 и файл версии `crown-update.json`:

| Платформа | Файл | Внутри |
|---|---|---|
| Windows x64 | `Crown-Setup-windows-x64.exe` | инсталлятор Inno Setup (`script/windows_installer.iss`) |
| Linux x64 | `Crown-linux-x64.zip` | папка `Crown/`: `Crown`, `ThroneCore` и Qt в `usr/` |
| macOS arm64 | `Crown-macos-arm64.zip` | `Crown.app` с ad-hoc подписью, без подписи Apple |

**Имена файлов без версии и не меняются — это контракт.** На них держатся постоянные ссылки и апдейтер (#9). Менять имена можно только вместе с апдейтером и этим разделом.

Версия есть в теге и названии релиза, в самом приложении (`NKR_VERSION`) и в свойствах инсталлятора Windows (версия файла и `DisplayVersion` в «Программах и компонентах»).

Отладочные символы (`Crown.pdb`, `Crown.debug`, `Crown.dSYM`) в файлы не попадают: «Символы падений» ниже.

### Файл версии

`crown-update.json` читает апдейтер (#110, ADR 0011). Его пишет `script/release_version_file.py`:

```json
{
  "format": 1,
  "version": "1.0.0-pre.2",
  "tag": "v1.0.0-pre.2",
  "channel": "preview",
  "notes": "<заметки релиза, как в его описании>",
  "files": [
    {"name": "Crown-Setup-windows-x64.exe", "sha256": "<64 hex>", "size": 123456}
  ]
}
```

В `files` все три файла. **Имя файла и его поля — контракт для апдейтера.** Новые поля можно добавлять в формате 1. Изменение, которое старые клиенты прочли бы неверно, требует нового `format`, и клиенты со старым форматом сами больше не обновятся.

`SHA256SUMS` остаётся для людей и для клиентов до #110 (1.0.0-pre.1): они читают GitHub API и без `SHA256SUMS` обновление не найдут.

### Постоянные ссылки

| Канал | Ссылка |
|---|---|
| stable (последний релиз с отметкой Latest) | `https://github.com/FolkiDevv/CrownDesktop/releases/latest/download/<файл>` |
| preview (последний preview) | `https://github.com/FolkiDevv/CrownDesktop/releases/download/preview/<файл>` |

Например:

- `https://github.com/FolkiDevv/CrownDesktop/releases/latest/download/Crown-Setup-windows-x64.exe`
- `https://github.com/FolkiDevv/CrownDesktop/releases/download/preview/Crown-linux-x64.zip`
- `https://github.com/FolkiDevv/CrownDesktop/releases/download/preview/SHA256SUMS`
- `https://github.com/FolkiDevv/CrownDesktop/releases/download/preview/crown-update.json`

Ссылки `latest` заработают после первого stable. До этого GitHub отвечает 404: пре-релизы не бывают Latest.

Конкретная версия: `https://github.com/FolkiDevv/CrownDesktop/releases/download/<tag>/<файл>`.

**preview** публикует:

- пре-релиз `v<ver>-pre.N` с тремя файлами, `SHA256SUMS` и `crown-update.json`;
- скользящий пре-релиз `preview` с теми же файлами. Его пересоздают при каждом preview. Тег `preview` — не версия: `release_plan.sh` его не учитывает, апдейтер должен пропускать его так же.

После этого из пре-релизов `v*-pre.*` остаются три самых новых. Более старые удаляются вместе с тегами.

**stable** публикует релиз `v<ver>` с отметкой Latest. Пре-релизы и `preview` не трогает.

**Заметки** собирает `script/release_notes.sh` из `CROWN_CHANGELOG.md`:

- stable берёт раздел `#### <ver>`;
- preview берёт раздел `#### Unreleased`, то есть всё, что войдёт в следующий stable;
- если нужного раздела нет, заметки перечисляют коммиты с предупреждением в логе.

Ниже изменений в заметках идут таблица файлов и инструкции по установке. Там, в частности, описано снятие карантина на macOS (`xattr -dr com.apple.quarantine /Applications/Crown.app`) и обход SmartScreen на Windows.

## Как Crown находит обновление

Апдейтер (#9) ищет обновление через ядро: `core/crown/update`, метод `CrownCheckUpdate`. Клиентская часть — `src/crown/update`.

- **Где.** Ядро читает файл версии по постоянным ссылкам каналов (#110, ADR 0011): `releases/latest/download/crown-update.json` (stable) и, если включены предварительные версии, `releases/download/preview/crown-update.json`. Это скачивания с github.com, а не API, поэтому лимита на адрес нет. Запросы идут так же, как трафик приложений, и никогда напрямую в обход VPN. 404 значит, что в канале нет релиза: до первого stable и несколько секунд, пока пересоздаётся `preview`.
- **Какие файлы версии.** Ядро проверяет формат, версию, согласие тега и канала с версией и со ссылкой (preview по ссылке stable отвергается), SHA-256 и размер каждого файла. Файл версии с ошибкой — ошибка проверки, обновление не предлагается.
- **Какая версия.** Предлагается самая новая версия канала, если она новее запущенной. Предыдущий номер не важен. Понижения версии не бывает. `1.0.0` новее любой `1.0.0-pre.N`.
- **Канал.** Stable всегда. Preview — если включён переключатель «Предварительные версии» (`allow_beta_update` Throne). Пока пользователь его не трогал, он включён в preview-сборке и выключен в stable.
- **Файлы.** Файл платформы скачивается из релиза этой версии по адресу `releases/download/<tag>/<файл>`, который строит ядро. SHA-256 и размер берутся из файла версии. Если файла платформы в нём нет, релиз пропускается. Скачанный файл сверяется с SHA-256 до запуска.
- **Установка.**
  - Windows: инсталлятор запускается с `/VERYSILENT /SUPPRESSMSGBOXES /NORESTART` без повышения прав и сам просит UAC. Он закрывает Crown и запускает его снова.
  - Linux и macOS: проверенный архив ставится поверх установки без участия пользователя, затем Crown перезапускается (#80, ADR 0006). На Linux заменяются файлы из папки `Crown/` архива в папке исполняемого файла `Crown`, папки `config/` и `update/` установки не трогаются. На macOS `Crown.app` заменяется целиком, чтобы не сломать ad-hoc подпись. Ставит архив копия `ThroneCore` без прав (`--crown-update-install`, `core/crown/update/install.go`): она ещё раз сверяет SHA-256 и откатывает замену при ошибке. Если у пользователя нет права на запись в установку, архив, как раньше, кладётся в «Загрузки». Если установку прервали на полпути (выключение, OOM), при следующем запуске та же копия с `--crown-update-recover` (`core/crown/update/recover.go`, #121) возвращает старые файлы и Crown перезапускается; если все файлы обновления уже стояли на месте, убирается только папка шага.
- **Заметки.** Показываются заметки из файла версии до раздела «Установка».

SHA-256 из файла версии защищает от битой или подменённой при скачивании копии. От релиза, опубликованного с правами на запись в репозиторий, он не защищает: для этого нужна подпись релизов.

**Проверка без публикации.** Сборка с `-DCROWN_UPDATE_TEST_SOURCE=ON` читает релизы из `CROWN_UPDATE_SOURCE`. Это локальный сервер `http://127.0.0.1:<порт>` с путями как у GitHub:
- `/latest/download/crown-update.json` и `/download/preview/crown-update.json` — файлы версии каналов;
- `/download/<tag>/<файл>` — файлы релиза.

Другие адреса ядро не принимает. Тестовые релизы в репозиторий не публикуются.

## Как устроен `release.yml`

1. **Release plan.** `script/release_plan.sh` определяет версию, канал и тег. Если stable с этим тегом уже вышел, остальные job пропускаются.
2. **Telemetry build values.** Только на `main`, в environment `release` (`deployment: false`: без записи о деплое). Читает переменные телеметрии этого окружения (п. 4 «Настроек репозитория») и отдаёт их в Build как свои outputs: переменные окружения видит только job, который на него ссылается, а job с вызовом `crown-build.yml` сослаться на окружение не может. Если релиз публикуется, а `CROWN_TELEMETRY_URL` пуст, job падает с `::error::` до сборки: релиз без телеметрии не уйдёт молча.
3. **Build.** Вызывает `crown-build.yml` с версией релиза и значениями телеметрии. Это те же job, что в проверках PR (`ci.yml`): Go-проверки ядра, сборка трёх платформ и упаковка `script/pack_release.sh`.
4. **Assemble the release.** Проверяет, что собраны ровно три файла. Затем считает `SHA256SUMS`, пишет заметки и файл версии и кладёт всё в артефакт `release-<tag>` на 30 дней.
5. **Publish.** Работает только на `main`, в environment `release`, с `contents: write`. Публикует релиз через `script/release_publish.sh`. Скрипт сначала сверяет `SHA256SUMS` и файл версии с файлами.
6. **Crash symbols** (рядом с Assemble) и **Upload crash symbols** (после Publish). Делают индексы символов и отправляют их на бэкенд телеметрии. Публикация их не ждёт, см. «Символы падений».

Пропущенный job пропускает все job после него по цепочке `needs`, если их `if` не говорит иначе. Поэтому у Build и Assemble в `if` стоят `!cancelled()` и явные проверки `needs.<job>.result`: вне `main` Telemetry build values пропускается, а сборка идёт.

**Пробный прогон.** Actions → Release → Run workflow:

- на любой ветке, кроме `main`;
- или на `main` с флажком `dry-run`.

Пробный прогон выполняет шаги 1–4 и ничего не публикует. Результат лежит в артефакте `release-<tag>`: `dist/` с файлами, `SHA256SUMS` и `crown-update.json`, `notes.md` с заметками. На ветке, кроме `main`, окружение `release` недоступно: шаг 2 пропускается, и релиз собирается без телеметрии. На `main` с `dry-run` телеметрия есть, а пустой `CROWN_TELEMETRY_URL` даёт только предупреждение.

`script/release_publish.sh` с `RELEASE_DRAFT=true` создаёт черновики вместо релизов и ничего не удаляет. Так скрипт проверяется на настоящем репозитории без публикации. Черновики потом удаляют вручную: `gh release delete <tag> --yes`.

## Символы падений

Падение приходит на бэкенд телеметрии адресами (`Crown.exe+0x4d5e6f`). Функцию, файл и строку называет бэкенд по **индексу символов** бинаря: сжатому тексту на 2–6 МБ. Сами PDB, DWARF и dSYM на бэкенд не уходят, у него 128 МБ памяти.

**Чей индекс.** Индекс хранится под идентификатором точного бинаря, а не под версией: номера версий у Android те же, а ядро без изменений выходит в нескольких релизах.

| Бинарь | Идентификатор | Откуда его берёт падение |
|---|---|---|
| `Crown.exe` | GUID и age его PDB | запись падения, `build_id` кадров (`src/crown/telemetry/CrashRecord.cpp`) |
| `Crown`, Linux | GNU build-id | так же |
| `Crown`, macOS | LC_UUID | так же |
| `ThroneCore` | SHA-256 его Go build ID | `build_id` события (`core/crown/telemetry/crash`) |

**Как делается.** `script/make_symbols.sh` берёт из артефактов `app-*` готовые бинари и отладочные файлы той же сборки:

- клиент: Mozilla `dump_syms` читает PDB, `.debug` или dSYM, `tools/symindex` сверяет идентификатор с бинарём и пишет индекс;
- ядро: `tools/symindex` читает таблицу функций, которая есть в каждом бинаре Go и переживает `-s -w`.

Job «Crash symbols» делает то же в каждом PR (macOS — в PR в `main` и ночью). Он падает, если у бинаря нет индекса, индекс от другой сборки или без строк.

**Как загружается.** `script/upload_symbols.sh` в job «Upload crash symbols»: после Publish, в environment `telemetry`, на своём раннере без инструментов сборки. Шлёт индексы с каждым релизом: для уже известного бинаря бэкенд только добавляет версию. Ошибка делает прогон красным и попадает в его сводку, опубликованный релиз не трогает.

**Если загрузка упала.** Исправить причину и `gh run rerun <id> --failed`. Индексы лежат в артефакте `symbols` 1 день; позже сначала перезапустить «Crash symbols» (`gh run rerun --job <id>`): он работает из `app-*`, они живут 7 дней. Падения, пришедшие раньше индекса, бэкенд разберёт сам.

**Прочитать адрес вручную.** С индексом сборки:

```bash
cd tools/symindex
go run . id <Crown|ThroneCore>             # имя индекса бинаря
go run . lookup <index.gz> 0x4d5e6f        # функция (файл:строка)
```

Отладочные файлы целиком нужны только для дампа в отладчике. Они лежат в артефактах `app-*` релизного прогона 7 дней. Репозиторий публичный: артефакты может скачать любой вошедший в GitHub.

## Выпуск preview

1. Влить апстрим, если пора: `docs/agents/upstream-sync.md`.
2. Убедиться, что CI на `dev` зелёный. macOS он не собирает: смотреть последний ночной прогон «macOS» (`macos.yml`).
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
- **Publish упал на середине.** Например, релиз `v…-pre.N` создан, а `preview` — нет. Перезапустить только упавший job: `gh run rerun <id> --failed`.
  - Опубликованный релиз тега он не трогает и делает оставшиеся шаги.
  - Черновик тега, оставшийся от прерванной загрузки файлов, удаляет и создаёт релиз заново.

  Пока `preview` не пересоздан, его постоянные ссылки отвечают 404: между удалением и созданием проходят секунды, но падение в этот момент оставит их такими до перезапуска.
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
   - Require status checks to pass: только `Release plan`. Проверки `Build / …` не добавлять: PR без кода приложения пропускает сборку (`script/ci_needs_build.sh`), эти проверки не приходят, и PR завис бы. Что весь CI зелёный, проверяет Scored review перед одобрением.
4. **Environment `release`.** Settings → Environments → New environment `release`. Deployment branches and tags: Selected branches → `main`. Секретов пока нет — пригодится для подписи.

   Environment variables — сборочные значения телеметрии, как в Crown (#107). Это не секреты: адрес, хэши и публичные ключи попадают в каждый бинарник, а логи Actions показывают их открытым текстом.
   - `CROWN_TELEMETRY_URL` — адрес бэкенда. Пустой — релиз собирается без телеметрии, а публикация падает до сборки.
   - `CROWN_TELEMETRY_DOMAINS` — SHA-256 хэши своих хостов подписок через запятую, никогда не сами хосты: сборка на CI хост отклоняет. Хэш даёт `cd core && go run ./crown/telemetry/cmd/ldflags -hash host1 host2`.
   - `CROWN_TELEMETRY_KEYS` — до двух публичных ключей удалённых изменений, `kid:base64url` (32 байта Ed25519).

   Если environment не создать заранее, GitHub создаст его при первом запуске `release.yml` на `main`, но без ограничения веток и без переменных телеметрии.
5. **Environment `telemetry`.** Deployment branches and tags: Selected branches → `main`. Секрет `TELEMETRY_UPLOAD_TOKEN` — токен загрузки бэкенда телеметрии, тот же, что в Crown. Им пользуется только «Upload crash symbols»; без него релиз выйдет, а этот job упадёт.
6. **Права Actions.** Settings → Actions → General → Workflow permissions: оставить «Read repository contents». Нужное право job Publish запрашивает сам (`permissions: contents: write`).
