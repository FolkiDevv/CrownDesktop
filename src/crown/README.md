# src/crown — код Crown

Код Crown живёт отдельно от кода Throne (ADR 0001). В общих файлах Throne — только точки подключения: вызов, регистрация, условие. **Простой интерфейс** написан на Qt Widgets (ADR 0004). Источник правды по виду — макет `docs/design/desktop-mockup/`.

## Раскладка

| Путь | Что там |
|---|---|
| `crown.cmake` | Исходники Crown по секциям задач этапа 1, ресурсы, перевод. Подключается одной строкой из `CMakeLists.txt`. |
| `CrownSettings.*` | Собственные настройки Crown: `crown.json` в каталоге данных. Ключи Throne сюда не попадают. |
| `CheckConfig.*` | **Конфигурация проверок** клиента. Ключевые слова и шаблоны уровней берутся из ядра (`CrownGetCheckConfig`, #32), последний ответ хранится в `crown.json` под ключом `check_config`. До первого ответа — из `res/crown/config.json`. `whitelistDns` — только из `res/crown/config.json`. |
| `ui/CrownUi.*` | Точки подключения к Throne и переключение интерфейсов. |
| `ui/SimpleWindow.*` | Окно: навигация слева, страница справа. Наблюдается `Crown::AutoSelector::Pacer()`: пока окно на экране, автовыбор опрашивается раз в 2 с. |
| `ui/NavRail.*` | Боковая навигация «Добавить / Главная / Серверы / Маршрутизация / Настройки», на узком окне — колонка иконок шириной 96 px (как в макете: подпись «Маршрутизация» помещается). |
| `connection/LocalProxy.*` | #165, #170: адрес смешанного порта ядра для программ (`Endpoint`), готовые ссылки `http://` и `socks5://` с логином и паролем порта (`Link`), открыт ли порт в локальную сеть (`OpenToNetwork`), чистый код; тест `crown_local_proxy_test`. |
| `connection/ConnectionModel.*` | Модель подключения простого интерфейса поверх движка: фазы кнопки, время, скорость, проблема главной, проверки сервера. Подробнее — «Модель подключения». |
| `connection/ServerHealth.*` | #192: на чём стоит баннер «Сервер … перестал отвечать» — какой профиль проверять (у автовыбора — его текущий сервер), исчерпан ли работающий автовыбор; чистый код, тест `crown_server_health_test`. |
| `ui/home/` | Главная (#36): `ConnectPanel` (кнопка, состояние, скорость, строка состояния навигации), `ProblemBanner`, карточка `ServerCard` (#40), карточка режима трафика `ModeCard` (#41). |
| `modes/` | #41: режимы трафика (`TrafficModes`), управляемые маршрутные профили (`ManagedRoutes`), содержимое «Умного» (`SmartRoute`). Подробнее — «Режимы трафика». |
| `ui/modes/` | #41: строка режима `TrafficModeOption` для списка «Режим трафика» в «Маршрутизации». Диалога «Режим трафика» и строки в настройках больше нет (#164). |
| `routing/` | #163: **Сервисы маршрутизации** и **Свои правила** в профиле «Умного». `RoutingModel` — данные и порядок правил без Qt Widgets (тест `crown_routing_test`), `RoutingSettings` — хранение в `crown.json` и API раздела «Маршрутизация» (#164), `RuleInput` — что берут диалоги своих правил: программы для выбора и введённый сайт (без Qt Widgets, тот же тест). Подробнее — «Маршрутизация». |
| `ui/routing/` | #164: раздел «Маршрутизация» простого интерфейса (`RoutingPage`) и диалоги «Добавить программу», «Выбрать заново», «Добавить сайт» (`RoutingDialogs`). Подробнее — «Маршрутизация». |
| `onboarding/`, `ui/onboarding/` | #166: **онбординг**. `Onboarding` — когда что показывать (ключи `onboarding_method_done`, `onboarding_routing_done` в `crown.json`; без Qt Widgets, тест `crown_onboarding_test`), `OnboardingPage` — экраны «Как подключаться?» и «Что идёт через VPN» на всё окно без навигации (`SimpleWindow::startOnboarding`). Новая установка — первый запуск без обоих ключей и без серверов: оба ключа пишутся `false`, экраны идут после сводки первой подписки (кнопка сводки — «Далее»). Обновление с версии без раздела — первый запуск без обоих ключей, но с серверами: способ не спрашивается, один раз показывается «Новый раздел «Маршрутизация»». |
| `modes/AutoMode.*` | #33: режим «Авто» через ядро — сессия, режим, оверлей, состояние и подсказка вне зоны белых списков. Подробнее — «Авто через ядро». |
| `ui/home/WhitelistZoneCard.*` | #33: карточка «Вы вне зоны белых списков» на главной (слот `WhitelistZone` под баннером проблемы). |
| `ui/home/RoutingNotice.*` | #191: строка «Правила … временно не действуют» на главной (слот `RoutingNotice` под подсказкой вне зоны БС), пока набор правил сервиса не скачался (ADR 0012). |
| `ui/pages/` | Страницы. `HomePage` и `SettingsPage` состоят из точек вставки. |
| `ui/advanced/` | Экраны «Расширенного режима» (#39): `ClassicScreens` открывает диалоги Throne поверх простого окна, `LogWindow` и `ConnectionsWindow` — окна журнала и соединений. |
| `ui/theme/SimpleTheme.*` | Палитра Material 3 (`Palette::Light()/Dark()`), выбор темы, таблица стилей окна. |
| `import/` | Импорт без UI (#37): `CrownLinks` — разбор `crown://`, `ImportText` — правила текста (вид, нормализация, отпечаток), `ImportPlan` — что текст добавит, через парсер Throne. |
| `ui/import/` | `Importer` — импорт простого интерфейса: очередь, подтверждения, предложение из буфера в онбординге, QR, файлы, перетаскивание, хуки ссылок. `ImportViews` — «Добавить» и «Добро пожаловать». |
| `ui/widgets/` | Компоненты Material 3: `Card`, `SettingsRow`/`SettingsGroup`/`SettingsSection`, `Switch`, `SegmentedButton`, `TextButton`, `FlowLayout`, `IconButton`, `InWindowDialog`, `Snackbar`, `ContentSlot`, `Icons`. |
| `ui/settings/` | #38: `ConnectionMethod` (способ подключения, разрешение администратора), `ProxyAddressRow` («Адрес прокси» и меню копирования ссылок, #165, #170), `SettingsSections` (строки «Подключения», «Выбора сервера», «Переноса», «Обновлений»). |
| `ui/tray/` | #42: `CrownTray` — значок Crown в трее и его меню; #169: `TrayLook` (какой значок показать), `TaskbarTheme` (тема панели задач Windows). Подробнее — «Трей». |
| `autoselector/PollPacer.*` | #24: как часто монитор автовыбора Throne читает состояние ядра. |
| `autoselector/ExhaustedPool.*` | #34: автовыбор, у которого не отвечает ни один сервер, — пересборка только если она запустит другие серверы, иначе перепроверка без перезапуска ядра. |
| `autoselector/WarmCutoff.*` | #34: управляемые «Авто» (`IsManaged`) ранжируют серверы только по проверкам текущей сети. |
| `autoselector/AutoMemory.*`, `autoselector/MemoryFile.*` | ADR 0014: **Опыт** «Авто» — переключатель и копия памяти ядра на диске. `MemoryFile` — чтение и запись файла, только Qt Core (тест `crown_auto_memory_test`). Подробнее — «Управляемые „Авто“». |
| `update/` | #9: `Updater` — проверка обновлений через ядро (`CrownCheckUpdate`), скачивание, сверка SHA-256, `InstallerWindows.cpp` — тихий инсталлятор. Подробнее — «Обновления». |
| `ui/update/` | #9: `UpdateUi` — строка «Проверить обновления», диалог обновления в обоих интерфейсах, показ результата. |
| `repair/RepairScreenModel.*` | #88: модель экрана «Починки» без proto: строки шагов, текущий шаг, откат, вердикт. Ключи — строки контракта #84. |
| `repair/RepairRunner.*`, `RepairEngine.*`, `DesktopRepairChecks.*`, `RepairThreads.*` | #94: прогон «Починки» — шаги из ядра, шаги клиента, исправления с откатом, остановка. Подробнее — «Починка», «Прогон». |
| `ui/repair/` | #88: экран «Починки» `RepairPage`, тексты `RepairTexts`, кнопки в настройки системы `RepairActions`, кнопка «Что-то не работает?» `RepairEntry`, демонстрация `RepairDemo`. Подробнее — «Починка». |
| `servers/` | #40, без Qt Widgets: `Countries` (250 стран CLDR, название по-русски и по-английски, флаг), `CountryFromName` (страна по имени сервера — порт Android), `WhitelistKeywords` (сервер для БС по `wlKeywords`), `ServerList` (разделы «Серверов»), `ServerRounds` (свежесть пинга, план раунда — порт Android), `ServerCatalog` (снимок групп и профилей), `ServerChoice` (выбор пользователя и управляемые автовыборы), `WarmPings` (тёплые пинги). |
| `managed/` | `ManagedProfiles`: управляемые профили Crown в служебной группе (см. «Управляемые профили»). |
| `ui/servers/` | Страница «Серверы» (#40): `ServersPage`, строки и карточки `ServerRows`. #43: диалоги подписки `SubscriptionDialogs` («Поделиться», сводка «Подписка добавлена»), страницы провайдера `ProviderPages`. |
| `subscriptions/` | #43, без Qt Widgets: `ProviderLinks` (какие ссылки провайдера открываются), `SubscriptionTexts` (трафик, срок, объявление, интервал обновления), `SubscriptionDefaults` (настройки подписок по умолчанию). #44: `SubscriptionNotices` (правила сообщений подписки и заглушек, без базы), `AnnounceLinks` (ссылки и очистка текста объявления), `NoticeTexts` (слова сообщений), `NoticeBoard` (сообщения всех подписок из базы, «Позже» и «✕»). Тест: `crown_notices_test`. Подробнее — «Подписки». |
| `ui/home/SubscriptionNotice.*`, `ui/home/BannerAction.*` | #44: сообщение подписки на «Главной», диалог объявления целиком (`AnnouncementDialog`), цитата провайдера (`NoticeQuote`); `BannerAction` — кнопка в цвете баннера, общая с `ProblemBanner`. |
| `telemetry/SupportLog.*` | #106: журнал для поддержки — сбор (`Collect`: файлы журнала Throne этого и прошлых запусков, в них и журнал ядра) и отправка через `CrownTelemetrySendLog` с ожиданием до 100 с |
| `ui/settings/TelemetrySettings.*` | #106: разделы «Телеметрия» (статус `CrownTelemetryStatus` раз в 5 с, пока настройки на экране) и «Поддержка» |
| `repair/os/` | #89, #90: проверки ОС «Починки» без UI. `OsCheck` — ключи контракта и `CheckResult`; `ServiceCheck` и `FirewallCheck` — шаги службы TUN и брандмауэра (#89). `ConflictCheck` — шаг `other_vpn` (чужой адаптер TUN/TAP/WireGuard с маршрутом по умолчанию, запущенный Throne/nekoray/второй Crown), `ProxyPortCheck` — шаг `proxy_port` (чужой процесс на нашем порту, устаревший или чужой системный прокси) и примитивы исправлений `ClearStaleProxy`/`StillCleared`/`RestoreProxy`, `PickFreePort`. Обращения к ОС — `OsPlatform.cpp` (Windows-проверки #89 и общие `RunTool`/`ParseEndpoint`) и `OsPlatform_{win,linux,macos}.cpp`. `OsProbe` — тест-драйвер для VM, собирается только с `-DCROWN_REPAIR_OS_PROBE=ON` (в релизах его нет): с переменной `CROWN_REPAIR_OS_PROBE` Crown выполняет команды проверок вместо запуска (`Crown::Ui::Install`) и выходит. |
| `telemetry/Crash*` | #102: записи падений для телеметрии. `CrashRecord` — запись падения GUI из обработчика (Windows — фильтр `MiniDump.cpp`, POSIX — сигналы на альтернативном стеке; без Qt и без выделения памяти), `CrashFolder` — файлы `crash-<id>.json` и `core-crash-<id>.txt` в папке `crashes` (не больше 10), `Crashes` — старт, хвост паники ядра и отправка ядру после `SetDevice`. Подробнее — «Записи падений». |
| `telemetry/*Snapshot*`, `telemetry/tests/` | #104: **Снимок настроек**. `SnapshotLabels` — метки `send`/`mask`/`skip` всех ключей Throne и `crown.json` и пометка `remote` (#105); `SettingsSnapshot` — сборка снимка без секретов; `SnapshotQueue` — когда отправлять, состояние в `crown/telemetry/snapshot.json`; `TelemetrySnapshot` — сбор входов и отправка через `CrownTelemetryRecord`. **Новый ключ настроек получает метку здесь**: ключ Throne без метки роняет `crown_snapshot_test`, ключ `crown.json` без метки только считается в `unlabeled`. Тест: `cmake -DCROWN_TESTS=ON`, `ctest`. |
| `telemetry/RemoteChange*` | #105: `RemoteChanges` — применение **Удалённых изменений** и ответ ядру, `RemoteChangeText` — их тексты. Подробнее — «Удалённые изменения». |
| `ui/telemetry/` | #105: `RemoteHistory` — «Изменения администратора» и уведомление в трее. |
| `repair/RepairReport.*`, `ui/repair/RepairReportSave.*` | #95, #109: отчёт «Починки» — что клиент отдаёт ядру (`BuildRequest`), «Сохранить отчёт» и «Отправить в поддержку» (`RepairReportSave`). Подробнее — «Починка». |
| `telemetry/TelemetryClient.*`, `telemetry/Subscription*` | #103: `TelemetryClient` — Устройство для ядра, файл состояния телеметрии, поводы для отправки; `SubscriptionTelemetry` — HWID Своей подписки по хопам и событие `subscription_update`; `SubscriptionEvent` — поля события, чистые функции. Подробнее — «Телеметрия». |

Ресурсы — `res/crown/crown.qrc` (префикс `:/crown`), перевод — `res/translations/crown_ru_RU.ts` (в ресурсах `:/crown/i18n`).

## Точки подключения в коде Throne

| Файл | Что |
|---|---|
| `CMakeLists.txt` | `include(src/crown/crown.cmake)` |
| `cmake/EngineBoundary.cmake` | `src/crown/ui/` считается кодом UI: ему можно подключать `include/ui/...` (правило E5) |
| `src/main.cpp` | `Crown::Ui::Install(window)` сразу после `UI_InitMainWindow()` |
| `src/ui/mainWindow/mainwindow_setup.cpp` | при запуске `MainWindow` не показывает себя (открывается простой интерфейс), только прячется при `-tray`; `Crown::Ui::AddReturnAction(ui->menu_program)`; «Show window» в трее и значок в Dock открывают `Crown::Ui::ShowActive(this)` |
| `src/ui/mainWindow/mainwindow_events.cpp` | `trayClickEvent` сначала отдаёт клик `Crown::Ui::HandleTrayClick()` (после #42 трей Throne в простом интерфейсе скрыт, сюда приходит только горячая клавиша «show-main-window») |
| `src/ui/mainWindow/mainwindow_deeplink.cpp` | `MwMessage::Raise` (повторный запуск) и импорт по ссылке (маршруты, подписка) открывают `Crown::Ui::ShowActive(this)`; `applySettingsUi` при смене `disable_tray` вызывает `Crown::Ui::ApplyTrays()` вместо показа трея Throne |
| `src/ui/app/GuiStartup.cpp` | `Crown::Ui::LoadTranslator(locale)` после `Crown::Brand::Install`: переводчик Crown сверху |
| `include/ui/mainwindow.h` | `friend class Crown::Ui::ClassicScreens`: экраны «Расширенного режима» берут слот диалога (`setDialogInUse`) и список действий для горячих клавиш (`getActionsForShortcut`) |
| `src/ui/mainWindow/mainwindow_system.cpp` | `request_unattended_exit` спрашивает `Crown::Ui::ActiveHidden(this)`: перезапуск остаётся в трее, только если скрыт активный интерфейс |
| `include/ui/app/dialog_update.h`, `src/ui/app/dialog_update.cpp` | #259: `DialogUpdate::setUpdateText` меняет подпись кнопки на «Установить», когда обновление готово |
| `src/ui/mainWindow/mainwindow_system.cpp` | `MainWindow::CheckUpdate` (меню классического интерфейса) вызывает `Crown::Ui::UpdateUi::CheckFromClassic(this)` |
| `src/ui/mainWindow/mainwindow_setup.cpp` | «Check for updates» выключен, если `Crown::Update::Updater::Supported()` ложно (сборка без версии или платформа без релиза) |
| `src/ui/mainWindow/mainwindow_policy.cpp` | `requestCorePrivileges` без подтверждения сначала отдаёт вопрос `Crown::Ui::ConnectionMethod::AskCorePrivileges()`: в простом интерфейсе диалоги Throne о правах не показываются |
| `src/engine/services/BackupArchive.cpp` | часть «settings» резервной копии везёт `crown.json` (`CrownSettings::BackupEntry`), восстановление отдаёт его `CrownSettings::restoreBackup` |
| `include/global/Utils.hpp`, `src/global/Utils.cpp` | #37: `Deeplink_IsLink` — ссылка `throne://` или `crown://`; им распознаются ссылки в аргументах запуска и в `Deeplink_Submit` |
| `src/ui/app/GuiStartup.cpp` | #37: `Deeplink_IsLink` вместо `throne://` для ссылки от второго экземпляра и `QFileOpenEvent` macOS |
| `include/database/entities/Group.h`, `src/database/entities/Group.cpp` | #44: `SubUserInfo::device_limit` (последний ответ панели с `x-hwid-max-devices-reached` или `x-hwid-limit`) и `SubUserInfo::no_servers` (последний ответ без серверов, остались старые), в `sub_metadata` группы |
| `src/configs/sub/GroupUpdater.cpp` | #44: `fetch` читает заголовки лимита устройств в `device_limit`; `applyRefresh` при ответе без серверов и `hwidRefusal` ставят `no_servers`; при лимите устройств новая (пустая) подписка принимает ответ панели с заглушками, а подписка с серверами остаётся как есть |
| `src/database/SettingsRepo.cpp` | #43: `GetUserAgent` по умолчанию — `Crown/<Windows|Linux|macOS>/<версия>` (без суффикса `-pre.N`, как у Throne); свой User-Agent из настроек и у группы по-прежнему важнее |
| `src/ui/mainWindow/mainwindow_setup.cpp` | #37: `MW_handle_deeplink` сначала отдаёт ссылку `Crown::Ui::RouteDeeplink`, `MW_import_files` — файлы `Crown::Ui::TakeLaunchFiles` |
| `include/configs/ConfigBuild.h`, `src/configs/generate_outbounds.cpp` | #34: `AutoSelectorBuildInfo::rejected` — участники плана, которых генератор не взял в сборку |
| `src/configs/AutoSelectorPlan.cpp` | #34: срез `Crown::AutoSelector::WarmCutoff` — у управляемого «Авто» проверки до него ранжируются как непроверенные, а пул, ранжированный до него, не задаёт порядок |
| `src/engine/connection/StartCoordinator.cpp` | #32: перед каждым `Start` — `Crown::Connection::PrepareStart(*result, ent, switching, autoRebuild)`: `CrownPrepareStart` с тегами управляемых «Авто» из этой сборки, ядро настраивает их проверки. #33: там же оверлей белых списков для конфига с «Умным», а `routeRuleOrigins` получает два происхождения «Белые списки» |
| `src/engine/connection/StartCoordinator.cpp` | #139: тот же `CrownPrepareStart` несёт для событий подключения сервер подключения (`server_tag`), Свои серверы сборки (`own_servers`), перезапуск (`restart` — старт сам остановил работающий профиль) и причину пересборки «Авто» (`auto_rebuild`) |
| `include/engine/EngineTypes.h` | #139: `StartRequest::autoRebuild` — причина пересборки автовыбора, которую несёт этот старт |
| `src/engine/connection/StartCoordinator.cpp` | #33: в потоке сборки, до `BuildSingBoxConfig` — `Crown::Connection::BeginStart()`: сессия «Авто» начинается вместе с «Подключением» |
| `include/configs/ConfigBuild.h`, `src/configs/generate_dns.cpp` | #33: `BuildConfigResult::profileDnsRuleIndex` — где в `dns.rules` начинаются DNS-правила профиля маршрутизации (место DNS-правил оверлея) |
| `src/engine/autoselector/AutoSelectorController.cpp` | #34: `noteBuilt` отдаёт `rejected` в `NoteBuilt`; `onPoolExhausted` спрашивает `PlanRebuild` и `RerankedSame` и вместо пустого перезапуска зовёт `KeepExhausted` |
| `src/engine/autoselector/AutoSelectorController.cpp` | #139: старты пересборки несут причину в `StartRequest::autoRebuild`: `exhausted` (`onPoolExhausted`), `group_changed` (`onSubscriptionGroupChanged`), `finish_early` (`finishEarlySweep`) |
| `src/stats/autoselector/AutoSelectorMonitor.cpp` | #34: `poolExhausted` несёт паузу; паузу сбрасывает только ответивший сервер (`NoteAnswered`, при остановке — `NoteAnswered(-1)`); при «нет интернета» (`KeepForNoInternet`) пересборки нет |
| `include/global/HTTPRequestHelper.hpp`, `src/global/HTTPRequestHelper.cpp` | #103: `HttpGetOptions::hopHeaders` — заголовки для каждого хопа запроса; с ними `HttpGet` сам проходит редиректы (не с https на http, не больше 50). `HTTPResponse` несёт `networkError` и `tooLarge`. #258: `AssetAttempt` задаёт прокси одной попытки скачивания и возвращает тип сбоя. `UpdateDirectProxy` использует тот же прямой маршрут, что и подписки. |
| `include/configs/sub/GroupUpdater.hpp`, `src/configs/sub/GroupUpdater.cpp` | #103: `fetch` при выключенной отправке HWID берёт `Crown::Telemetry::OwnHopHeaders`; `UpdateOutcome` несёт `FetchFailure` (из `FetchAnswer::failure`), `received`, `admitted`; конец задачи обновления зовёт `Crown::Telemetry::SubscriptionUpdated` |
| `src/ui/stats/dialog_auto_selector.cpp` | #34: строка «Все серверы недоступны…» в окне состояния (`KeptExhausted`) и подвал без обещания пересборки |
| `src/global/Logger.cpp` | #106: `Init` после чистого завершения сохраняет журнал прошлого запуска как `logs/previous.log` (вместо обрезки), чтобы «Отправить журнал в поддержку» отправил и его |
| `src/main.cpp` | #102: `Crown::Telemetry::Crashes::Start(Logging::CrashDir(), arguments)` сразу после `StartLogging` |
| `src/sys/windows/MiniDump.cpp` | #102: фильтр исключений после дампа и `.txt` пишет запись `Crown::CrashRecord::WriteWindows` |
| `src/global/Logger.cpp` | #102: на `qFatal` (Windows) — `Crown::CrashRecord::WriteFatal`: `qAbort` Qt там — fail-fast мимо фильтра; ротация `.txt` в `crashes` трогает только `Throne_*.txt` |
| `src/engine/supervisor/CoreSupervisor.cpp` | #102: stderr ядра идёт ещё и в `Crown::Telemetry::Crashes::CoreCrashTail`; при выходе с паникой хвост сохраняется в `core-crash-<id>.txt` |
| `include/engine/supervisor/CoreSupervisor.h`, `src/engine/supervisor/CoreSupervisor.cpp` | #242 При успешной повторной проверке прав ядра сигнал `privilegeProbeRecovered` обновляет описание TUN в настройках. Повторно запускать профиль не нужно. |
| `src/stats/connectionLister/connectionLister.cpp` | #164: `update` отдаёт новые байты каждого соединения ещё и `Crown::Routing::VpnTraffic::Credit` (байты через VPN по программам для «Добавить программу») |
| `src/engine/connection/StartCoordinator.cpp` | #95: после Start, принятого ядром, конфиг sing-box запоминается для отчёта «Починки» (`Crown::Repair::Report::NoteStartConfig`) |

## Переключение интерфейсов

- Каждый запуск открывает **Простой интерфейс**. `MainWindow` создаётся как раньше, но остаётся скрытым. Флаг `start_minimal` (`-tray`) уважается: ни одно окно не показывается.
- «Настройки › Расширенные» показывает последним пунктом «Классический интерфейс». Диалог подтверждения → `Crown::Ui::OpenClassic()`.
- «Программа › Новый интерфейс» в классическом интерфейсе → `Crown::Ui::OpenSimple()`. Открытые из меню классического интерфейса окна (настройки, редакторы, поиск настроек) закрываются как «Отмена». Окна, которые поднимает ядро в любом интерфейсе, остаются: сообщения и прогресс, вход в VPN, предложение обновления.
- `OpenClassic()` так же закрывает экраны «Расширенного режима».
- Выбор не запоминается: он живёт только в памяти процесса.
- Клик по трею, повторный запуск и «Show window» открывают активный интерфейс. Крестик простого окна прячет его в трей; при первом закрытии — уведомление «Crown работает в трее». Если трей выключен в настройках Throne, крестик закрывает приложение, как в классическом интерфейсе.

## Экраны «Расширенного режима»

Восемь строк из `ADV` макета над «Классическим интерфейсом» (`ClassicScreens::AddRows`).

- Диалоги Throne (`DialogManageRoutes`, `DialogVPNSettings`, `DialogBasicSettings`, `DialogIntegration`) делят с `MainWindow` один слот `dialog_is_using`: открыт не больше одного. Повторный клик поднимает открытый диалог; если занят другой — снэкбар «Сначала закройте…».
- «DNS» и «Ядро» открывают вкладку `tab_dns` / `tab_core` по `objectName` из `.ui` — правок в диалогах не нужно.
- У окон нет QWidget-родителя: таблица стилей простого окна (`#CrownSimpleWindow QWidget {…}`) иначе перешла бы на них. Простое окно — их `transientParent`: окна над ним, без своей кнопки на панели задач, по центру простого окна.
- «Журнал» читает `Logging::BufferedLinesAfter` раз в 0,5 с, пока окно на экране. «Соединения и графики» показывают `ConnectionsTreeModel` по `StatsService::connectionsUpdated` (пока окно на экране, `connection_lister->SetInView(true)`), график трафика (прокси и напрямую) по `trafficSampled` и `RuntimeStatsWidget` Throne.

## Точки вставки

Каждая задача этапа 1 заменяет только строку `// (free)` под своим заголовком в `fillSlots()`. Заголовки не меняются. Так параллельные PR не правят одни и те же строки.

**Главная** (`ui/pages/HomePage.cpp`), `setSlot(HomePage::Slot, QWidget *)`:

| Слот | Задача |
|---|---|
| `ConnectButton` | #36: кнопка подключения и состояние |
| `ProblemBanner` | #36: баннер «Сервер … перестал отвечать» |
| `Messages` | #44: сообщения подписки |
| `ServerCard` | #40: карточка сервера `ui/home/ServerCard`: «Авто · лучший из N», выбранная страна или сервер с пингом; с **Опытом** — и почему «Авто» перешёл на сервер (ADR 0014) |
| `ModeCard` | #41: карточка режима трафика `ui/home/ModeCard` |
| `Welcome` | #37: «Добро пожаловать» без серверов. Переключение — `showWelcome(bool)` |

На «Главной» (#235) после импорта над параметрами подключения остаются все видимые предупреждения. Между карточками сервера и режима `HomePage` показывает способ подключения. «Быстрый доступ» ведёт в меню копирования локального прокси и на вкладку «Свои правила». В узком окне кнопка подключения переходит под статус, пояснения — под значения, а быстрые действия встают друг под другом.

**Настройки** (`ui/pages/SettingsPage.cpp`), `addRow(SettingsPage::Slot, QWidget *)`. Строки одного слота идут в порядке добавления, независимо от того, какая задача влилась раньше:

| Слот | Задача |
|---|---|
| `Repair` | #88: «Что-то не работает?» на вкладке «Поддержка» |
| `ConnectionMethod` | #38: способ подключения и адрес локального прокси |
| `Startup` | #242: запуск и подключение при входе |
| `Subscriptions` | #242: автоматическое обновление подписок на вкладке «Приложение» |
| `Transfer` | #38: «Перенос на другой компьютер» в «Общих» |
| `Updates` | #38: раздел «Обновления» |
| `AdvancedScreens` | #39: классические инструменты на вкладке «Расширенные» над «Классическим интерфейсом» |
| `Telemetry` | #106, #105: раздел «Телеметрия» после «Обновлений»; виден, пока видна хоть одна его строка (#106 показывает свои по `CrownTelemetryStatus`) |
| `Support` | #106: раздел «Поддержка» перед «Для опытных»: «Отправить журнал в поддержку», «Сохранить журнал» |

`SettingsPage::reveal(Slot)` открывает нужную вкладку и прокручивает её к группе слота. Так строка способа подключения на главной открывает «Способ подключения».

Вкладка «Расширенные» и редакторы в меню серверов и подписок доступны сразу. Старый ключ `advanced_mode` больше не влияет на интерфейс.

**Страницы целиком**: «Серверы» — `ui/servers/ServersPage` (#40), «Добавить» (`AddPage`) — #37: задача заменяет заглушку в конструкторе.

**Сборка**: файлы задачи — в её секцию `crown.cmake`.

## Модель подключения

`Crown::ConnectionModel::instance()` (`connection/ConnectionModel.h`) — одна на процесс, только главный поток. Она читает движок Throne (`Engine::host()->connection()`, `stats()`, `tests()`, `supervisor()`) и не меняет его поведения.

- **Фаза** `phase()`: `Off` «VPN выключен», `Connecting` «Подключение…», `Protected` «Защищено», `Reconnecting` «Переподключение…», `Disconnecting` «Отключение…». Сигнал `phaseChanged`.
- **Действия**: `toggle()` для кнопки, `connectNow()`, `disconnectNow()` (во время подключения отменяет его), `reconnect(profileId)` — перезапуск, который начал Crown (#40, #41): до запуска нового профиля фаза «Переподключение…». `reconnectThrough(restart)` — то же для перезапуска, который делает сам движок по вызову с номером запуска (`ConnectionManager::chooseRoute`, #41). Запуск и остановка без диалогов Throne (`interactive = false`): ошибка запуска приходит в `problem()`. Пока запуск ждёт в движке при состоянии `Idle` (ранжирование автовыбора, kill switch, перезапуск ядра), фаза остаётся «Подключение…» до его `startFinished`, и кнопка его отменяет.
- **Что запускать**: `targetProfile()` — работающий профиль, иначе сервер, который при выключенном VPN задал `selectServer()` («Починка», до следующего запуска), иначе выбор «Серверов» (`Servers::ServerChoice::storedTarget()`, см. «Выбор сервера»; выбор при выключенном VPN сам вызывает `selectServer()`), иначе `resolveLastProfile()` движка, иначе первый профиль. `hasServers()` — есть ли профили вообще. Сигнал `targetChanged`.
- **Время и скорость**: `connectedMs()` и `formatDuration()` (`m:ss`, с часа `h:mm:ss`) — время считает Crown, переподключение его не сбрасывает. `downRate()`/`upRate()` из `trafficSampled`, `formatRate()`. Сигнал `ratesChanged`.
- **Проблема** `problem()`, `hasProblem()`, `problemText()`, сигнал `problemChanged`:
  - `ServerNotResponding`: пока главная на экране (`setHomeVisible`) и VPN включён, URL-тест работающего профиля через `TestRunner::runUrlTests` — через 2 с, затем каждые 30 с, после неудачи через 10 с. После 2 неудач подряд — баннер, первый успех его убирает. «Скрыть» (`dismissProblem()`) прячет его до следующего успеха или нового подключения. Профиль автовыбора движок URL-тестом не проверяет, поэтому у «Авто», страны и своего автовыбора проверяется сервер, который он выбрал сейчас (`ServerChoice::runningPick()`, иначе выбранный участник из отчёта монитора; `ServerHealth::CheckedId`), а баннер называет его. Кроме того, как в Crown для Android, баннер показывается, пока монитор автовыбора сообщает, что у работающего автовыбора не отвечает ни один сервер (`exhaustedSinceMs`, не при `suspended`; `ServerHealth::Exhausted`, #192). Этот признак не требует проверок и действует и при скрытом окне: трей показывает «есть проблема». Автовыбор перепроверяет серверы раундами с паузами до нескольких минут, поэтому его отчёт переживает сбой: после успешной проверки выбранного сервера отчёт не учитывается, пока проверка снова не провалится или автовыбор сам не сообщит о работающем сервере (`ServerHealth::ExhaustedGate`), и скрытый баннер не возвращается. Пока автовыбор сообщает об этом, проверки идут и при скрытом окне: трей перестаёт показывать проблему, как только сервер ответит, и показывает её снова, если сервер опять пропал. Если при скрытом окне автовыбор сам нашёл работающий сервер, неудачи этих проверок сбрасываются. Пока он держится, карточка сервера на главной не показывает пинг.
  - `ConnectionLost`: процесс ядра завершился сам (`CoreSupervisor::coreExited`), пока подключение было установлено («Защищено» или «Переподключение…»; упавший запуск — это ошибка запуска). Движок Throne сам перезапускает ядро и профиль; если подключение вернулось, баннер уходит. Не вернулось (падения чаще раза в 10 с) — остаётся с «Подключить снова»; пока движок сам подключается заново, кнопки в баннере нет.
  - `StartFailed`: запуск не удался, `problemText()` — текст ошибки.
- Пока `hasProblem()`, сообщения подписки (#44) на главной не показываются, а трей (#42) рисует значок «есть проблема».

## Как добавить экран

1. Класс страницы — в `ui/pages/`, наследник `Page` (прокрутка, колонка до 960 px, заголовок).
2. Файлы — в секцию своей задачи в `crown.cmake`.
3. Цвета — только из `Colors()` (`ui/theme/SimpleTheme.h`). Рисованные виджеты перерисовываются по `SimpleTheme::changed`. У `Pressable` это уже сделано.
4. Тексты — через `MakeText(text, TextRole::...)`: размеры и цвета ролей задаёт таблица стилей окна.
5. Подтверждения — `InWindowDialog`, короткие сообщения — `Snackbar::Show`. `QMessageBox` в простом интерфейсе не используется.
6. Иконки — `Icons::Paint` или `Icons::Icon`. Новую иконку скопируйте из таблицы `P` макета в `ui/widgets/Icons.cpp`.
7. Unity-сборка MSVC склеивает файлы Crown с файлами Throne: вспомогательные функции — в анонимном пространстве имён, с уникальными именами (префикс `crown…`). `<windows.h>` — только в отдельном файле с `SKIP_UNITY_BUILD_INCLUSION`, как `ui/NativeTitleBar.cpp`.

## Как добавить строку перевода

1. В коде — `tr("English text")` в классе с `Q_OBJECT` или `QCoreApplication::translate("Crown::Ui::…", "…")` вне класса.
2. `cmake --build build --target crown_lupdate` обновляет `res/translations/crown_ru_RU.ts`. Нужен Qt 6.7+. lupdate Throne файлы `src/crown` пропускает.
3. Впишите перевод в `<translation>` и уберите `type="unfinished"`.
4. Конфликт в `crown_ru_RU.ts` после rebase не правьте руками: возьмите версию `dev`, перезапустите `crown_lupdate` и впишите свои переводы заново.

## Импорт

- Один вход для любого текста: `Importer::importText`. Формат определяет `Import::MakePlan` через `Subscription::ParseText` Throne: одна http(s)-ссылка, `throne://addsub`, `clash://install-config` и формы `crown://addsub` — подписка (новая группа; группа, чья первая загрузка не удалась, удаляется; дольше 120 с загрузка идёт дальше под снекбаром, очередь её ждёт и говорит об этом); share-ссылки и конфиги — серверы в первую группу без подписки (нет такой — «Мои серверы»); остальное — «Это не ссылка VPN-сервиса».
- Подтверждение «Добавить подписку?» / «Добавить серверы?» — для всего, что пришло из другой программы: ссылка `crown://` или `throne://`, файл из аргументов запуска. До ответа ничего не скачивается. Кнопки и затемнённый фон принимают нажатие через 0,8 с после показа (`InWindowDialog::setArmDelay`), хост показывается с конца, символы форматирования (bidi) из имени и хоста убираются. Многострочная ссылка отбрасывается.
- Диалоги импорта не вытесняют друг друга: следующий ждёт, пока закроют открытый (`Importer::present`). Подтверждение, вытесненное диалогом другой страницы, возвращается после него (`InWindowDialog::setReplacedAction`).
- Сам буфер обмена читается только в онбординге — пока нет ни одного сервера («Добро пожаловать»), при активации окна (#174). Там он только предлагается, один раз на содержимое. С сервером буфер читается лишь по действию пользователя: «Вставить из буфера обмена», «Добавить из буфера обмена» в трее, перетаскивание текста в окно. Отказ («Не сейчас», Esc) запоминается по отпечатку; вытесненное другим диалогом предложение отказом не считается.
- Ссылки маршрутов (`route`, `remoteroute`) уходят в классический интерфейс: он подтверждает их сам.
- Пока активен классический интерфейс, `throne://` обрабатывается им как прежде. `crown://` переписывается в `throne://`, но доходит до него только с командами, которые он подтверждает сам (`addsub`, `route`, `remoteroute`). `add` он добавляет без вопроса, поэтому `crown://add` отбрасывается с записью в журнал.

## Хранилище Crown

`CrownSettings::instance()->value/boolValue/stringValue/setValue(key, …)`, сигнал `changed(key)`. Имя ключа объявляйте рядом с кодом своей задачи. Ключ темы: `theme` (`system`/`light`/`dark`). Ключи импорта (#37; с #174 — только для предложения в онбординге): `import_clipboard_seen` (SHA-256 последнего предложенного буфера; пишется, только когда в буфере подписка или серверы, — прочий текст проверяется в памяти) и `import_clipboard_declined` (до 20 отпечатков отклонённых предложений); самого текста там нет. Настройки Throne (`remember_*`, `sub_auto_update`, `allow_beta_update`) меняются через `Engine::SettingsService`, режимы TUN и прокси — через `ConnectionManager`, а не здесь. Секреты (пароли, токены, ключи) в `crown.json` не храните: файл лежит открытым текстом.

## Автовыбор без пустых перезапусков

`autoselector/ExhaustedPool.h`, порт `S/autoselector/ExhaustedPool.kt` (Crown#138). Монитор Throne сообщает об исчерпанном пуле (все серверы не отвечают 20 с, сеть есть) с паузой 60 → 120 → 240 → 480 → 600 с. Тогда:

- если последняя проверка сети «Авто» нашла «нет интернета» (`CrownQueryAutoState.network_unusable`, правило считает ядро) — ничего;
- если пересборка не запустит других серверов (весь пул уже в сборке, или план и после переранжирования собирает тот же набор) — ядро не перезапускается: `AutoSelectorAction(tag, "recheck")`, строка в журнале и в окне состояния;
- иначе пересборка, как в Throne, но серверы, провал которых записан за текущую паузу, заново не тестируются.

Паузу сбрасывает только ответивший сервер (`ok`, `degraded`, `suspect`), а не «ещё не проверен».

## Управляемые «Авто»

`autoselector/WarmCutoff.h`, порт `S/autoselector/WarmCutoff.kt` (Crown#142). Ключи `managed_auto_selector` и `managed_auto_whitelist_selector` в `CrownSettings` — id управляемых автовыборов; их пишет клиент, который эти автовыборы создаёт (#32). Для них план ранжирует серверы только по проверкам, сделанным после `CrownQueryAutoState.network_since_ms`; без сессии «Авто» или сети — ни по одной, порядок как в группе. Лишних проверок перед подключением срез не добавляет. Тёплые результаты (`warm`) тех же автовыборов срезает ядро при Start (#28).

**Свой тип автовыбора** (#205, #208, ADR 0013). «Авто», «Авто · белые списки» и страна всегда работают в ядре на типе `crown-auto-selector` (`core/crown/selector/crownauto`), автовыборы классического интерфейса — на `auto-selector`. `CrownPrepareStart` несёт `managed_selector_tags` и `country_selector_tags` (автовыбор выбранной страны: `autoselector/Country.h`, ключ `servers.country` в `Crown::Managed`). Пока действуют правила белых списков, сам «Авто» ставит **Серверы для БС** первыми; отдельной копии «Авто» нет. Состояние клиент читает тем же `QueryAutoSelectors`, без изменений.

**Опыт** (ADR 0014, `autoselector/AutoMemory.h`). Ключ `auto_learning` в `CrownSettings` (по умолчанию включён), строка «„Авто“ учится на опыте» — `AutoSettings` в `SettingsPage::Slot::Auto`. `AutoMemory::PrepareStart` кладёт в `CrownPrepareStart` `auto_learning` и сохранённую память `auto_memory`, так что переключатель действует со следующего подключения. Пока подключение работает, каждые 15 секунд и один раз после него клиент спрашивает `CrownQueryAutoMemory`, и если есть новое, пишет `crown/auto-memory.json` в каталоге данных; что не успел спросить до аварийного выхода, теряется. Содержимое клиент не разбирает: там хеши сетей и серверов, время и счётчики, без имён и адресов. В резервную копию и телеметрию файл не входит. `ServerCard` 15 минут после перехода показывает его причину (`selector.Reason` ядра), если подключение запущено с Опытом и сервер не выбран вручную.

## Способ подключения

`ui/settings/ConnectionMethod.h`, ADR 0005. Выбор пользователя — ключ `connection_method` в `CrownSettings` (`tun` / `proxy` / `proxy_only`, на чистом профиле `tun`). Состояние Throne (`spmode_vpn`, `spmode_system_proxy`) меняется только через `ConnectionManager::setTun` / `setSystemProxy`.

- **«Только прокси»** (`proxy_only`, #165): выключены и TUN, и системный прокси; Crown ничего не меняет в системе, ядро только слушает смешанный порт Throne (`inbound_address`, `inbound_socks_port`, HTTP и SOCKS5). Адрес показывает и копирует `ui/settings/ProxyAddressRow` — строка «Адрес прокси» под способом в настройках; на главной рядом с «Только прокси» показан адрес или предупреждение «Порт выключен». Адрес для программ — `connection/LocalProxy::Endpoint`: `0.0.0.0` и `::` становятся `127.0.0.1`. В «Починке» способ передаётся как `proxy_only`: проверка службы TUN не применяется, свой системный прокси не ожидается.

- **Перед запуском профиля** из простого интерфейса (кнопка подключения #36, трей #42) вызывайте `ConnectionMethod::BeforeConnect(widget, connect)`. Если TUN выбран, а прав у ядра нет, сначала откроется диалог «Нужно разрешение администратора один раз», а `connect` выполнится после ответа.
- Запуск в обход `BeforeConnect` (трей и горячие клавиши Throne, подключение при запуске) при невозможном TUN останавливается и задаёт тот же вопрос.
- «Служба доступна?» — `ConnectionMethod::ServiceAvailable()`. На Windows это `Sys::CoreElevation`: задача планировщика, которую регистрирует инсталлятор или «Разрешить».
- В настройках видны все три варианта с пояснениями. Строка TUN называется `ConnectionSettings::ConnectionMethodRowName`. На главной строка «Только прокси» при включённом порте открывает меню копирования с переходом к настройкам, остальные варианты сразу открывают настройки.

## Трей

`ui/tray/CrownTray.*`, #42, ADR 0004. Значок Crown — основной способ управления простым интерфейсом.

- Виден только значок активного интерфейса: в простом — Crown, в классическом — Throne. Переключает `Crown::Ui::ApplyTrays()` (запуск, `OpenClassic`/`OpenSimple`, смена `disable_tray`). С `disable_tray` значков нет, и крестик закрывает приложение.
- Значок и подсказка следуют `ConnectionModel`. Значок (#169, `TrayLook::For`) — корона без плашки, силуэт значка строки состояния Crown для Android, цветом способа подключения: TUN — малиновая, системный прокси — синяя, «Только прокси» — зелёная. Способ — по правилу плашки на главной (`TrayLook::Applied`): режим Throne (`spmode_vpn`, `spmode_system_proxy`), а если не включён ни один — выбор в настройках.
  - «Выключен» — белая корона; на светлой панели задач Windows — тёмная (`TaskbarTheme`: `SystemUsesLightTheme` в `HKCU\…\Themes\Personalize`, смена темы применяется сразу); на macOS — template-изображение (`QIcon::isMask`), его красит сама строка меню. Linux тему панели не сообщает: там белая.
  - «Подключение» (также переподключение и отключение) — корона цвета способа мигает: раз в `kBlinkMs` = 0,5 с сменяется копией с непрозрачностью 0,3, как в макете.
  - «Есть проблема» — корона цвета способа с янтарной точкой справа внизу, как в макете. Проблема — баннеры «Сервер … перестал отвечать» и «Соединение потеряно»; ошибка запуска показывается как «выключен».
  - Картинки — `res/crown/tray/<Цвет>[Problem]-<размер>.png` и их `tray.qrc`: рисует `script/crown/gen_tray_icons.py` из вектора `res/crown/tray/Crown.svg` в размерах трея (`TrayLook::Sizes`: Windows 16–48 для 100–300 %, Linux 22–48, macOS 18 pt @1x/@2x), Qt выбирает нужный. Значки трея Throne (`:/Throne/Off.png` и др.) остаются для классического интерфейса.
- Левый клик открывает и активирует окно (не прячет его), правый — меню: статус, «Подключить» / «Отменить подключение» / «Отключить» / «Добавить сервер…», «Сервер ›», «Режим трафика ›», «Добавить из буфера обмена», «Открыть Crown», «Выход». На macOS меню открывается любым кликом; уведомления там пока нет. «Подключить» идёт через `ConnectionMethod::BeforeConnect`.
- Статус при подключении называет сервер через `ServerChoice::displayName()`: «Защищено · Авто · Германия» (страна сервера, который выбрал «Авто»), «Защищено · Германия», «Защищено · <сервер>».
- Подменю (#45). Пункт подменю показывает текущий выбор через « · »: «Сервер · Авто», «Режим трафика · Умный» — колонку сочетаний клавиш у пункта с подменю Qt не рисует. В строках подменю значение (пинг, страна «Авто») стоит справа, в колонке сочетаний `QMenu` (текст после `\t`); на macOS нативное меню читает его как сочетание, поэтому там — тоже через « · ».
  - «Сервер ›» строится при открытии (`aboutToShow`) из `ServerChoice::options()`: «Авто» (при подключении через него справа — страна, куда подключились), разделитель, страны подписок с лучшим пингом (при нескольких подписках — с именем подписки), «Мои серверы», «Для белых списков». Пинги — последние известные, меню проверок не запускает. Выбор — `ServerChoice::choose()`, как на экране «Серверы»: при включённом VPN — переподключение. Без серверов пункт неактивен и показывает «—».
  - «Режим трафика ›» — `TrafficModes::options()`, выбор — `select()`. Перед показом меню вызывается `TrafficModes::refresh()`.
  - Выбор, который не удалось применить, открывает окно со снекбаром о причине.
- «Добавить из буфера обмена» открывает окно и вызывает `Importer::pasteClipboardConfirmed()`: подписка или серверы добавляются только после «Добавить из буфера обмена?» в окне (клик пришёл не из окна), прочий текст — «Это не ссылка VPN-сервиса», пустой буфер — снекбар.
- «Выход» — `Crown::Ui::QuitApp()`: `ExitController::requestExit(None)`, очередью.
- Флаг «уведомление показано» — ключ `tray_hint_shown` в `CrownSettings`.

## Обновления

`src/crown/update/Updater.h`, #9. Как релизы выбираются и проверяются — `docs/agents/release.md`, раздел «Как Crown находит обновление».

- `Crown::Ui::Install` запускает `UpdateUi::Install()`: фоновая проверка через минуту после запуска, затем каждые 12 часов.
- Ключи `CrownSettings`:
  - `update_check_auto` — фоновая проверка, по умолчанию включена;
  - `update_wifi_download` — фоновая загрузка на безлимитном Wi-Fi при включённой проверке, по умолчанию включена. Ядро сообщает физический интерфейс через `CrownUpdateNetwork`. Перед установкой и после перезапуска клиент заново сверяет файл `.ready` с размером и SHA-256 из метаданных релиза;
  - `update_dismissed_version` — версия, для которой выбрали «Позже»: фоновая проверка о ней больше не напоминает;
  - `update_preview_chosen` — пользователь сам менял `allow_beta_update`. Пока ключа нет, `allow_beta_update` следует сборке: включён в preview и выключен в stable.
- Предложение фоновой проверки показывается в простом окне, когда оно на экране. В классическом интерфейсе фоновая проверка ничего не показывает.
- Windows: инсталлятор скачивается в `<данные>/update/` и запускается без повышения прав. Если он завершился, а Crown ещё работает, установка не удалась, и `Updater` сообщает причину. Остатки удаляются при следующем запуске.
- Linux и macOS (#80, ADR 0006): если папка установки доступна на запись (`Updater::InstallsItself`), копия `ThroneCore` в `<данные>/update/` запускается с `--crown-update-install` (`core/crown/update/install.go`) и ставит проверенный архив поверх `Updater::InstallTarget()`: на Linux — папки исполняемого файла, по одному имени из архива (`config/` и `update/` не трогаются); на macOS — `Crown.app` целиком. Затем Crown перезапускается (`ExitReason::Restart`). Без права на запись или после неудачи, когда установка осталась прежней, проверенный архив сохраняется в «Загрузки» (`Updater::saved`). При запуске (`Updater::start`), если рядом с установкой есть папка прерванного шага (`.crown-update-*` в папке установки на Linux, `.Crown-update-*` рядом с бандлом на macOS), та же копия запускается с `--crown-update-recover` (`core/crown/update/recover.go`, #121): если все имена обновления уже на месте, папка просто удаляется, иначе старые файлы возвращаются. После возврата Crown перезапускается (`ExitReason::Restart`).

## Удалённые изменения

`telemetry/RemoteChanges.h` (#105, спецификация `remote-changes`, `S/telemetry/RemoteChanges.kt` Crown). Подпись, проверки и `Claim` делает ядро (#97, #100). Клиент применяет уже проверенное изменение, сообщает результат и показывает его.

- Рабочий поток держит долгий опрос `CrownTelemetryRemoteChanges`. Уход ядра (`CoreSupervisor::stateChanged`) и подключение нового (`rpcConnected`) останавливают опрос старого ядра. Опрос нового начинается по сигналу `TelemetryClient::restored()` (#103), когда ядро уже получило сохранённое состояние: изменение, принятое до `RestoreState`, пропало бы вместе с состоянием, которое оно заменяет. Пока ядро отвечает ошибкой (`telemetry: not ready`, телеметрия выключена), повтор идёт через 5 с, 10 с и так далее до минуты.
- Порядок для одного изменения:
  1. Состояние на диск (`SetStateSaver` = `TelemetryClient::SaveNow`, файл состояния #103). Ядро уже передвинуло `last_n`, и без записи падение вернуло бы старый `last_n`.
  2. Настройки в главном потоке, теми же путями, что в настройках. `remote_dns`, `direct_dns`, `mtu` (`vpn_mtu`), `vpn_ipv6` и `sub_auto_update` записываются через `Engine::SettingsService`. Для `sub_auto_update` выключается интервал сервера, а у Своих подписок сбрасывается их собственный интервал. `traffic_mode` применяется через `TrafficModes::select`. Если VPN «Защищено», он перезапускается один раз. Если выключен, настройки только записываются. Пока подключение устанавливается или останавливается, шаг ждёт до 60 с.
  3. Действия по порядку контракта:
     - `update_subscription` обновляет Свои подписки (`CrownTelemetryIsOwn`);
     - `reconnect` при выключенном VPN даёт `service_off`;
     - `select_server` выбирает свой сервер по точному имени или «Авто» так же, как экран «Серверы» (`ServerChoice::choose`): выбор запоминается, включённый VPN переключается. При выключенном VPN выбор ждёт следующего подключения (`service_off`);
     - `run_repair` запускает «Починку» без окна (`RepairRunner::startRemote`, #109): только проверки и исправления с журналом отката, VPN для проверок не включается. Если идёт другой прогон — после него. Удалённый прогон не показывается на экране: экран хранит последний прогон пользователя и не останавливает удалённый, а запуск с экрана ждёт его окончания. Без простого окна (только классический интерфейс) — `unavailable`. Итог прогона уходит событием `repair_run` с `trigger: remote`;
     - `send_log` отправляет журнал, собранный как кнопкой #106 (`SupportLog::Collect`), с `reason: remote` и сразу в очередь ядра (`wait_ms` 0). Если журнала нет или ядро его не взяло — `unavailable`.
  4. `CrownTelemetryRemoteChangeResult`, затем сигнал `notificationDue`, если он нужен.
- Изменение, на которое этот процесс уже ответил, получает тот же ответ ещё раз. Второй раз оно не применяется.
- `traffic_mode: apps` и `split_tunnel` на десктопе не применяются: в `skipped` пишется `…:not_remote`, в `reasons` — `not_remote`. «Авто» до #33 даёт `traffic_mode:unavailable`.
- Уведомление «Настройки изменены администратором» показывает значок трея активного интерфейса (`Crown::Ui::ShowNotification`: `CrownTray` или значок классического интерфейса). При выключенном трее и на macOS уведомления нет. Для изменения, где есть только `send_log` и `update_subscription`, уведомления нет. Клик открывает историю.
- История «Изменения администратора» (`ui/telemetry/RemoteHistory.h`) — диалог в окне поверх «Настроек», данные из `CrownTelemetryRemoteHistory`. Строка истории — в секции «Телеметрия» (`SettingsPage::Slot::Telemetry`). Она видна, пока телеметрия включена или в истории есть запись; это проверяется при каждом открытии настроек.
- Тексты — `telemetry/RemoteChangeText.h`, только свои. У DNS показываются схема и хост, у сервера — короткое имя.

## Режимы трафика

`Crown::TrafficModes::instance()` (`modes/TrafficModes.h`, #41), только главный поток. Создаётся вместе с окном (карточка режима на главной).

- **API для трея (#45)**: `options()` — режимы для выбора («Авто», «Умный», «Белые списки»), `current()` — режим в силе, включая `Mode::Custom` «Свои правила», `select(mode, &error)` — применить, сигнал `changed()`. Перед показом меню вызовите `refresh()`: смену маршрута в меню классического интерфейса движок не сообщает.
- **Хранение**: ключ `traffic_mode` в `CrownSettings` (`auto` / `smart` / `whitelist`) — последний выбор пользователя. Пока ключа нет, первый запуск применяет «Авто», если маршрутизация не тронута (один профиль Throne по умолчанию без правил и своего DNS, ни у одной группы нет своего маршрута); иначе пишет `custom` и оставляет «Свои правила». Режим в силе Crown вычисляет по маршруту: маршрут группы сервера (`Group::route_id`), иначе глобальный `current_route_id`. Совпал с управляемым профилем — «Умный» (или «Авто», если выбран он: «Авто» работает на профиле «Умного») или «Белые списки», иначе «Свои правила». «Свои правила» Crown не трогает, пока пользователь сам не выберет режим.
- **Применение** `select()`: управляемый профиль создаётся или восстанавливается, свой маршрут группы выбранного сервера сбрасывается (иначе он перекрыл бы режим), профиль выбирается через `ConnectionManager::chooseRoute`. Пока подключение устанавливается или останавливается, выбор отклоняется. При включённом VPN это перезапуск с «Переподключение…» (`ConnectionModel::reconnectThrough`). «Авто» ↔ «Умный» — без переподключения: профиль тот же, ядро меняет clash mode (#22, см. «Авто через ядро»).
- **Управляемые маршрутные профили** `ManagedRoutes` (`modes/ManagedRoutes.h`) — обычные профили маршрутизации Throne, id которых Crown хранит в `CrownSettings` (`managed_route_smart`, `managed_route_whitelist`). `Ensure(key, desired)` создаёт профиль, если его удалили, и переписывает его, если имя, правила, выход по умолчанию или DNS изменили в классическом интерфейсе. Вызывается только при применении режима. Этап 2 строится на них: «Авто» (#33) — на `TrafficModes::EnsureSmartRoute()`, «Авто · белые списки» (#32) — на `EnsureWhitelistRoute()`.
- **«Умный»** (`modes/SmartRoute.h`) — профиль `Bypass_Russia` из throneproj/routeprofiles, как в Crown Android: одна ссылка `throne://route/`. Снимок лежит в `res/crown/routes/Bypass_Russia`. При запуске, не чаще раза в сутки, Crown скачивает новую версию через `NetworkRequestHelper` (с зеркалом jsdelivr из настроек). Скачивание — только со строгой проверкой TLS. Скачанное принимается, только если в нём одни правила к proxy/direct/block и перехват DNS, наборы правил — только по именам из списка Throne, выход по умолчанию — proxy, своего DNS нет. Оно хранится в `crown.json` (`smart_route_link`) и записывается в профиль сразу; работающее ядро получит его при следующем подключении. Профиль, изменённый в классическом интерфейсе, обновление не трогает.
- **«Белые списки»** генерируются: `hijack-dns` для протокола DNS, `ip_is_private` → direct, остальное → proxy. DNS профиля свой: удалённый DNS — глобальный удалённый (через туннель), прямой DNS (для адресов серверов) — `CheckConfig::WhitelistDns()`, по умолчанию — удалённый. Глобальные настройки DNS не меняются.

## Маршрутизация

`Crown::Routing::RoutingSettings::instance()` (`routing/RoutingSettings.h`, #163, ADR 0007), только главный поток. Профиль «Crown · Умный» собирается из состояния в `crown.json` и пересобирается при каждом его изменении; в самом профиле ничего не хранится.

- **Порядок правил** (`Routing::ComposeRules`): служебные правила базы в её начале (перехват DNS, sniff, resolve, частные сети напрямую) → **Свои правила** (программы по пути, программы по папке, сайты; в каждой паре сначала «Напрямую», потом «Через VPN»; поддомен со своим правилом — раньше родителя) → **Сервисы маршрутизации** в порядке списка → остальное из `Bypass_Russia` (российское напрямую), выход по умолчанию — VPN. Оверлей белых списков ядра (`core/crown/overlay`) встаёт перед первым правилом профиля, поэтому в сети с белыми списками при «Авто» ни свои правила, ни сервисы не действуют. Профиль «Белые списки» их не содержит.
- **Свои правила**: программа — `process_path` с путём в написании ядра (`ProcessRules::KnownSpelling`); у программы, папка которой меняется при обновлении (`ProcessRules::HasVersionedFolder`), — `process_path_regex` на папку установки (`FolderPattern`, папку показывает `RoutingSettings::CoveredFolder`), если папка узкая (`IsNarrowFolder`): не корень диска, не `Program Files`, не домашняя папка, `AppData`, «Рабочий стол», «Загрузки», «Документы», `Temp`; иначе — `process_path` на этот файл. Новая версия программы в той же папке заменяет её правило. Сайт — `domain_suffix` (сам домен и поддомены, не `badexample.com`: так сопоставляет sing-box), домен приводится `CanonicalDomain` (нижний регистр, punycode). Не больше 512 правил.
- **Сервисы**: список ядра (`CrownGetRoutingServices`, ADR 0008) клиент спрашивает при подключении RPC и раз в 15 минут, последний ответ хранит в `routing_services`: раздел и профиль доступны до ответа ядра. Набор правил идёт по имени из `srslist.h`, если сборка клиента его знает (тогда действует зеркало), иначе по URL. Игры — `process_name`. Закреплённое направление правила (`twitch-ads`) переключатель не меняет.
- **Недоступный набор сервиса** (#191, ADR 0012): ядро делает наборы сервисов необязательными, и набор, который не скачался при старте, не срывает подключение. `RoutingSettings::unavailableServices()` — сервисы, чей набор ещё не загружен: клиент спрашивает `CrownQueryRoutingState` при переходе в «Защищено» и каждые 15 с, пока такие есть; вне «Защищено» список пуст. Главная показывает `RoutingNotice`, «Маршрутизация» — метку «Временно не действует» у сервиса и группы.
- **Хранение**: `routing_service_choices` — сдвинутые пользователем переключатели, строки `<id сервиса>:<direct|vpn>`; выбор для сервиса, которого нет в текущем списке, хранится и не действует, пока сервис не вернётся. `routing_own_rules` — массив `{kind: program|domain, direction, value}`. `routing_smart_template` — SHA-256 отпечатка (`ManagedRoutes::Fingerprint`) профиля, который Crown записал последним.
- **API для #164**: `services()`, `choices()`, `direction(id)`, `groupDirection(group)` (`nullopt` — «настроены по отдельности»), `setDirections({id: direction})` (переключатель группы — одним вызовом), `ownRules()`, `addProgram(path, direction)`, `addDomain(text, direction)` (уже добавленное переходит в другой список), `replaceProgram(rule, path)` («Выбрать заново»), `removeOwnRule(rule)`; сигналы `servicesChanged`, `choicesChanged`, `ownRulesChanged`. Сеттер возвращает `false` с ошибкой, если ничего не сохранил; `true` с ошибкой — сохранил, но применит при следующем выборе режима (открыты настройки маршрутизации классического интерфейса).
- **Применение** (`TrafficModes::applyRouting`): при «Умном» и «Авто» профиль переписывается, включённый VPN переподключается, как при смене режима; подключение или отключение в процессе дожидается. При «Белых списках» и «Своих правилах» профиль «Умного» пересобирается без переподключения, только если не изменён в классическом интерфейсе.
- **Без участия пользователя** (`TrafficModes::syncSmartRoute`): при запуске, новом `Bypass_Russia` и новом списке сервисов профиль пересобирается, только если его отпечаток совпадает с `routing_smart_template` (профиль до #163 — с голым `Bypass_Russia`). Работающее ядро получит новое содержимое при следующем подключении. Профиль, изменённый в классическом интерфейсе, ждёт следующего выбора режима.
- **Раздел «Маршрутизация»** (`ui/routing/RoutingPage`, #164) — четвёртый раздел навигации, `SimpleWindow::Section::Routing`; открыть его — `Window()->showSection(SimpleWindow::Section::Routing)` (так делают карточка «Что идёт через VPN» на главной и онбординг #166). Вкладки «Режим трафика» (`TrafficModes::select`), «Сервисы» и «Свои правила» переключает `RoutingPage::openTab`. На вкладке «Сервисы» группа раскрывается до сервисов, у игр видно имя процесса, переключатель группы — один `setDirections` на все её сервисы, при разных значениях подпись «настроены по отдельности». «Свои правила»: «Добавить программу» и «Добавить сайт», списки «Напрямую» и «Через VPN», удаление. При «Белых списках», при «Авто» в сети с белыми списками и при маршрутизации классического интерфейса раздел сообщает, что сервисы и свои правила не действуют, и приглушает их.
- **Выбор программы** (`RoutingDialogs`): запущенные программы (`ListProcesses` ядра), соединения, которые ядро ещё помнит (`QueryConnections`), и программы из статистики трафика (`TrafficStatsRepo::GetAllAppMeta`), одна строка на файл. Сверху — больше всего байт через VPN с запуска Crown (`Routing::VpnTraffic`: `ConnectionLister` при каждом опросе добавляет туда новые байты соединений с выходом не `direct`, закрытые тоже; ядро помнит закрытое соединение лишь 10 с; только в памяти), затем открытые соединения, запущенные, недавние (`Routing::ProgramCollector`). Учёт по процессам в простом интерфейсе включён по умолчанию: `enable_stats` включает `find_process`, а `disable_traffic_aggregation` выключен. Если статистику выключить, счётчик не растёт и порядок — по открытым соединениям, запущенным и недавним. Системные программы, которые ни разу не выходили в сеть, и сам Crown в список не попадают. Иконки — `ProcessIcon`, при первой отрисовке строки. «Выбрать файл…» берёт итоговый путь файла (`Windows_FinalPath`).
- **«Файл не найден»**: у правила программы проверяется файл, а у правила на папку — сама папка (новая версия программы правило не ломает). Сетевые пути (`\\server\…` и подключённые сетевые диски) не проверяются, и значок программы с них не читается,, чтобы окно не зависло. Проверка — при каждом открытии раздела и изменении правил.
- **Снимок настроек**: `routing_service_choices` уходит как есть (только id и направления), `routing_own_rules` — только число правил, `routing_services` и `routing_smart_template` не уходят. Пути и домены своих правил не уходят и через описание маршрута: в нём только счётчики и имена условий.

## Авто через ядро

`modes/AutoMode.h`, #33, ADR 0003. Решения «Авто» принимает ядро (`core/crown/auto`): проверяет сеть и само переключает clash mode работающего ядра. Клиент передаёт входы и показывает состояние, политику на C++ не повторяет.

- **Сессия.** `CrownSetSession(true)` — в потоке сборки до `BuildSingBoxConfig` (`Connection::BeginStart`) и ещё раз прямо перед `Start` (Stop переключения или перезагрузки завершил её в ядре). `false` — когда `ConnectionModel` уходит в «выключен» после подключения (отключение или неудачный старт, в том числе не дошедший до ядра).
- **Режим.** `CrownSetTrafficMode(mode, revision, whitelist_server_selected)` при каждой смене режима или сервера: `auto` / `smart` / `whitelist`, `""` для «Своих правил». `whitelist_server_selected` — сервер подключения не автовыбор и подходит под `CheckConfig::WhitelistTierPattern()` (шаблон из `CrownGetCheckConfig`). `revision` растёт при каждом выборе пользователя. Режим уходит раньше сессии: проверку, начатую при другом режиме, ядро отбрасывает. Вызовы, меняющие наблюдатель, идут по очереди в одном потоке.
- **Проверка.** `CrownCheckNetwork` после выбора «Авто» и после выбора настроек для белых списков (режим «Белые списки» или сервер для БС), как `WhitelistZoneState.afterChoice` в Crown. Без сессии ядро проверит сеть в начале следующей.
- **Оверлей.** Конфиг, собранный с управляемым профилем «Умный», всегда несёт правила белых списков (`CrownPrepareStart.overlay`, как `AutoRegime.overlayFor`): в «Авто» и в «Умном» одинаково, поэтому «Авто» ↔ «Умный» не пересобирает конфиг. Место в `route.rules` — первое правило профиля (`ProfileRule`, `RawRule`, `AdBlock`), иначе сразу после головных правил генератора; в `dns.rules` — `profileDnsRuleIndex` генератора, для своего DNS-объекта — в конец. Если ядро не приняло оверлей, тюнинг автовыборов уходит без него, «Авто» в этом подключении работает как «Умный». В `routeRuleOrigins` на место оверлея встают два `ProfileRule` с именем «Белые списки»: тестер маршрутов называет ими правила режима `whitelist`.
- **Состояние.** `CrownQueryAutoState` раз в 2 с, пока окно на экране, идёт проверка или подключение, иначе раз в 10 с (шаг монитора автовыбора, `PollPacer::OnScreen`); сразу после выбора пользователя. Пока VPN выключен, опроса нет. `finding()`: `Whitelist` (`whitelist_rules` или `wanted_mode = whitelist`), `Checking`, `Normal`, `NoInternet`. Карточка режима: «Авто · белые списки» (янтарная), «Авто · умный режим», «Проверяем сеть…», при выключенном VPN — «Определим режим при подключении». Трей: «Режим трафика · Авто · …».
- **Подсказка вне зоны белых списков.** По `warn` и `zone_use` (`mode` / `server`): карточка `WhitelistZoneCard` на главной, в меню трея — «Вы вне зоны белых списков», «Включить «Авто»», «Включить «Умный»», и уведомление трея со звуком; новое предупреждение (другая настройка или сеть) — сразу, то же — каждые 15 мин. Кнопок у уведомления десктопа нет: клик открывает окно. Снимается вместе с `warn`: ядро снимает его при смене настроек, сети, найденных белых списках и отключении. Действие — `TrafficModes::select(mode, &error, true)`: режим становится «Авто» или «Умный», а выбранный вручную сервер для БС заменяется выбором «Авто» в том же переподключении.

## Починка

`ui/repair/RepairPage.*`, #88. Экран рисует `Crown::Repair::RepairScreenModel` (`repair/RepairScreenModel.h`), который ему передают через `setModel`, и сам ничего не проверяет.

- Открывается `SimpleWindow::showRepair()` поверх текущего раздела: из «Что-то не работает?» в «Настройках» (`RepairEntry`, слот `Repair`) и из «Починить» в баннере проблемы на главной. Навигация остаётся на разделе; «Назад», Esc или раздел навигации уходят с экрана.
- Сигналы: `startRequested()` — экран открыт без идущего прогона или нажато «Проверить снова»; `stopRequested()` — «Остановить» или уход с экрана во время прогона (как «Назад» на Android); `exportRequested()` — «Сохранить отчёт» (#95). `setExportBusy(true)` — пока готовится отчёт.
- На сигналы экрана отвечает прогон `RepairRunner` (#94), его подключает `SimpleWindow`. `CROWN_REPAIR_DEMO=1` вместо прогона включает демонстрацию на готовых данных: «Исправили сами», «Причина найдена», «Причину определить не удалось» по очереди; `CROWN_REPAIR_DEMO=fixed|cause_found|unknown` — всегда один итог.

### Прогон

`repair/RepairRunner.*`, `repair/RepairEngine.*`, `repair/DesktopRepairChecks.*`, `repair/RepairThreads.*`, #94. Порт `RepairEngine.kt`, `RepairViewModel.kt`, `DeviceRepairChecks.kt` и `DeviceRepairFixes.kt` из Crown для Android.

- `RepairEngine` — чистый движок (только Qt Core): шаги по плану, исправления с откатом через журнал, частичный успех `warn`, `keepIf` для VPN, поднятого для проверок, остановка с откатом всего, таймауты. Работает в своём потоке и блокирует только его. Самотест сценариев `RepairEngineTest.kt` и `RepairRollbackTest.kt`: `cmake --build build --target crown_repair_engine_selftest`, затем `build/crown_repair_engine_selftest`; код выхода 0 — все прошли.
- `DesktopRepairChecks` — сторона устройства. Каждый шаг идёт в ядро (`CrownRepairCheck`): ядро само отвечает пропусками плана и своими сетевыми проверками. Шаги, которые ядро вернуло клиенту (`client`), выполняет клиент: `other_vpn`, `proxy_port` (#90), `service`, `firewall` (#89), `subscription` (`subscription-userinfo` групп), `servers` (URL-тест Throne всех серверов и выбор сервера для проверок через VPN), `sites_vpn` (URL-тест работающего подключения через ядро, до трёх взглядов). Для `dns_vpn` клиент сначала спрашивает ядро с выключенным VPN. Если ядро ответило `vpn_off`, клиент поднимает свой VPN на выбранном сервере и спрашивает снова. `fixesFor` — таблица исправлений десктопа. Исправления ОС `service_started` и `stale_proxy_cleared` — обёртки над примитивами #89 и #90.
- Всё, что требует главного потока (настройки Throne, `ConnectionModel`, тесты), идёт туда через `RepairThreads`. Сравнение и запись отката тоже выполняются в главном потоке. Каждое ожидание шагов прерывается по сроку, по «Остановить» и при выходе из Crown. После последнего шага «Остановить» уже ничего не откатывает: прогон закончен, итог ядра приходит не дольше чем через 15 с.
- Один прогон за раз: «Проверить снова» во время прогона, в том числе пока остановленный прогон откатывает изменения, ничего не делает. Изменения, которые не удалось откатить, повторяются перед следующим прогоном (`UnrestoredChanges`). При выходе из Crown прогон ничего не откатывает сам: записи остаются в `repair-journal.json`, и их откатит следующий запуск.
- Для отчёта (#95) прогон отдаёт `results()`, `verdict()` и `endedAtMs()`.
- Тексты всех ключей #84 — `RepairTexts`. Ключ без текста показывается нейтрально: заголовок — ключом, пропуск — «Не проверено: проверка не удалась».
- Кнопки в настройки системы — `RepairActions`, только по нажатию. Цель, которой в системе нет (Linux без GNOME/KDE, брандмауэр без `firewall-config`/`gufw`), не показывается. «Установить службу» — `ConnectionMethod::InstallService`, тот же диалог разрешения, что и при подключении через TUN.
- «Сохранить отчёт» (#95) — `RepairReportSave`, подключается в `SimpleWindow` вместе с источником результатов прогона (`RunSource`, главный поток). Прогон (#94) отдаёт туда `Repair::Report::Run`: результаты шагов в proto, вердикт (нет — прогон остановлен) и время конца. Пока подключена демонстрация, в отчёт идёт `Run{.demonstration = true}`: без результатов, с пометкой `repair: demonstration…` в состоянии.
- Сбор (`Repair::Report::BuildRequest`) идёт не в UI-потоке: журнал клиента за последние 10 минут (`LogBuffer`), конфиг sing-box последнего Start (`NoteStartConfig`) и конфиги более ранних Start в окне журнала (`earlier_configs`: ядро скрывает их серверы и секреты, в архив они не идут), `device` (ОС, версия и сборка Crown, `core --version`, тип сети, способ подключения, режим, состояние VPN), все профили (`RepairProfile`: адрес и outbound JSON — ядро берёт из них имена серверов и секреты через `redact.ServerNames`/`SecretValues`) и ссылки подписок групп. Ядро чистит и пакует архив (`CrownRepairExport`, #93).
- Имя файла от ядра проходит `SafeFileName`: только имя без пути, без `..` и разделителей. Сохраняется в папку, выбранную в диалоге (по умолчанию «Загрузки»), затем snackbar «Показать в папке». В сеть ничего не уходит.
- «Отправить в поддержку» (#109) — тоже `RepairReportSave`: тот же архив `CrownRepairExport` уходит байтами в `CrownTelemetrySendLog{reason: repair, repair_archive}` (`SupportLog::startRepair`), итог — диалог `TelemetrySettings::ShowSendResult`, как у кнопки в «Настройках». Кнопка есть, только пока телеметрия включена (`CrownTelemetryStatus.enabled`, спрашивается при открытии экрана и при каждом запуске с него): с итогом «Причину определить не удалось» она главная, «Сохранить отчёт» — вторая. В демонстрации её нет. Одна отправка на процесс: пока уходит журнал из «Настроек», кнопка ждёт.
- `repair_run` (#109): по окончании прогона, законченного или остановленного, клиент вызывает `CrownRepairRecordRun` (`core/crown/api/repair_record.go`): вердикт ядро считает само, Свои серверы и подписки определяет по хостам сборки, событие строит `core/crown/telemetry/repairrun`.

## Управляемые профили

`managed/ManagedProfiles.h`, пространство имён `Crown::Managed`. Профили Throne, которые Crown создаёт сам (автовыборы «Серверов», в том числе «Авто · белые списки» #32), лежат в служебной группе «Crown · служебная» (`ServiceGroupId()`, `IsServiceGroup(gid)`). Пользователь видит их в классическом интерфейсе и может менять или удалять.

- `Ensure(ProfileSpec{key, type, name, apply}, &error)` возвращает id профиля по ключу: создаёт его, если его нет, если он удалён, перемещён из служебной группы или сменил тип; у живого профиля заново применяет `name` и `apply(profile)`, и сохраняет только если что-то изменилось. Главный поток.
- `StoredId(key)` — id без проверки и создания, `IsManaged(id)` — профиль ли это Crown.
- Ключи `CrownSettings`: `managed_profiles` (ключ → id и тип), `managed_group` (id служебной группы).
- Ключ задачи выбирайте с префиксом задачи: `servers.auto`, `servers.auto_whitelist`, `servers.country`. Маршрутные профили режимов трафика — свой механизм #41, `ManagedRoutes` (см. «Режимы трафика»).

## Выбор сервера

`servers/ServerChoice.h`, `Crown::Servers::ServerChoice::instance()`, главный поток.

- `current()` — `Choice`: `Auto`, `Country(gid, code)` или `Server(id)`. Хранится в `CrownSettings` под ключом `server_choice` (`auto` / `country:<gid>:<CC>` / `server:<id>`).
- `choose(choice, &error)` готовит управляемый профиль и запоминает выбор. Если VPN включён и работает другой профиль — переподключает через `ConnectionModel::reconnect`. Сигнал `changed`.
- «Авто» — два автовыбора по группам подписок (без подписок — по своим), стратегия «priority», пассивные проверки включаются один раз (`managed_auto_tuning`): выключенные потом в классическом интерфейсе остаются выключенными.
  - «Crown · Авто» (`servers.auto`): первый уровень — обычные серверы (`CheckConfig::OrdinaryTierPattern()`), серверы для БС идут после.
  - «Crown · Авто · белые списки» (`servers.auto_whitelist`, #32): первый уровень — серверы для БС (`CheckConfig::WhitelistTierPattern()`).
  - Выбор «Авто» запускает второй в режиме «Белые списки», первый — в остальных. Смена режима «Умный» ↔ «Белые списки» меняет и автовыбор за одно переподключение (`TrafficModes::select` → `autoTargetForMode`).
  - Оба создаются или возвращаются при запуске, после обновления подписок или смены групп и при новой **Конфигурации проверок** (`scheduleEnsure`). Пока идёт старт или работает подключение, это откладывается до простоя движка: старт и ранжирование читают живой селектор в рабочих потоках. Своё подключение готовит селектор само (`prepareTarget`). Их id пишутся в ключи `managed_auto_selector` и `managed_auto_whitelist_selector`.
  - Шаблоны уровней по встроенной конфигурации строятся так же, как в ядре (`\Q…\E`), поэтому первый ответ ядра с теми же ключевыми словами селекторы не переписывает.
  - Маршрут, выбранный в классическом интерфейсе, перезапускает работающий селектор как есть: другой «Авто» включится при следующем подключении.
  - Перед каждым `Start` клиент передаёт их теги в `CrownPrepareStart.managed_selector_tags` (`connection/StartPrepare`). Ядро переводит их на `crown-auto-selector` и отрезает тёплые проверки другой сети (core/crown/autotune); сроки и интервалы проверок — параметры самого типа.
- Страна — один автовыбор «Crown · <Страна>» с точным фильтром имён этой страны, стратегия «latency».
- `prepareTarget()` перед подключением: id, который запустить; выбор, которого больше нет, откатывается на «Авто». `ConnectionModel::connectNow()` вызывает его сам.
- `displayName(profile)` — имя для простого интерфейса («Авто», страна, имя сервера без флага). `runningPick()` — сервер, на котором сейчас стоит управляемый автовыбор, сигнал `runningPickChanged`.
- `options()` — список для трея (#45): «Авто», страны, «Мои серверы», «Для белых списков» с пингом и отметкой выбранного.

Тёплые пинги — `servers/WarmPings.h`: раунд до 150 серверов при открытии «Серверов» (не чаще раза в 2 минуты) и каждые 5 минут, пока экран открыт (до 3 на страну: 2 лучших по прошлым результатам и давно не проверенный), видимые строки без свежего пинга проверяются через секунду. Пинг старше 10 минут не показывается. Тест идёт через `TestRunner::runUrlTests` и не удаляет недоступные серверы.

## Записи падений

#102, эталон — `TelemetryEventFiles` Crown для Android (D3). Падающий GUI пишет `crash-<id>.json` в папку `crashes` рядом
с дампами (формат — `telemetry/CrashRecord.h`, общий с #99). `CoreSupervisor` при выходе ядра с ошибкой не позже 10 с
после строки `panic:`, `fatal error:` или `Core panicked:` в stderr пишет `core-crash-<id>.txt` (права только владельца):
заголовок с кодом выхода и временем работы, затем хвост stderr от строки паники, не больше 64 КиБ. Файлы ведёт только GUI;
папка `crashes`, которая оказалась символической ссылкой другого пользователя, не используется (как журналы в `Logger`). Файлы пишутся всегда, даже без адреса backend, и не больше 10: в полную папку новые
не попадают. При старте удаляются недописанные `.tmp` старше суток, файлы старше 7 дней (их всё равно отбросит очередь
ядра) и всё сверх 10.

Отправка — `Crashes::OnDeviceSet(client, enabled)` после успешного `CrownTelemetrySetDevice` (зовёт #103). Только при
включённой телеметрии: файлы по одному уходят в `CrownTelemetryReportCrash` и удаляются после успешного ответа. Ответ
`telemetry: not ready` или сбой вызова оставляет файл и остальные до следующего раза. Файл, который ядро отклонило, и
битый файл удаляются.

Тестовая сборка: `-DCROWN_TELEMETRY_TEST_HOOKS=ON`. `--crown-test-crash[=segv|abort|terminate]` роняет GUI через 3 с;
`--crown-test-send-crashes` отправляет файлы при каждом подключении ядра без `SetDevice`. Проверки файлов и формата:
`-DCROWN_TESTS=ON`, цель `crown_crash_tests`; обработчик сигналов — `crown_crash_record_posix_test` (Linux, macOS).

## Подписки

- Карточка подписки на «Серверах» (`SubscriptionCard`) показывает то, что прислал провайдер (`Group::sub_info`, разбор — `GroupUpdater::fetch`): полоску и «Осталось X из Y» (или «Трафик без ограничений» при `total=0`), «Действует до …, осталось N дн.», одну строку объявления (целиком — #44). «Обновлено …» — в заголовке над карточкой.
- «⋯»: «Личный кабинет» (`Profile-Web-Page-Url`) и «Поддержка» (`Support-Url`) — только если ссылка проходит `ProviderLinks::Safe` (http(s) с хостом, без учётной части `user@`; `tg://` — только поддержка), «Переименовать», «Поделиться» (QR и «Скопировать ссылку»), в «Расширенном режиме» «Все параметры» (`DialogEditGroup` Throne), «Удалить подписку».
- `ProviderPages::Open` открывает страницу провайдера; когда окно снова становится активным, подписка обновляется (`ProviderPages::RefreshSoon`, не чаще раза в минуту на подписку). #44 открывает свои страницы так же.
- Настройки по умолчанию (`SubscriptionDefaults::ApplyOnce`, один раз на профиль, ключ `CrownSettings` `subscription_defaults_applied`): `sub_send_hwid`, `sub_respect_server_interval` и `sub_auto_update = 1440`. Меняется только значение, которое всё ещё равно умолчанию Throne; любое другое — выбор пользователя, его не трогаем. Выключенное автообновление остаётся выключенным.
- После первой подписки (других подписок нет) импорт показывает сводку «Подписка добавлена» (`SubscriptionDialogs::Summary`): серверы и страны, трафик, срок и «Мы включили:» — «Авто», если выбран он; обновление подписки, если оно идёт (`ResolveAutoUpdate`); «Умный режим», пока нет режима трафика «Авто» (#33). Подписка, добавленная по ссылке без имени, получает имя из `Profile-Title`.
- Проверка вживую: `script/crown/test-subscription.py` отдаёт все заголовки подписки и печатает User-Agent и HWID каждого запроса.

### Сообщения подписки (#44)

- Правила — `Subscriptions::Notices` (порт `SubscriptionNotices.kt`): **красное** — подписка закончилась, трафик исчерпан, лимит устройств без серверов, только заглушки, сообщение провайдера вместо серверов при пустой группе; **янтарное** — до конца 3 дня или меньше, трафика меньше 10 % или меньше 1 ГиБ, лимит устройств или сообщение провайдера вместо серверов при старых серверах; **нейтральное** — объявление (`Announce`), если красное или янтарное его уже не цитирует.
- Флаги последнего ответа хранит Throne в `sub_metadata` группы (см. точки подключения): `device_limit` и `no_servers`. Оба держатся до ответа с серверами.
- **Заглушки** (`Notices::IsPlaceholder`: `0.0.0.0`, `::`, `127.x`, `::1`, `localhost`, порт 0–1, если тип не допускает пустой порт) у подписки не попадают в «Серверы», «Авто» и трей (`ServerCatalog::Snapshot::placeholders`), а их имена цитирует сообщение.
- «Главная» показывает одно сообщение (`Notices::Pick`): красное, затем янтарное не отложенное, затем объявление не скрытое; пока виден баннер проблемы — ничего. «Позже» и «✕» — в `crown.json` под ключом `subscription_notices`: `{"<id группы>": {"later": токен, "hidden": токен}}`. Токен «Позже» — порог срока (3 дня, последний день, день окончания) или причина; «Позже» забывается, когда у подписки нет янтарного сообщения. Токен «✕» — хэш текста объявления.
- Ссылки объявления (`AnnounceLinks`): http(s)://, tg://, t.me/, www.; текст экранируется целиком, управляющие символы и bidi-переопределения убираются (`Clean`), открывается только то, что пропускает `ProviderLinks::Safe`.
- «Серверы»: красная подписка прячет страны, в карточке — причина, цитата провайдера, «Проверить снова» и страница провайдера; янтарная — янтарная рамка и строка причины.
- Проверка вживую: `script/crown/test-subscription.py` отдаёт `/sub/<режим>` — `expired`, `soon`, `lowtraffic`, `devicelimit`, `devicelimit-empty`, `placeholders`, `announce`, `refused`; `/announce/<n>` меняет текст объявления.

## Телеметрия

Логика телеметрии — в ядре (`core/crown/telemetry`, #96); клиент собирает входы, хранит файл состояния и даёт поводы. `Crown::Telemetry::TelemetryClient::instance()` (`telemetry/TelemetryClient.h`, #103) запускается из `Crown::Ui::Install`.

- **Каждый процесс ядра** (`CoreSupervisor::rpcConnected`): сначала `CrownTelemetryRestoreState` с содержимым `<данные>/crown/telemetry/state.bin`, затем `CrownTelemetrySetDevice`, затем сигнал `restored()`. Файла нет или он битый — ядро начинает с пустого состояния, пользователю ничего не показывается. Ядро без телеметрии (ответ «telemetry: not ready») — клиент молчит до следующего ядра.
- **Файл состояния** пишется только для ядра, которому уже отдано состояние: долгий опрос `CrownTelemetryExportState`, запись целиком через временный файл (`QSaveFile`) при каждой новой ревизии и при выходе. Опрос только будит запись: пишется свежий экспорт, взятый под той же блокировкой, что и запись, поэтому последней всегда ложится самая новая ревизия. Файл есть, но не читается — состояние ядру не отдаётся и файл не перезаписывается до следующего подключения ядра. Когда ядро уходит (`CoreSupervisor::stateChanged`), ответы старого ядра в файл не попадают. `SaveNow()` — синхронная запись с рабочего потока (#105 зовёт её перед применением Удалённого изменения).
- **Устройство** (`SetDevice`): все подписки с URL и эффективным HWID (`Subscription::ResolveIdentity(группа).device.hwid`: свой параметр, затем HWID группы), версии клиента и ОС, модель из `x-device-model` (группы первой Своей подписки, иначе общая). Отправляется после рестора, через 0,5 с после записи групп (`EngineEvents::groupsChanged`, `subscriptionNewGroup`), после смены `sub_custom_hwid_params` и сразу перед первым событием новой Своей подписки (`EnsureOwnKnown`: без этого событие первой Своей подписки пришло бы в ядро, пока телеметрия ещё выключена). После каждого успешного `SetDevice` — `Crashes::OnDeviceSet(client, enabled)`: при включённой телеметрии записи падений #102 уходят в ядро.
- **Поводы** (`CrownTelemetryTrigger`): `foreground` — простое окно показано (или уже было на экране к рестору); `subscription` — среди подписок появилась новая Своя (первый `SetDevice` после запуска клиента только запоминает их; после перезапуска ядра список сравнивается с прежним); `exit` — при выходе (`ExitController::sessionPersisting`), ожидание отправки не больше 5 с, затем последний экспорт; выход ждёт всё это не больше 7 с.
- **HWID Своей подписки**: при выключенной отправке HWID `GroupUpdater::fetch` спрашивает `OwnHopHeaders`. Для Своей подписки (`CrownTelemetryIsOwn`) HWID-заголовки получает каждый хоп, чей хост Свой; редирект на чужой хост их не получает. Хэши хостов есть только в ядре.
- **`subscription_update`**: конец каждого обновления группы (`GroupUpdater::refreshJob` и `SubscribeUrl`) → `SubscriptionUpdated`. Только для Своей подписки с shortUuid и только после рестора. Поля — `SubscriptionEvent::FieldsOf`: хэш подписки, повод (`first`/`manual`/`auto` по виду обновления; `MarkNextTrigger(gid, …)` задаёт его явно: `first` — импорт в простом окне, `repair` — «Починка», `remote` — Удалённые изменения), исход, длительность, счёт серверов, вид ошибки, группы проблем разбора без текста.
