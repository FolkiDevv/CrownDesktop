# Тестовая сборка Простого интерфейса

Для [#300](https://github.com/FolkiDevv/CrownDesktop/issues/300) и [#309](https://github.com/FolkiDevv/CrownDesktop/issues/309). Сборка собирает три программы в отдельную папку: координатор Go `Crown` (по умолчанию `core/cmd/crown-library` в `script/build_simple.sh`), окно `CrownUI` на Rust и Slint (`desktop/ui`) и штатное ядро `ThroneCore` (`script/build_go.sh` с `core-patches/`). Это не выпуск. У архива нет версии, канала и файла версии, его имя не совпадает с именами выпуска из [договорённостей](../../agents/release.md). Сборка Qt, её workflows и `release.yml` не меняются. Значения телеметрии в ядро не попадают.

## Локально

```sh
script/build_simple.sh <папка> [windows-x64|linux-x64|macos-arm64]
```

По умолчанию цель берётся по хосту. `CrownUI` собирается только на своей ОС. Папка должна быть новой или пустой либо уже созданной этим скриптом (в ней лежит `.crown-simple-out`). Другую папку скрипт не очищает. Папку, внутри которой лежит репозиторий, он не принимает.

| Шаг | Что делает |
|---|---|
| ядро | `CROWN_SIMPLE_CORE=<папка>` берёт готовый `ThroneCore` и `libcronet`. Без неё ядро собирает `script/build_go.sh` в `<папка>/core` |
| координатор | Если указан `CROWN_SIMPLE_COORDINATOR=<файл>`, скрипт берёт готовый `Crown` и игнорирует `CROWN_SIMPLE_LIBRARY`. Иначе он вызывает `script/simple/build_coordinator.sh`. Чистый Go (`CGO_ENABLED=0`), поэтому собирается для любой цели |
| CrownUI | `cargo build --release --locked` из `desktop/ui`. Только там действуют `rust-toolchain.toml` (Rust 1.101.0) и `.cargo/config.toml` со статическим CRT Windows. Версия Rust сверяется |
| поставка | `stage/Crown/` (Windows, Linux) или `stage/Crown.app` (macOS) с тремя программами, `LICENSE`, `licenses/rust-crates.txt` (`cargo tree`), `licenses/go-modules.txt` (`go version -m`) и `crown-simple-test.txt` (цель, коммит, версии Go и Rust) |
| macOS | `Info.plist` с идентификатором `dev.folki.crown.simple-test`, отдельным от `dev.folki.crown`, значок из `res/crown/Crown.icns`, подпись ad hoc |
| архив | `Crown-simple-test-<цель>.zip`: на Linux через `zip`, на macOS через `ditto`. На Windows только папка, установщик не собирается |
| проверка | `script/simple/validate.sh` для папки и архива, затем `SHA256SUMS` |

`CROWN_SIMPLE_LIBRARY=1` выбирает координатор библиотеки (`core/cmd/crown-library`), а `CROWN_SIMPLE_LIBRARY=0` — координатор прежнего стенда (`core/cmd/crown-simple`). По умолчанию `script/build_simple.sh` передаёт `1`, а при прямом вызове `script/simple/build_coordinator.sh` использует `0`.

Ранее на этой машине сборка Windows x64 с нуля заняла 1 мин 45 с. Ядро собирал `build_go.sh`, `CrownUI` — Cargo без кэша.

## Проверка поставки

`script/simple/validate.sh <цель> <папка|zip>` не запускает программы. Она проверяет:

- `Crown`, `CrownUI` и `ThroneCore` на месте, не пустые, собраны для цели (первые байты PE, ELF или Mach-O arm64). На Linux и macOS у них есть бит исполнения;
- на Windows `Crown.exe` и `CrownUI.exe` не импортируют `VCRUNTIME140`, `MSVCP140` и `api-ms-win-crt-*`, а рядом лежит `libcronet.dll`;
- в поставке нет файлов Qt, папок `config/` и `update/`, баз, `crown.json` и журналов;
- лицензии и сведения о сборке на месте, у каждого крейта Rust указана лицензия;
- в архиве одна корневая папка, без путей с `..`;
- на macOS `Info.plist` с `CFBundleExecutable=Crown`, идентификатором теста и `APPL`, значок и `codesign --verify --deep --strict`.

Состав поставки совпадает с тем, что требует `ValidateSimpleArchive` в `core/crown/update`.

`script/simple/test.sh` проверяет эти правила на синтетических поставках трёх целей и защиту папки вывода. `script/simple/check_ui.sh` проверяет `desktop/ui`: версию Rust, схему и примеры протокола, `cargo fmt --check`, `clippy -D warnings` и `cargo test --locked`. Тесты сверяют типы, которые `build.rs` генерирует из схемы, с примерами.

## Копия профиля Qt при первом запуске

Проверяйте только на совместимом синтетическом профиле в ВМ. Закройте Qt, запретите Crown и CrownUI доступ к сети и не задавайте режим стенда `CROWN_LIBRARY_TEST_VM=1`.

Пока у Simple нет библиотеки, выполните `Crown --qt-copy <абсолютный путь к папке config>`. Путь с пробелами заключите в кавычки. Не подставляйте ссылки вместо пути, папок или файлов. Crown не ищет профиль автоматически. До запроса согласия он читает указанный профиль и проверяет совместимость без записи в Qt.

- «Выйти» закрывает мастер без создания библиотеки. Для повторной попытки выполните ту же команду.
- «Создать копию» открывает Simple с отдельной библиотекой `qt-copy.sqlite`. Закройте Simple и запустите `Crown` без аргументов. Он откроет копию без повторного чтения профиля Qt.

Для возврата закройте Simple и запустите Qt с исходным профилем. Изменения в копии не переносятся обратно в Qt. Эта проверка не подтверждает работу подключения или полноту переноса данных.

## Конфигурация CI

В `ci.yml` вызов `simple-checks.yml` предусмотрен после успешной сборки. Ниже описаны настройки задач. Запуск этой конфигурации в GitHub Actions не подтверждён.

- **sources** (Ubuntu 24.04): `check_ui.sh`, `test.sh`, `shellcheck` скриптов сборки;
- **coordinator** на Linux собирает `crown-library` как `Crown` для Windows x64, Linux x64 и macOS arm64 (`CROWN_SIMPLE_LIBRARY=1`). Артефакт `simple-coordinator` содержит эти три сборки для тестовых пакетов. Для `crown-simple` предусмотрена только проверка компиляции во временной папке (`CROWN_SIMPLE_LIBRARY=0`).
- **bundle** Windows x64 (windows-2022) и Linux x64 (ubuntu-22.04): ядро из артефакта `core-<цель>` того же запуска `crown-build.yml`, `CrownUI` из исходников, `build_simple.sh` и проверка. В Windows отдельный шаг проверяет и собирает [тестовый установщик](windows-test-installer.md).
- **bundle-macos** (macos-26): только для PR в `main` и ручного запуска, как сборка Qt для macOS. Ядро берётся из кэша `crown-build.yml` без телеметрии, если он есть, иначе собирается `build_go.sh`.

Для артефактов `Crown-simple-test-<цель>` задан срок хранения три дня. Проверку установщика запускать из PowerShell только на чистой одноразовой ВМ Windows без повышения прав с `CROWN_LIBRARY_TEST_VM=1`. На Linux к папке приложен zip, потому что артефакт теряет биты исполнения. Секреты для PR из форков не требуются. Новые пути (`desktop/`, `script/build_simple.sh`, `script/simple/`) учтены в `script/changelog_check.sh`.

## Не сделано

- Результаты проверки тестового установщика Windows приведены [отдельно](windows-test-installer.md#результат-проверки-в-windows-11). Обновление через штатный апдейтер и возврат после ручной отмены в эту проверку не входили.
- Подписи Developer ID и нотаризации нет, только ad hoc. Символы отладки не сохраняются: `CrownUI` собирается со `strip = "symbols"`, Go с `-s -w`.
- `Crown.exe` собран как консольная программа. Сборка без консоли (`-H windowsgui`) требует проверки в ВМ: координатор передаёт свой stderr окну.
- Переводы `CrownUI` встроены в код и не проверяются отдельно. Лицензии перечислены списком, тексты лицензий зависимостей не собираются.
- В `ci_needs_build.sh` правила не менялись: изменения `desktop/` и `script/simple/` уже требуют сборки.
