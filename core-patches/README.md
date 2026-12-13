# Патчи ядра

Изменения sing-box, с которыми Crown собирает ядро, пока upstream их не принял. Ядро `core/` общее для десктопа и Crown Android, поэтому патчи живут здесь и накладываются при каждой сборке ядра.

## Какие патчи

`sing-box/*.patch` накладываются на ту версию `throneproj/sing-box`, на которую `core/go.mod` заменяет sing-box:

```
replace github.com/sagernet/sing-box => github.com/throneproj/sing-box <версия>
```

| Патч | Зачем | Upstream |
|---|---|---|
| `sing-box/0001-autoselector-failover.patch` | Автовыбор после провала выбранного сервера переходит только на сервер, ответивший после этого, а не по цепочке мёртвых (FolkiDevv/Crown#110) | ещё не предложен |
| `sing-box/0002-autoselector-connectivity-timeout.patch` | Прямая проверка сети (`connectivity_url`) ждёт не меньше 5 с, даже когда срок проверки серверов (`timeout`) короче: короткий срок не превращает медленную, но рабочую сеть в «сеть упала» (FolkiDevv/Crown#124) | ещё не предложен |
| `sing-box/0003-autoselector-restore-selected.patch` | Опция `restore_selected: false`: холодный старт автовыбора (без `warm`) не берёт последний выбор из cache file, первым выбирается участник по порядку сборки. Нужна после смены сети: сохранённый тег позиционный и после смены порядка указывает на случайный сервер (FolkiDevv/Crown#126) | ещё не предложен |
| `sing-box/0004-ruleset-optional-remote.patch` | Опция удалённого набора правил `optional: true`: если копии в cache file нет и первая загрузка не удалась, ядро стартует с пустым набором (он ничего не совпадает), а не падает целиком; набор перезагружается через минуту, дальше реже, до 30 минут, и начинает действовать без переподключения. Ядро Crown ставит её только наборам **Сервисов маршрутизации** (ADR 0012, FolkiDevv/CrownDesktop#191) | ещё не предложен |

Патчи перенесены из `core-patches/sing-box/` репозитория FolkiDevv/Crown (коммит `b534933`) побайтно. С тех пор здесь изменился `0001`: на Windows проверка отказа учитывает и мгновенные отказы (#13). Пока Crown Android собирает ядро из Throne со своей копией патчей (до FolkiDevv/Crown#146), изменение патча делается в обоих репозиториях.

## Как накладываются

`apply.sh` (нужен Go в `PATH`, запускать из любого каталога):

1. Читает версию `throneproj/sing-box` из `replace` в `core/go.mod` и скачивает её через `go mod download`.
2. Копирует её в `core/.sing-box` и накладывает `sing-box/*.patch` по порядку имён через `git apply`.
3. Пишет `core/go.work` с `replace github.com/sagernet/sing-box => ./.sing-box`. Replace из `go.work` сильнее replace из `go.mod`, поэтому любая команда `go` в `core/` — `build`, `test`, `vet`, `run`, `gomobile bind` — берёт патченую копию.

`core/go.mod` скрипт не меняет. `core/.sing-box`, `core/go.work` и `core/go.work.sum` генерируются и лежат в `.gitignore`.

Скрипт идемпотентен: если версия из `go.mod`, патчи и сам скрипт не менялись, повторный запуск ничего не делает. Иначе копия собирается заново.

Если патч не накладывается, скрипт падает с ошибкой, где названы патч и версия sing-box:

```
::error::core patch does not apply to github.com/throneproj/sing-box@v…: core-patches/sing-box/0003-autoselector-restore-selected.patch
```

`go.work` при этом не остаётся. Без него ядро собирается на непатченом sing-box, и тесты `core/crown` падают с подсказкой запустить `apply.sh`.

Скрипт вызывают все сборки ядра:

- `script/build_go.sh` — десктоп. Legacy-сборки идут с `-modfile`, а он не работает вместе с `go.work`. Поэтому для них временный `go.mod` сам заменяет sing-box на патченую копию.
- `script/build_android.sh` — Android AAR. `gomobile bind` берёт replace из `go list -m all`, где виден `go.work`.
- `script/gen_schema.sh` — JSON-схема sing-box для редакторов: в ней есть опции из патчей.

Для `go test` и `go vet` вручную сначала запусти скрипт:

```sh
bash core-patches/apply.sh
cd core && go vet ./... && go test ./...
```

## Как добавить патч

1. Склонируй `throneproj/sing-box` и перейди на коммит из версии в `replace`: это последние 12 символов псевдоверсии, например `fc5cd6065fad`.
2. Наложи существующие патчи: `git am <CrownDesktop>/core-patches/sing-box/*.patch`.
3. Сделай изменение одним коммитом с тестом рядом с изменённым кодом. Сообщение коммита — на английском, в стиле sing-box.
4. `git format-patch -1 -o <CrownDesktop>/core-patches/sing-box/ --start-number <N>`, где `N` — следующий номер. Переименуй файл в `NNNN-<область>-<суть>.patch`.
5. Добавь строку в таблицу выше.
6. Если поведение видно снаружи sing-box (опция, выбор сервера), добавь тест в `core/crown`, который падает без патча. Пример — `core/crown/patches_test.go` для `restore_selected`.

`.gitattributes` хранит `*.patch` без преобразования концов строк (`-text`): на Windows с `core.autocrlf` иначе получился бы CRLF, и `git apply` не наложил бы патч.

## Как проверить после обновления sing-box

Версия sing-box меняется вместе с `core/go.mod` при слиянии апстрима Throne.

1. `bash core-patches/apply.sh`. Если упал — патч нужно перенести на новую версию: в клоне `throneproj/sing-box` на новом коммите `git am -3` этого патча, разреши конфликт и пересоздай файл через `git format-patch`. Остальные патчи после него накладывай так же, по порядку.
2. В `core/`: `go vet ./...` и `go test ./...`. Тесты самих патчей запускаются в копии: `cd core/.sing-box && GOWORK=off go test ./protocol/group/` (без `GOWORK=off` Go найдёт `core/go.work`, где копии нет среди модулей). Известные падения на версии `fc5cd6065fad`: `TestPassiveSuspectLosesTheSelection` падает и без патчей (upstream).
3. Если upstream принял изменение и новая версия его уже содержит, удали патч, строку в таблице и тест в `core/crown`, если он проверяет только наличие патча.
