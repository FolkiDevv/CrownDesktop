# Маршруты, группы, настройки и файлы

[Правила перехода](scope.md) · [Профили](scope-protocols.md) · [Действия](scope-actions.md)

Часть [матрицы совместимости #295](scope.md#утверждённые-решения). Для действующих параметров сохраняем поведение Qt. «Хранить» означает оставить только для копии и возврата. Любая неподдерживаемая активная зависимость останавливает переход. При невозможности повторить эффект сохранённой настройки показываем «Crown не сможет сохранить действие настройки „{название}“. Обновление отложено. Проверьте настройку в прежней версии». Имя берём из столбца «Назначение», значение и секреты не показываем.

## Какой маршрут применяется

Основание — [TrafficModes](../../../src/crown/modes/TrafficModes.cpp), [группа](../../../include/database/entities/Group.h), [маршрут](../../../include/database/entities/RouteProfile.h) и [правило](../../../include/database/entities/RouteRule.h). Сначала определяем реальный маршрут выбранной группы (`route_id` либо глобальный `current_route_id`), затем его собственный DNS (`customDns` и `dns`) или глобальные настройки. Если ссылка не разрешается, останавливаемся. Нельзя ориентироваться только на переключатель в окне. При выборе режима поверх маршрута группы заранее показать, что изменится, и запросить подтверждение.

| Данные | Использование, правка и текст |
|---|---|
| Управляемые маршруты Crown | Сохранить выбор «Авто», «Умный» или «Белые списки», связь с шаблоном, последнюю рабочую версию `Bypass_Russia` и Списка сервисов маршрутизации. Отличия от последнего шаблона, которые нельзя объяснить настройками Crown, рассматривать как пользовательские правки, не затирать пересборкой. |
| Свои правила и Сервисы маршрутизации | Редактировать в «Маршрутизации». Приоритет Свои правила → Сервисы → базовые правила. В сети с Белыми списками и одноимённом режиме оба слоя выключены по [ADR 0007](../../adr/0007-routing-by-services-and-own-rules.md). У недоступной программы предложить новый путь. Если не загрузился необязательный набор Сервиса в управляемом «Умном» режиме, предупредить и повторить загрузку по [ADR 0012](../../adr/0012-routing-unavailable-rule-set.md). Сбой обязательного набора останавливает запуск. |
| Локальный структурированный маршрут, в том числе маршрут группы | Разрешить просмотр и применение сохранённого маршрута без редактирования. Сохранить порядок, выход по умолчанию, привязки и собственный DNS. Показывать «Действует ваш маршрут из прежней версии. Переключение режима изменит маршрут и может изменить DNS». Отмена сохраняет выбор. Обратный выбор проверенного сохранённого маршрута доступен. |
| Правила `simpleAddressProxy`, `simpleAddressBypass`, `simpleAddressBlock`, `simpleProcessNameProxy`, `simpleProcessNameBypass`, `simpleProcessNameBlock`, `simpleProcessPathProxy`, `simpleProcessPathBypass`, `simpleProcessPathBlock` | Применять явно заданные выходы через VPN, напрямую и блокировку для адреса, имени процесса или пути, сохраняя порядок. Не преобразовывать автоматически в Свои правила. |
| Структурированное `custom`, `endpointPreferredBy` и выход через конкретный профиль | Поддерживать разобранные условия, в том числе инверсию и Wi-Fi, ID выходов, `endpointProfileIDs` и `innerHopEndpointIDs` после проверки всех зависимостей. При неизвестном условии, выходе или недоступном профиле остановить. «Не удалось проверить одно из правил. Сохраните маршрут и проверьте его в прежней версии». |
| `simpleAddressWarpBypass`, `simpleProcessNameWarpBypass`, `simpleProcessPathWarpBypass`, `warp-bypass` и выход WARP | Хранить. «Этот маршрут использует WARP. Перенос изменил бы путь трафика. Оставьте прежнюю версию». |
| `isRaw`, `rawRoute`, `preventModifications` и неразобранные правила | Хранить. «Маршрут задан произвольным JSON. Перед обновлением сохраните копию и настройте поддерживаемый маршрут». |
| `isRemote`, `remoteURL`, `source_gid` и `import_sub_route` | Хранить маршрут и источник без загрузки. Активный удалённый маршрут, включённое автообновление такого маршрута или замена правил из подписки останавливают переход. «Crown больше не загружает собственные маршруты по ссылке или из подписки. Проверьте их в прежней версии». |

Для всех строк разрешён локальный снимок со связями. Перенос через архив требует проверки состава при восстановлении. Внешние ссылки `route` и `remoteroute` не импортируем и не создаём. «Сохраните копию маршрута в прежней версии. В этом выпуске обмен маршрутами по ссылке недоступен».

## Группы, подписки и OTP

- Группы сохраняют ID, URL, архивный статус, состав, порядок, закрепления, выбор, время последнего обновления, лимиты и объявления. Для `front_proxy_id` и `landing_proxy_id` проверяем весь путь, включая циклы. Сохраняем действие без редактора. «Входной и выходной серверы группы можно использовать, но изменить их в этой версии нельзя».
- В параметрах подписки доступны URL, имя, разовое и фоновое обновление, интервал и приоритет интервала провайдера, версии TLS и HTTP, User-Agent и HWID с наследованием общих настроек. Сохраняем эффективное значение на том же Устройстве. Заголовки Своей подписки не должны уйти на чужой хост при перенаправлении.
- Для `SubscriptionOptions` сохраняем прежние фильтры имени, типа и страны, отбор рабочих серверов, удаление дублей, незащищённых, неверных и недоступных записей, проверку URL, сортировку и показ карточки. Сохраняем `auto_clear_unavailable`. Неподдерживаемый тип не становится автоматически «нерабочим». Если фильтр нельзя повторить, блокируем зависимое обновление. «Измените фильтр подписки в прежней версии. Рабочий список сохранён».
- Локальные привязки OTP сохраняем для авторизации в существующих профилях, в том числе в [OpenVPN](../../../src/configs/outbounds/openvpn.cpp) и [OpenConnect](../../../src/configs/outbounds/openconnect.cpp). Не подставлять локальный ID из внешнего ввода. Проверка и экспорт не вырабатывают код и не расходуют счётчик. Если состояние или защита не воспроизводятся, остановить. «Не удалось проверить привязку одноразового кода. Оставьте прежнюю версию, пока не восстановите вход». Менеджер OTP и показ кодов в Трее снимаются.

## Настройки базы

На `4cf0cbad` здесь перечислены 233 ключа [SettingsSchema::buildKeys](../../../src/database/SettingsSchema.cpp), включая отличающиеся от [имён полей](../../../include/database/SettingsValues.h). При просмотре считать пустые структуры и выключенные значения по семантике Qt. Наличие ключа, секрета, отрицательного порта выключенной панели или записи истории само по себе не означает включённую функцию.

### Подключение и запуск

| Назначение | Ключи базы Qt | Решение |
|---|---|---|
| Способ, запоминание и автоподключение | `system_proxy_enabled`, `tun_mode_enabled`, `remember_id`, `remember_enable` | Работает. При конфликте с `connection_method` показать фактическое и запрошенное состояние и попросить выбрать. |
| Права TUN | `disable_win_admin`, `windows_set_admin`, `disable_privilege_req` | Сохранить запрет запроса прав. Если профиль требует повышения всего приложения, остановить. «Права нужны ядру. Проверьте Службу TUN в прежней версии». |
| TUN | `enable_tun_routing`, `vpn_strict_route`, `vpn_auto_redirect`, `vpn_l3_bridge`, `vpn_mtu`, `disable_private_range_bypass`, `vpn_private_ranges`, `vpn_ipv6`, `vpn_tun_ipv4_cidr`, `vpn_tun_ipv6_cidr` | Работает с проверкой возможностей ОС, диапазонов и обходов. В «Настройках» доступны MTU, IPv6 и строгая маршрутизация. |
| Защита при обрыве | `kill_switch` | Работает. Если нельзя воспроизвести блокировку, остановить. «С такими настройками защита при обрыве недоступна. Обновление отложено». |
| Локальный прокси | `disable_mixed_inbound`, `tun_local_proxy`, `inbound_address`, `inbound_socks_port`, `random_inbound_port`, `inbound_auth`, `inbound_user`, `inbound_pass` | Работает с текущим портом или его динамическим выбором. Доступ из LAN требует пароля. «Для доступа с других устройств задайте пароль в прежней версии». |
| Системный прокси | `reset_proxy_on_disable_sp`, `proxy_scheme` | Работает при поддержке прежней схемы и восстановления параметров ОС. «Эту схему прокси нельзя применить. Проверьте системные настройки в прежней версии». |
| Дополнительные входящие подключения | `custom_inbound` | Хранить. Непустой действующий список останавливает переход. «Crown поддерживает штатный локальный прокси. Дополнительные входящие подключения недоступны». |

### Ядро, DNS и маршруты

| Назначение | Ключи базы Qt | Решение |
|---|---|---|
| Стандартный DNS | `remote_dns`, `remote_dns_disable_ipv6`, `direct_dns`, `direct_dns_disable_ipv6`, `remote_dns_history`, `direct_dns_history`, `enable_dns_routing`, `dns_final_out`, `fakedns`, `fakeip_disable_ipv6`, `core_box_underlying_dns` | Работает. Доступны серверы напрямую и через VPN, IPv6, выбор DNS, FakeIP и маршрутизация DNS. |
| Кэш, ответы, стратегии | `dns_cache_capacity`, `dns_disable_cache`, `dns_disable_expire`, `dns_persist_cache`, `dns_reverse_mapping`, `dns_optimistic`, `dns_optimistic_timeout`, `dns_query_timeout`, `dns_use_hosts`, `dns_predefined_enable`, `dns_predefined_rules`, `domain_strategy`, `outbound_domain_strategy` | Работает. Настройки кэша доступны в DNS, остальное применяется как сохранено. |
| Входящий DNS | `core_dns_in_port`, `core_dns_in_lan` | Сохранить штатную локальную работу и заданный локальный порт. Доступ из LAN останавливает переход. «Эта версия не обслуживает DNS для других устройств». |
| DNS JSON | `use_dns_object`, `dns_object` | Хранить. Если выбран, остановить. «Произвольную конфигурацию DNS нельзя применить. Отложите обновление». |
| Профиль и наборы | `current_route_id`, `ruleset_mirror`, `active_routing`, `adblock_enable` | Сохранить действующий маршрут, источник наборов и блокировку рекламы по правилам ниже. Для прежней блокировки рекламы нет отдельного переключателя. |
| Загрузка маршрутов | `route_auto_update`, `route_auto_update_last` | Хранить. Если есть включённое задание для собственного маршрута, остановить. «Автообновление ваших маршрутных профилей больше недоступно». |
| Глобальные правила JSON | `custom_route` | Хранить. При действующем переопределении остановить. «В этой версии нельзя применить ваши глобальные правила JSON». |
| Выход | `exit_through` | Работает для обычного выхода через выбранный сервер. Выход WARP останавливает переход. |
| Регистрация и параметры WARP | `warp_private_key`, `warp_public_key`, `warp_ifc_addrs`, `warp_ep`, `warp_reserved`, `warp_tos_accepted`, `warp_mode`, `warp_amnezia_packets`, `warp_masque_private_key`, `warp_masque_peer_public_key`, `warp_masque_ep`, `warp_masque_ifc_addrs`, `warp_masque_sni`, `warp_masque_http_mode`, `warp_api_hosts`, `warp_api_tls_fragment`, `warp_api_tls_record_fragment`, `warp_api_tls_fragment_fallback_delay`, `warp_finder_node_filter` | Хранить локально без регистрации и обновления. «Управление WARP недоступно. Для подключения через WARP оставьте прежнюю версию». |
| Время | `enable_ntp`, `ntp_server_address`, `ntp_server_port`, `ntp_interval`, `ntp_outbound` | Сохранить параметры встроенного NTP, включая выход. Не отправлять запрос напрямую вместо выбранного прокси. |
| Дополнительные API ядра | `core_box_clash_api`, `core_box_clash_listen_addr`, `core_box_clash_api_secret`, `core_box_api_port`, `core_box_api_secret` | Хранить. Если включена публикация Clash API или веб-панели, остановить. «Панель ядра и Clash API недоступны. Проверьте подключённые приложения». |

### Транспорт, проверки и подписки

| Назначение | Ключи базы Qt | Решение |
|---|---|---|
| Мультиплексирование | `mux_protocol`, `mux_padding`, `mux_mode`, `mux_concurrency`, `mux_max_connections`, `mux_min_streams`, `mux_brutal`, `mux_brutal_up_mbps`, `mux_brutal_down_mbps`, `mux_default_on` | Сохранить точное действие и наследование в профилях, без редактора. |
| Фрагментация и TLS | `fragment_implementation`, `fragment_default_on`, `fragment_size`, `fragment_sleep`, `tls_tricks_default_on`, `tls_spoof`, `tls_spoof_method`, `tls_spoof_default_on`, `skip_cert`, `utlsFingerprint`, `tls_engine`, `use_mozilla_certs` | Сохранить параметры. При отключённой проверке сертификата предупредить. Запрещено ослаблять проверку при переносе. |
| HTTP/2 и QUIC | `h2_idle_timeout`, `h2_keep_alive_period`, `h2_stream_receive_window`, `h2_connection_receive_window`, `h2_max_concurrent_streams`, `quic_initial_packet_size`, `quic_disable_path_mtu_discovery` | Сохранить включая пустые значения и пропущенные поля. |
| Встроенный Xray | `xray_log_level`, `xray_mux_concurrency`, `xray_mux_max_connections`, `xray_mux_xudp_concurrency`, `xray_mux_xudp_proxy_udp443`, `xray_mux_default_on`, `xray_use_system_ca`, `xray_vless_preference`, `xray_geoip_url`, `xray_geosite_url`, `xray_geoip_url_history`, `xray_geosite_url_history` | Сохранить выбор движка, транспорт, доверие к сертификатам и источники данных. Без отдельного редактора. |
| Внешние ядра | `extra_core_paths` | Хранить без запуска. Активная зависимость останавливает переход. |
| Пинги и проверка выхода | `test_url`, `direct_test_url`, `exit_country_lookup`, `exit_lookup_provider`, `url_test_timeout_ms`, `test_concurrent` | Сохранить параметры поддержанных проверок. Не включать запрос определения страны при выключенной настройке. |
| Массовые тесты | `service_check_disabled`, `speed_test_mode`, `speed_test_timeout_ms`, `simple_dl_url`, `compound_test_url`, `compound_test_remove_unavailable`, `compound_test_services`, `compound_test_speed`, `compound_test_service_ids` | Хранить без запуска, сортировки и удаления записей. |
| Подписки | `net_use_proxy`, `net_insecure`, `user_agent2`, `sub_tls_version`, `sub_http_version`, `sub_auto_update`, `sub_respect_server_interval`, `sub_clear`, `sub_show_change_popup`, `sub_send_hwid`, `sub_custom_hwid_params`, `allow_stopping_active_profile`, `sub_announce_seen` | Работают с параметрами группы ниже. Сохранить запрет прямых запросов, HWID, принятые объявления, сообщения и правила обновления. |
| Группа | `current_group` | Сохранить ID и привязки. Столбцы и выделение таблицы остаются для возврата. |

### Приложение и поддержка

| Назначение | Ключи базы Qt | Решение |
|---|---|---|
| Трей и запуск | `disable_tray`, `start_minimal` | Сохранять предпочтения, если окно можно вернуть. При конфликте открыть видимое окно. «Запуск без окна недоступен, пока Трей отключён». |
| Язык и движение | `language`, `ui_animations` | Русский и английский, учесть настройку анимации. Для другого языка предложить выбор. «Этот язык пока недоступен. Выберите русский или английский». |
| Журнал | `log_level`, `log_exclude_regex`, `max_log_line`, `log_font_family`, `log_font_size`, `log_file_level` | Сохранить уровни и лимит, оформление и фильтры окна хранить для возврата. Копию для поддержки очищать независимо от фильтров. |
| История трафика | `enable_stats`, `traffic_stats_retention_days`, `disable_traffic_aggregation` | Сохранить историю и выбор учёта с прежним сроком хранения. Без полной панели графиков. |
| Оформление Qt | `main_window_geometry`, `theme`, `font`, `font_size`, `mw_size`, `routing_settings_size`, `splitter_state`, `stats_tab`, `traffic_graph_hidden`, `traffic_graph_shown`, `traffic_graph_hidden_dirs`, `traffic_graph_seconds`, `traffic_graph_smooth`, `traffic_graph_extras`, `connection_sort`, `connection_sort_asc`, `connection_column_widths`, `use_custom_icons`, `follow_status_in_taskbar`, `monochrome_tray_icon`, `skip_delete_confirmation`, `show_config_security`, `profile_table_style`, `last_filter_column`, `profile_column_order` | Хранить для возврата. «Оформление таблиц и окон Классического интерфейса осталось в копии. Тему Crown можно выбрать в настройках». |
| Обновление приложения | `allow_beta_update` | Сохранить канал с учётом настроек Crown. Не переключать на preview автоматически. |
| Ассоциации | `url_scheme_mirror`, `url_scheme_auto_register`, `file_assoc_mirror`, `file_assoc_auto_register` | Сохранить выбор для поддерживаемых ссылок и файлов. Регистрацию ОС проверять отдельно после согласия, не перехватывать чужие схемы. |
| Сочетания клавиш | `shortcuts`, `hk_mw`, `hk_group`, `hk_route`, `hk_spmenu`, `hk_toggle`, `hk_startstop`, `hk_tun` | См. [действия](scope-actions.md). Сохранять все назначения для возврата, активировать только поддержанные. |
| Удалённый API Throne | `remote_api_enable`, `remote_api_lan`, `remote_api_admin_lan`, `remote_api_port`, `remote_api_key`, `remote_api_allow` | Хранить. При включении остановить переход даже для локального адреса. См. [автоматизацию](scope-automation.md). |
| WebDAV | `webdav_server`, `webdav_user`, `webdav_pass`, `webdav_path`, `webdav_use_proxy` | Хранить на устройстве без подключения. Если пользователь подтвердил зависимость от удалённых копий, остановить. «Копирование через WebDAV недоступно. Сохраните нужный архив локально до обновления». |
| Перенос | `device_id`, `device_name`, `backup_parts` | Сохранить локальную идентичность резервных копий и последний состав архива. Правила переноса см. ниже. |
| История полей привязки | `dial_bind_ifc_history`, `dial_inet4_bind_history`, `dial_inet6_bind_history` | Хранить для возврата. Сами действующие привязки к интерфейсу и адресу проверять в профиле. |

## Состояние Crown и перенос

[Настройки Crown](../../../src/crown/CrownSettings.cpp) хранятся отдельно в `crown.json`. При обновлении на месте сохраняем весь объект, включая неизвестные поля. Проверяем активные зависимости и не используем пустой объект вместо повреждённого файла.

| Назначение | Ключи и решение |
|---|---|
| Первый запуск и вид | Сохранить `onboarding_method_done`, `onboarding_routing_done`, `tray_hint_shown`, `theme`. `advanced_mode` оставить для возврата, без перехода к диалогам Throne. |
| Подключение | `connection_method` остаётся на устройстве. Сохранить `server_choice`, `managed_group`, `managed_profiles`, `managed_auto_selector`, `managed_auto_whitelist_selector`, `managed_auto_tuning` и `auto_learning`. |
| Маршрутизация | Сохранить `traffic_mode`, `managed_route_smart`, `managed_route_whitelist`, `routing_smart_template`, `routing_services`, `routing_service_choices`, `routing_own_rules`, `smart_route_link`, `smart_route_checked_at` и `check_config`. Проверить ID и последнюю рабочую копию до обновления. |
| Импорт и подписки | Сохранить `subscription_defaults_applied`, `subscription_notices`, `import_clipboard_seen`, `import_clipboard_declined`. Не повторять онбординг и предложение из буфера. |
| Обновления | Сохранить `update_dismissed_version`, `update_preview_chosen`, `update_check_auto` и `update_wifi_download`. |
| Поддержка | Сохранить `telemetry_last_log_id` и `telemetry_last_log_t`. Снимок настроек подчиняется отдельным [правилам отправки](../../../src/crown/telemetry/SnapshotLabels.cpp). Неизвестные ключи не отправляем. |

В #299 отдельно проверить `crown.db` и `entity_ids`, `throne_stats.db`, `runner.ini`, HWID, OTP, состояние Tailscale, значки, `repair-journal.json`, `crown/auto-memory.json` и `crown/telemetry/`. При незавершённой «Починке» не выполнять исправления на этапе оценки. При невозможности безопасного восстановления предложить завершить его в совместимом клиенте.

Для переноса читать THRN v1/v2, создавать v2 и поддержать частичное восстановление по [BackupArchive](../../../src/engine/services/BackupArchive.cpp). Учитывать исключения настроек устройства, собственный способ подключения получателя и отдельный выбор OTP. Опыт и очередь Телеметрии остаются локальными. Секреты и файлы идентичности не включать в журнал. Неподдерживаемое содержимое не активировать при восстановлении. Неизвестные поля сохранять без изменения. Локальная копия для возврата должна сохранять и то, что отсутствует в пользовательском архиве.
