# Проверка перехода Crown Qt → Throne headless → Crown Qt

[Инструкция для пользователя](../../docs/design/migration/headless.md) · [Приёмка обновления](../../docs/design/migration/headless-integration.md) · [#304](https://github.com/FolkiDevv/CrownDesktop/issues/304)

25 декабря 2026 года, device-farm, чистая ВМ Debian 13 x86_64, обычный пользователь, Qt 6.12.1. Запуск из терминала, только локальный прокси. Проверены опубликованные архивы. Исходная ревизия проекта `4cf0cba` использовалась для сверки параметров, её здесь не собирали.

| Шаг | Что проверили | Результат |
|---|---|---|
| Crown 1.0.0-pre.7 | API на 19095, импорт одной HTTP-ссылки, прокси 19080, DNS 19533 | Профиль 1, маршрут Default, ответ `crown-304`. После выхода скопирован весь каталог |
| Throne 1.4.7 | Другой каталог, API на 19096, прокси 19090, DNS 19534. Сначала добавлен посторонний тестовый профиль, затем та же ссылка | У нужного профиля ID 2. Маршрут Default, ответ `crown-304`. В каталогах разные `api.key` с правами 0600, базы `crown.db` и `throne.db` |
| Возврат на Crown 1.0.0-pre.7 | Запуск на отдельной копии снимка с прежним портом API. Без импорта и повторной настройки портов | Восстановлены ID 1 и порт 19080, ответ `crown-304`. Сравнение файлов исходника и снимка до и после возврата не нашло различий |

Во всех трёх запусках `--check` сообщил о двух предупреждениях и ни одной ошибке. В ВМ нет доступного TUN и прав для Kill Switch. При работающем API получены `ok=true`, `api=listening`, успешные `status`, `routes`, `profiles`, `connect`, `disconnect` и `shutdown --yes`. Команда `proxy on` во всех случаях вернула 1 и `system_proxy_unsupported`. После остановки `--health` вернул 2.

Два контрольных случая в Throne 1.4.7 показывают, почему нужно проверять и процесс, и доступ к API.

| Условие | Наблюдение |
|---|---|
| Остановленный процесс, ключ остался. Запрос `--print-connection` без переопределения адреса | Код 0 и порт по умолчанию 9095, хотя экземпляр использовал 19096 |
| Повторный запуск с `--api-listen off` | `--health` вернул 0 и `api=off`, `--print-connection` вернул 2 |

## Как повторить

Только в чистой одноразовой Linux-ВМ. Не запускайте на хосте. Скопируйте [roundtrip.sh](roundtrip.sh) и [probe.py](probe.py) в пустую рабочую папку ВМ. Понадобятся Bash, Python 3, curl, unzip, tar и зависимости Qt. На тестовой Debian 13 дополнительно установили `unzip`, `libopengl0` и `libegl1`. В ту же папку загрузите три архива со страниц выпуска.

- [Crown v1.0.0-pre.7](https://github.com/FolkiDevv/CrownDesktop/releases/tag/v1.0.0-pre.7) — `Crown-linux-x64.zip`. У этой сборки `Crown --headless --version` печатает `Throne 1.0.0-pre.7`.
- [Throne 1.4.7](https://github.com/throneproj/Throne/releases/tag/1.4.7) — `Throne-1.4.7-linux-amd64.zip`.
- [Throne-api v0.4.0](https://github.com/throneproj/Throne-api/releases/tag/v0.4.0) — `thronectl-v0.4.0-linux-amd64.tar.gz`. Для обоих клиентов взят этот релиз, в ZIP Throne лежит другая сборка утилиты.

Выполните из рабочей папки от обычного пользователя. При несовпадении SHA-256 прервите проверку.

```bash
set -e
umask 077
sha256sum -c <<'END'
ca920cce1a84d9169998045ccbf8dcea7835e3488a2fe94cff98e321b8ed9924  Crown-linux-x64.zip
d249827be0b4636e80bd34a063d51c74fc1f71b775328893f957d473f034e442  Throne-1.4.7-linux-amd64.zip
3abe76f9c2499b4bc0a6e91ffedb2d01eb68e6317674bc7cedde1de60480553c  thronectl-v0.4.0-linux-amd64.tar.gz
END
unzip -q Crown-linux-x64.zip -d crown
unzip -q Throne-1.4.7-linux-amd64.zip -d throne
tar xzf thronectl-v0.4.0-linux-amd64.tar.gz
env -i HOME="$HOME" PATH=/usr/bin:/bin timeout 100 bash roundtrip.sh
```

Успешный прогон заканчивается строкой `PASS Crown -> Throne -> restored Crown`. Скрипт создаёт закрытый рабочий каталог `trial.*` на каждый прогон. Не переносите из него ключи, базы или журналы в репозиторий.

Локальный стенд на `127.0.0.1:19081` отвечает сам на HTTP CONNECT к тестовому адресу `192.0.2.1:18080` и запрос `GET /probe`. Он никуда не пересылает запросы. Проверка подтверждает прохождение через выбранный прокси. Она не доказывает работу внешней сети, DNS, сложных правил, подписок, TUN или Kill Switch.

Установка служб, Docker, сетевое управление с другого устройства, графический режим, другие ОС и поставка Go/Rust в этот прогон не входили. Перенос базы между продуктами не проверялся и не рекомендуется.
