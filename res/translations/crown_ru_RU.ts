<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE TS>
<TS version="2.1" language="ru_RU">
<context>
    <name>Crown::AutoSelector</name>
    <message>
        <source>[Auto selector] Every profile is failing and no other one can be built — keeping the core and rechecking.</source>
        <translation>[Автовыбор] Все профили недоступны, а собрать другие нельзя — ядро не перезапускается, профили проверяются снова.</translation>
    </message>
    <message>
        <source>[Auto selector] Every profile is failing, but the last network check found no internet — keeping the current pool.</source>
        <translation>[Автовыбор] Все профили недоступны, но последняя проверка сети нашла «нет интернета» — текущий пул сохраняется.</translation>
    </message>
    <message>
        <source>[Auto selector] Could not read the network of the «Auto» check (%1); ranking by every stored result.</source>
        <translation>[Автовыбор] Не удалось узнать сеть проверки «Авто» (%1) — ранжирование по всем сохранённым результатам.</translation>
    </message>
    <message>
        <source>[Auto selector] Ranking by the results taken since this network appeared %1 s ago.</source>
        <translation>[Автовыбор] Ранжирование по результатам, полученным с появления этой сети %1 с назад.</translation>
    </message>
    <message>
        <source>[Auto selector] The network is new or unknown: no stored result counts, the order is the group&apos;s.</source>
        <translation>[Автовыбор] Сеть новая или неизвестна: сохранённые результаты не учитываются, порядок как в группе.</translation>
    </message>
</context>
<context>
    <name>Crown::ConnectionModel</name>
    <message>
        <source>%1 MB/s</source>
        <translation>%1 МБ/с</translation>
    </message>
    <message>
        <source>%1 KB/s</source>
        <translation>%1 КБ/с</translation>
    </message>
    <message>
        <source>%1 B/s</source>
        <translation>%1 Б/с</translation>
    </message>
    <message>
        <source>The server was not found. Choose another one.</source>
        <translation>Сервер не найден. Выберите другой.</translation>
    </message>
    <message>
        <source>The server&apos;s group is not available.</source>
        <translation>Группа сервера недоступна.</translation>
    </message>
    <message>
        <source>The kill switch is not active, so Crown cannot connect.</source>
        <translation>Kill switch не активен, поэтому Crown не может подключиться.</translation>
    </message>
    <message>
        <source>Crown&apos;s core does not answer. Try again in a few seconds.</source>
        <translation>Ядро Crown не отвечает. Попробуйте ещё раз через несколько секунд.</translation>
    </message>
    <message>
        <source>Another connection is starting or stopping. Try again in a few seconds.</source>
        <translation>Другое подключение ещё запускается или останавливается. Попробуйте ещё раз через несколько секунд.</translation>
    </message>
    <message>
        <source>The kill switch did not let the server&apos;s extra core through.</source>
        <translation>Kill switch не пропустил дополнительное ядро сервера.</translation>
    </message>
    <message>
        <source>The routing rule files are missing.</source>
        <translation>Нет файлов правил маршрутизации.</translation>
    </message>
    <message>
        <source>Crown could not connect.</source>
        <translation>Crown не смог подключиться.</translation>
    </message>
</context>
<context>
    <name>Crown::ManagedRoutes</name>
    <message>
        <source>Close the routing settings of the classic interface first.</source>
        <translation>Сначала закройте настройки маршрутизации в классическом интерфейсе.</translation>
    </message>
    <message>
        <source>Could not create the routing profile &quot;%1&quot;.</source>
        <translation>Не удалось создать профиль маршрутизации «%1».</translation>
    </message>
    <message>
        <source>Could not restore the routing profile &quot;%1&quot;.</source>
        <translation>Не удалось восстановить профиль маршрутизации «%1».</translation>
    </message>
</context>
<context>
    <name>Crown::Repair::Os</name>
    <message>
        <source>Crown could not change the TUN service: %1.</source>
        <translation>Crown не смог изменить службу TUN: %1.</translation>
    </message>
    <message>
        <source>Crown could not read the state of the TUN service: %1.</source>
        <translation>Crown не смог прочитать состояние службы TUN: %1.</translation>
    </message>
    <message>
        <source>The TUN service is installed, but the VPN core still did not get administrator rights through it. The log shows why.</source>
        <translation>Служба TUN установлена, но ядро VPN через неё так и не получило права администратора. Причина — в журнале.</translation>
    </message>
    <message>
        <source>The TUN service is not installed. Reinstall Crown, or connect through the system proxy.</source>
        <translation>Служба TUN не установлена. Переустановите Crown или подключайтесь через системный прокси.</translation>
    </message>
    <message>
        <source>This system has no TUN service: TUN asks for administrator rights when it connects.</source>
        <translation>В этой системе нет службы TUN: права администратора запрашиваются при подключении.</translation>
    </message>
    <message>
        <source>Windows did not let this account change the TUN service. Ask an administrator of this computer to enable the «%1» task in Task Scheduler.</source>
        <translation>Windows не разрешает этой учётной записи менять службу TUN. Попросите администратора этого компьютера включить задачу «%1» в Планировщике заданий.</translation>
    </message>
</context>
<context>
    <name>Crown::TrafficModes</name>
    <message>
        <source>Crown · Smart</source>
        <translation>Crown · Умный</translation>
    </message>
    <message>
        <source>Crown · Whitelists</source>
        <translation>Crown · Белые списки</translation>
    </message>
    <message>
        <source>The routing profile of the smart mode is damaged.</source>
        <translation>Профиль маршрутизации умного режима повреждён.</translation>
    </message>
    <message>
        <source>The routing profile of the whitelist mode is damaged.</source>
        <translation>Профиль маршрутизации режима «Белые списки» повреждён.</translation>
    </message>
    <message>
        <source>Smart</source>
        <translation>Умный</translation>
    </message>
    <message>
        <source>Whitelists</source>
        <translation>Белые списки</translation>
    </message>
    <message>
        <source>Own rules</source>
        <translation>Свои правила</translation>
    </message>
    <message>
        <source>Russian sites go direct, the rest through the VPN.</source>
        <translation>Российские сайты — напрямую, остальные — через VPN.</translation>
    </message>
    <message>
        <source>Everything through the VPN except the local network. For networks where only allowed sites open.</source>
        <translation>Всё через VPN, кроме локальной сети. Для сетей, где открываются только разрешённые сайты.</translation>
    </message>
    <message>
        <source>Your own rules from the classic interface are in effect now. Choose a mode to go back to it.</source>
        <translation>Сейчас действуют свои правила из классического интерфейса. Выберите режим, чтобы вернуться к нему.</translation>
    </message>
    <message>
        <source>Own rules are set in the classic interface.</source>
        <translation>Свои правила задаются в классическом интерфейсе.</translation>
    </message>
    <message>
        <source>Wait until the connection is set up or stopped, then choose the mode.</source>
        <translation>Дождитесь, пока подключение установится или остановится, и выберите режим.</translation>
    </message>
    <message>
        <source>Close the routing settings of the classic interface first.</source>
        <translation>Сначала закройте настройки маршрутизации в классическом интерфейсе.</translation>
    </message>
    <message>
        <source>Close the group settings of the classic interface first.</source>
        <translation>Сначала закройте настройки группы в классическом интерфейсе.</translation>
    </message>
    <message>
        <source>Could not switch the routing profile.</source>
        <translation>Не удалось переключить профиль маршрутизации.</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::AddPage</name>
    <message>
        <source>Add a server</source>
        <translation>Добавить сервер</translation>
    </message>
    <message>
        <source>The format is detected by itself: a subscription, a server link or a config.</source>
        <translation>Формат определится сам: подписка, ссылка на сервер или конфигурация.</translation>
    </message>
    <message>
        <source>You can also drag a file or a picture with a QR code into this window.</source>
        <translation>Можно просто перетащить файл или картинку с QR-кодом в это окно.</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::AddWays</name>
    <message>
        <source>Paste from the clipboard</source>
        <translation>Вставить из буфера обмена</translation>
    </message>
    <message>
        <source>A copied subscription or server link</source>
        <translation>Скопированная ссылка на подписку или сервер</translation>
    </message>
    <message>
        <source>QR code on the screen</source>
        <translation>QR-код с экрана</translation>
    </message>
    <message>
        <source>Finds a QR code on the screen or in a picture</source>
        <translation>Найдём QR-код на экране или на картинке</translation>
    </message>
    <message>
        <source>Enter a link</source>
        <translation>Ввести ссылку</translation>
    </message>
    <message>
        <source>Type or paste it yourself</source>
        <translation>Набрать или вставить самому</translation>
    </message>
    <message>
        <source>Open a file</source>
        <translation>Открыть файл</translation>
    </message>
    <message>
        <source>A config, a WireGuard .conf or a picture with a QR code</source>
        <translation>Конфигурация, WireGuard .conf или картинка с QR-кодом</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ClassicScreens</name>
    <message>
        <source>Routes and rules</source>
        <translation>Маршруты и правила</translation>
    </message>
    <message>
        <source>Route profiles and their rules</source>
        <translation>Маршрутные профили и их правила</translation>
    </message>
    <message>
        <source>DNS</source>
        <translation>DNS</translation>
    </message>
    <message>
        <source>DNS servers, FakeIP, cache</source>
        <translation>DNS-серверы, FakeIP, кэш</translation>
    </message>
    <message>
        <source>Network and TUN</source>
        <translation>Сеть и TUN</translation>
    </message>
    <message>
        <source>Stack, MTU, IPv6, system proxy</source>
        <translation>Стек, MTU, IPv6, системный прокси</translation>
    </message>
    <message>
        <source>Core</source>
        <translation>Ядро</translation>
    </message>
    <message>
        <source>Logging, statistics, Clash API, NTP</source>
        <translation>Журналирование, статистика, Clash API, NTP</translation>
    </message>
    <message>
        <source>Log</source>
        <translation>Журнал</translation>
    </message>
    <message>
        <source>Entries of the app and the core</source>
        <translation>Записи приложения и ядра</translation>
    </message>
    <message>
        <source>Connections and charts</source>
        <translation>Соединения и графики</translation>
    </message>
    <message>
        <source>Live traffic and connections</source>
        <translation>Трафик и соединения в реальном времени</translation>
    </message>
    <message>
        <source>Hotkeys</source>
        <translation>Горячие клавиши</translation>
    </message>
    <message>
        <source>Connect and open the window from the keyboard</source>
        <translation>Подключение и окно с клавиатуры</translation>
    </message>
    <message>
        <source>All classic interface settings</source>
        <translation>Все настройки классического интерфейса</translation>
    </message>
    <message>
        <source>Inbounds, subscriptions and everything else</source>
        <translation>Входящие подключения, подписки и всё остальное</translation>
    </message>
    <message>
        <source>Close &quot;%1&quot; first</source>
        <translation>Сначала закройте окно «%1»</translation>
    </message>
    <message>
        <source>Close the open settings window first</source>
        <translation>Сначала закройте открытое окно настроек</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ConnectPanel</name>
    <message>
        <source>Download</source>
        <translation>Загрузка</translation>
    </message>
    <message>
        <source>Upload</source>
        <translation>Отдача</translation>
    </message>
    <message>
        <source>Connection method</source>
        <translation>Способ подключения</translation>
    </message>
    <message>
        <source>VPN is off</source>
        <translation>VPN выключен</translation>
    </message>
    <message>
        <source>Press the button to connect</source>
        <translation>Нажмите кнопку, чтобы подключиться</translation>
    </message>
    <message>
        <source>Connect</source>
        <translation>Подключить</translation>
    </message>
    <message>
        <source>Add a server to connect</source>
        <translation>Добавьте сервер, чтобы подключиться</translation>
    </message>
    <message>
        <source>Add</source>
        <translation>Добавить</translation>
    </message>
    <message>
        <source>Connecting…</source>
        <translation>Подключение…</translation>
    </message>
    <message>
        <source>Server: %1</source>
        <translation>Сервер: %1</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отменить</translation>
    </message>
    <message>
        <source>Protected</source>
        <translation>Защищено</translation>
    </message>
    <message>
        <source>Connected %1</source>
        <translation>Подключено %1</translation>
    </message>
    <message>
        <source>Disconnect</source>
        <translation>Отключить</translation>
    </message>
    <message>
        <source>Reconnecting…</source>
        <translation>Переподключение…</translation>
    </message>
    <message>
        <source>Restoring the connection</source>
        <translation>Восстанавливаем подключение</translation>
    </message>
    <message>
        <source>Disconnecting…</source>
        <translation>Отключение…</translation>
    </message>
    <message>
        <source>Stopping the connection</source>
        <translation>Останавливаем подключение</translation>
    </message>
    <message>
        <source>Whole computer (TUN)</source>
        <translation>Весь компьютер (TUN)</translation>
    </message>
    <message>
        <source>System proxy</source>
        <translation>Системный прокси</translation>
    </message>
    <message>
        <source>Local proxy only</source>
        <translation>Только локальный прокси</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ConnectionMethod</name>
    <message>
        <source>Crown did not get administrator rights. The log shows why.</source>
        <translation>Crown не получил права администратора. Причина — в журнале.</translation>
    </message>
    <message>
        <source>Permission was not given. You can connect through the system proxy.</source>
        <translation>Разрешение не выдано. Можно подключиться через системный прокси.</translation>
    </message>
    <message>
        <source>TUN is busy</source>
        <translation>TUN занят</translation>
    </message>
    <message>
        <source>A background Crown (PID %1) already uses TUN on this computer. Stop it, or connect through the system proxy.</source>
        <translation>Фоновый Crown (PID %1) уже использует TUN на этом компьютере. Остановите его или подключитесь через системный прокси.</translation>
    </message>
    <message>
        <source>Close</source>
        <translation>Закрыть</translation>
    </message>
    <message>
        <source>Use the system proxy</source>
        <translation>Использовать системный прокси</translation>
    </message>
    <message>
        <source>The permission was given, but the VPN core still did not get administrator rights. The log shows why.</source>
        <translation>Разрешение выдано, но ядро VPN всё равно не получило права администратора. Причина — в журнале.</translation>
    </message>
    <message>
        <source>TUN needs administrator rights, and this Windows account cannot give them. Sign in as an administrator, or connect through the system proxy.</source>
        <translation>Для TUN нужны права администратора, а эта учётная запись Windows не может их выдать. Войдите как администратор или подключитесь через системный прокси.</translation>
    </message>
    <message>
        <source>To send all of the computer&apos;s traffic through the VPN, Crown needs administrator rights once. Windows will ask to confirm; later connections will not ask.</source>
        <translation>Чтобы весь трафик компьютера шёл через VPN, Crown нужны права администратора один раз. Windows попросит подтвердить, следующие подключения спрашивать не будут.</translation>
    </message>
    <message>
        <source>To send all of the computer&apos;s traffic through the VPN, the VPN core needs administrator rights. The system will ask for your password.</source>
        <translation>Чтобы весь трафик компьютера шёл через VPN, ядру VPN нужны права администратора. Система попросит ваш пароль.</translation>
    </message>
    <message>
        <source>Administrator permission needed once</source>
        <translation>Нужно разрешение администратора один раз</translation>
    </message>
    <message>
        <source>The system proxy needs no rights, but games and some programs will bypass the VPN.</source>
        <translation>Системному прокси права не нужны, но игры и часть программ пойдут мимо VPN.</translation>
    </message>
    <message>
        <source>Allow</source>
        <translation>Разрешить</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ConnectionSettings</name>
    <message>
        <source>Connection method</source>
        <translation>Способ подключения</translation>
    </message>
    <message>
        <source>Whole computer (TUN)</source>
        <translation>Весь компьютер (TUN)</translation>
    </message>
    <message>
        <source>System proxy</source>
        <translation>Системный прокси</translation>
    </message>
    <message>
        <source>Browsers and programs that use the system proxy go through the VPN. Games and some programs go directly.</source>
        <translation>Через VPN идут браузеры и программы, которые используют системный прокси. Игры и часть программ пойдут напрямую.</translation>
    </message>
    <message>
        <source>All of the computer&apos;s traffic goes through the VPN. Works through the Crown service: connecting needs no administrator rights.</source>
        <translation>Через VPN идёт весь трафик компьютера. Работает через службу Crown, права администратора при подключении не нужны.</translation>
    </message>
    <message>
        <source>All of the computer&apos;s traffic goes through the VPN. Before the first connection Crown asks for administrator permission once.</source>
        <translation>Через VPN идёт весь трафик компьютера. Перед первым подключением Crown один раз попросит разрешение администратора.</translation>
    </message>
    <message>
        <source>Start Crown when you sign in</source>
        <translation>Запускать Crown при входе в систему</translation>
    </message>
    <message>
        <source>The window will not open: Crown appears in the tray</source>
        <translation>Окно не откроется: Crown появится в трее</translation>
    </message>
    <message>
        <source>Could not change the autostart: %1</source>
        <translation>Не удалось изменить автозапуск: %1</translation>
    </message>
    <message>
        <source>Connect when Crown starts</source>
        <translation>Подключаться при запуске Crown</translation>
    </message>
    <message>
        <source>The VPN turns on by itself as soon as Crown starts</source>
        <translation>VPN включится сам, как только Crown запустится</translation>
    </message>
    <message>
        <source>Update subscriptions automatically</source>
        <translation>Автообновление подписок</translation>
    </message>
    <message>
        <source>As the provider asks, otherwise once a day</source>
        <translation>Как просит провайдер, иначе раз в сутки</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ConnectionsWindow</name>
    <message>
        <source>Connections and charts</source>
        <translation>Соединения и графики</translation>
    </message>
    <message>
        <source>Connections</source>
        <translation>Соединения</translation>
    </message>
    <message>
        <source>Proxy</source>
        <translation>Прокси</translation>
    </message>
    <message>
        <source>Direct</source>
        <translation>Напрямую</translation>
    </message>
    <message>
        <source>Traffic graph</source>
        <translation>График трафика</translation>
    </message>
    <message>
        <source>Runtime stats</source>
        <translation>Статистика</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::CrownTray</name>
    <message>
        <source>Open Crown</source>
        <translation>Открыть Crown</translation>
    </message>
    <message>
        <source>Exit</source>
        <translation>Выход</translation>
    </message>
    <message>
        <source>Crown is running in the tray</source>
        <translation>Crown работает в трее</translation>
    </message>
    <message>
        <source>Closing the window does not turn the VPN off. Open Crown with its tray icon; you can quit from its menu.</source>
        <translation>VPN не выключается при закрытии окна. Откройте Crown значком в трее, а выйти можно из его меню.</translation>
    </message>
    <message>
        <source>VPN is off</source>
        <translation>VPN выключен</translation>
    </message>
    <message>
        <source>Connecting…</source>
        <translation>Подключение…</translation>
    </message>
    <message>
        <source>Protected</source>
        <translation>Защищено</translation>
    </message>
    <message>
        <source>Protected · %1</source>
        <translation>Защищено · %1</translation>
    </message>
    <message>
        <source>Reconnecting…</source>
        <translation>Переподключение…</translation>
    </message>
    <message>
        <source>Disconnecting…</source>
        <translation>Отключение…</translation>
    </message>
    <message>
        <source>Connect</source>
        <translation>Подключить</translation>
    </message>
    <message>
        <source>Add server…</source>
        <translation>Добавить сервер…</translation>
    </message>
    <message>
        <source>Cancel connection</source>
        <translation>Отменить подключение</translation>
    </message>
    <message>
        <source>Disconnect</source>
        <translation>Отключить</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::HomePage</name>
    <message>
        <source>Home</source>
        <translation>Главная</translation>
    </message>
    <message>
        <source>The connect button, the server and the traffic mode will appear here.</source>
        <translation>Здесь появятся кнопка подключения, сервер и режим трафика.</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::Importer</name>
    <message>
        <source>«%1» could not be opened.</source>
        <translation>Файл «%1» не открывается.</translation>
    </message>
    <message>
        <source>«%1» is larger than 50 MB.</source>
        <translation>Файл «%1» больше 50 МБ.</translation>
    </message>
    <message>
        <source>No QR code was found in «%1».</source>
        <translation>В «%1» не найден QR-код.</translation>
    </message>
    <message>
        <source>«%1» is neither a config nor a picture with a QR code.</source>
        <translation>«%1» — не конфигурация и не картинка с QR-кодом.</translation>
    </message>
    <message>
        <source>The clipboard is empty. Copy a link first</source>
        <translation>Буфер обмена пуст. Сначала скопируйте ссылку</translation>
    </message>
    <message>
        <source>Could not take a screenshot</source>
        <translation>Не удалось сделать снимок экрана</translation>
    </message>
    <message>
        <source>Save the picture with the QR code and open it as a file.</source>
        <translation>Сохраните картинку с QR-кодом и откройте её как файл.</translation>
    </message>
    <message>
        <source>No QR code found</source>
        <translation>QR-код не найден</translation>
    </message>
    <message>
        <source>Open the QR code so that the whole of it is on the screen, then try again.</source>
        <translation>Откройте QR-код так, чтобы он целиком был на экране, и попробуйте снова.</translation>
    </message>
    <message>
        <source>Enter a link</source>
        <translation>Ввести ссылку</translation>
    </message>
    <message>
        <source>A subscription or server link from your VPN service.</source>
        <translation>Ссылка на подписку или на сервер от вашего VPN-сервиса.</translation>
    </message>
    <message>
        <source>Link</source>
        <translation>Ссылка</translation>
    </message>
    <message>
        <source>https://… or vless://…</source>
        <translation>https://… или vless://…</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отмена</translation>
    </message>
    <message>
        <source>Add</source>
        <translation>Добавить</translation>
    </message>
    <message>
        <source>Open a file</source>
        <translation>Открыть файл</translation>
    </message>
    <message>
        <source>Waiting for the previous subscription to load</source>
        <translation>Ждём, пока загрузится предыдущая подписка</translation>
    </message>
    <message>
        <source>This subscription has already been added</source>
        <translation>Эта подписка уже добавлена</translation>
    </message>
    <message>
        <source>These servers have already been added</source>
        <translation>Эти серверы уже добавлены</translation>
    </message>
    <message>
        <source>Add a subscription?</source>
        <translation>Добавить подписку?</translation>
    </message>
    <message>
        <source>Another program asks to add a subscription from the site %1.</source>
        <translation>Другая программа просит добавить подписку с сайта %1.</translation>
    </message>
    <message>
        <source>Another program asks to add the subscription «%1» from the site %2.</source>
        <translation>Другая программа просит добавить подписку «%1» с сайта %2.</translation>
    </message>
    <message>
        <source>Add it only if you trust its source. Nothing is downloaded until you answer.</source>
        <translation>Добавляйте, только если доверяете её источнику. До вашего ответа ничего не скачивается.</translation>
    </message>
    <message>
        <source>Add servers?</source>
        <translation>Добавить серверы?</translation>
    </message>
    <message numerus="yes">
        <source>Another program asks to add %n server(s).</source>
        <translation>
            <numerusform>Другая программа просит добавить %n сервер.</numerusform>
            <numerusform>Другая программа просит добавить %n сервера.</numerusform>
            <numerusform>Другая программа просит добавить %n серверов.</numerusform>
        </translation>
    </message>
    <message>
        <source>Add them only if you trust their source.</source>
        <translation>Добавляйте, только если доверяете их источнику.</translation>
    </message>
    <message>
        <source>Could not add the subscription</source>
        <translation>Не удалось добавить подписку</translation>
    </message>
    <message>
        <source>Loading the subscription…</source>
        <translation>Загружаем подписку…</translation>
    </message>
    <message>
        <source>The subscription is still loading. It is added once it loads</source>
        <translation>Подписка ещё загружается. Она добавится, когда загрузится</translation>
    </message>
    <message>
        <source>My servers</source>
        <translation>Мои серверы</translation>
    </message>
    <message>
        <source>Could not add the servers</source>
        <translation>Не удалось добавить серверы</translation>
    </message>
    <message>
        <source>Add from the clipboard?</source>
        <translation>Добавить из буфера обмена?</translation>
    </message>
    <message>
        <source>The clipboard holds a subscription link (%1).</source>
        <translation>В буфере обмена ссылка на подписку (%1).</translation>
    </message>
    <message numerus="yes">
        <source>The clipboard holds %n server(s).</source>
        <translation>
            <numerusform>В буфере обмена %n сервер.</numerusform>
            <numerusform>В буфере обмена %n сервера.</numerusform>
            <numerusform>В буфере обмена %n серверов.</numerusform>
        </translation>
    </message>
    <message>
        <source>Not now</source>
        <translation>Не сейчас</translation>
    </message>
    <message>
        <source>This can take up to two minutes.</source>
        <translation>Это может занять до двух минут.</translation>
    </message>
    <message>
        <source>OK</source>
        <translation>ОК</translation>
    </message>
    <message>
        <source>This is not a VPN service link</source>
        <translation>Это не ссылка VPN-сервиса</translation>
    </message>
    <message>
        <source>It does not look like a link from a VPN service, so nothing was added. Copy the subscription or server link your VPN service gave you.</source>
        <translation>Это не похоже на ссылку VPN-сервиса, поэтому ничего не добавлено. Скопируйте ссылку на подписку или сервер, которую дал ваш VPN-сервис.</translation>
    </message>
    <message>
        <source>A crown:// link was ignored: servers from crown:// links are added in the simple interface, after a confirmation.</source>
        <translation>Ссылка crown:// пропущена: серверы из ссылок crown:// добавляются в простом интерфейсе, после подтверждения.</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::Interfaces</name>
    <message>
        <source>New interface</source>
        <translation>Новый интерфейс</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::LogWindow</name>
    <message>
        <source>Log</source>
        <translation>Журнал</translation>
    </message>
    <message>
        <source>Copy</source>
        <translation>Копировать</translation>
    </message>
    <message>
        <source>Clear</source>
        <translation>Очистить</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ModeCard</name>
    <message>
        <source>Russian sites go direct, the rest through the VPN</source>
        <translation>Российские сайты — напрямую, остальные — через VPN</translation>
    </message>
    <message>
        <source>All traffic through the VPN except the local network</source>
        <translation>Весь трафик через VPN, кроме локальной сети</translation>
    </message>
    <message>
        <source>Set in the classic interface</source>
        <translation>Заданы в классическом интерфейсе</translation>
    </message>
    <message>
        <source>What goes through VPN</source>
        <translation>Что идёт через VPN</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::NavRail</name>
    <message>
        <source>Sections</source>
        <translation>Разделы</translation>
    </message>
    <message>
        <source>Add</source>
        <translation>Добавить</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ProblemBanner</name>
    <message>
        <source>Repair</source>
        <translation>Починить</translation>
    </message>
    <message>
        <source>Hide</source>
        <translation>Скрыть</translation>
    </message>
    <message>
        <source>The server stopped answering</source>
        <translation>Сервер перестал отвечать</translation>
    </message>
    <message>
        <source>Server &quot;%1&quot; stopped answering</source>
        <translation>Сервер «%1» перестал отвечать</translation>
    </message>
    <message>
        <source>VPN is on, but sites may not open through this server.</source>
        <translation>VPN включён, но сайты через этот сервер могут не открываться.</translation>
    </message>
    <message>
        <source>Change server</source>
        <translation>Сменить сервер</translation>
    </message>
    <message>
        <source>Connection lost</source>
        <translation>Соединение потеряно</translation>
    </message>
    <message>
        <source>VPN went off unexpectedly. Apps go online directly, without VPN.</source>
        <translation>VPN неожиданно отключился. Приложения выходят в сеть напрямую, без VPN.</translation>
    </message>
    <message>
        <source>Connect again</source>
        <translation>Подключить снова</translation>
    </message>
    <message>
        <source>Could not connect</source>
        <translation>Не удалось подключиться</translation>
    </message>
    <message>
        <source>Try again</source>
        <translation>Повторить</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ServerCard</name>
    <message>
        <source>Server</source>
        <translation>Сервер</translation>
    </message>
    <message>
        <source>No servers yet</source>
        <translation>Серверов пока нет</translation>
    </message>
    <message>
        <source>Add one by a link from your VPN service</source>
        <translation>Добавьте его по ссылке от вашего VPN-сервиса</translation>
    </message>
    <message>
        <source>%1 ms</source>
        <translation>%1 мс</translation>
    </message>
    <message>
        <source>Connects, no ping</source>
        <translation>Подключается, пинг не измерить</translation>
    </message>
    <message>
        <source>No answer</source>
        <translation>Нет ответа</translation>
    </message>
    <message>
        <source>Ping not measured yet</source>
        <translation>Задержка ещё не измерена</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ServersPage</name>
    <message>
        <source>Servers</source>
        <translation>Серверы</translation>
    </message>
    <message>
        <source>Your servers and subscriptions will appear here.</source>
        <translation>Здесь появятся ваши серверы и подписки.</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::SettingsPage</name>
    <message>
        <source>Settings</source>
        <translation>Настройки</translation>
    </message>
    <message>
        <source>Connection</source>
        <translation>Подключение</translation>
    </message>
    <message>
        <source>General</source>
        <translation>Общие</translation>
    </message>
    <message>
        <source>Theme</source>
        <translation>Тема</translation>
    </message>
    <message>
        <source>Crown&apos;s crimson palette</source>
        <translation>Малиновая палитра Crown</translation>
    </message>
    <message>
        <source>As in the system</source>
        <translation>Как в системе</translation>
    </message>
    <message>
        <source>Light</source>
        <translation>Светлая</translation>
    </message>
    <message>
        <source>Dark</source>
        <translation>Тёмная</translation>
    </message>
    <message>
        <source>Updates</source>
        <translation>Обновления</translation>
    </message>
    <message>
        <source>Advanced</source>
        <translation>Для опытных</translation>
    </message>
    <message>
        <source>Advanced mode</source>
        <translation>Расширенный режим</translation>
    </message>
    <message>
        <source>Show the technical screens of the classic interface here</source>
        <translation>Показать здесь технические экраны классического интерфейса</translation>
    </message>
    <message>
        <source>Classic interface</source>
        <translation>Классический интерфейс</translation>
    </message>
    <message>
        <source>Only when support asks you to. The next start opens the new interface again.</source>
        <translation>Только по указанию поддержки. При следующем запуске снова откроется новый интерфейс.</translation>
    </message>
    <message>
        <source>Open the classic interface?</source>
        <translation>Открыть классический интерфейс?</translation>
    </message>
    <message>
        <source>Use the classic interface only if support asked you to. Changing settings in it can break the new interface for good: connection, modes and servers will stop working as they should.</source>
        <translation>Пользуйтесь классическим интерфейсом, только если об этом прямо попросила поддержка. Изменение настроек в нём может окончательно сломать новый интерфейс: подключение, режимы и серверы перестанут работать как надо.</translation>
    </message>
    <message>
        <source>The choice is not remembered: the next start opens the new interface.</source>
        <translation>Выбор не запоминается: при следующем запуске откроется новый интерфейс.</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отмена</translation>
    </message>
    <message>
        <source>Open anyway</source>
        <translation>Всё равно открыть</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::SimpleWindow</name>
    <message>
        <source>Home</source>
        <translation>Главная</translation>
    </message>
    <message>
        <source>Servers</source>
        <translation>Серверы</translation>
    </message>
    <message>
        <source>Settings</source>
        <translation>Настройки</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::TrafficModeDialog</name>
    <message>
        <source>Traffic mode</source>
        <translation>Режим трафика</translation>
    </message>
    <message>
        <source>With the VPN on, Crown reconnects to apply the mode.</source>
        <translation>Если VPN включён, Crown переподключится, чтобы применить режим.</translation>
    </message>
    <message>
        <source>Done</source>
        <translation>Готово</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::TrafficModeRow</name>
    <message>
        <source>Traffic mode</source>
        <translation>Режим трафика</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::TransferSettings</name>
    <message>
        <source>Transfer to another computer</source>
        <translation>Перенос на другой компьютер</translation>
    </message>
    <message>
        <source>Save servers and settings to a backup or restore one</source>
        <translation>Сохранить серверы и настройки в резервную копию или восстановить её</translation>
    </message>
    <message>
        <source>Save the servers, subscriptions and settings to a file, then restore it in Crown on the other computer.</source>
        <translation>Сохраните серверы, подписки и настройки в файл, а затем восстановите его в Crown на другом компьютере.</translation>
    </message>
    <message>
        <source>The file holds the keys to your servers: do not share it.</source>
        <translation>В файле ключи от ваших серверов: никому его не передавайте.</translation>
    </message>
    <message>
        <source>Close</source>
        <translation>Закрыть</translation>
    </message>
    <message>
        <source>Restore…</source>
        <translation>Восстановить…</translation>
    </message>
    <message>
        <source>Save…</source>
        <translation>Сохранить…</translation>
    </message>
    <message>
        <source>Save a backup</source>
        <translation>Сохранить резервную копию</translation>
    </message>
    <message>
        <source>Crown backup (*.thrbackup)</source>
        <translation>Резервная копия Crown (*.thrbackup)</translation>
    </message>
    <message>
        <source>Could not save the backup</source>
        <translation>Не удалось сохранить резервную копию</translation>
    </message>
    <message>
        <source>Backup saved: %1</source>
        <translation>Резервная копия сохранена: %1</translation>
    </message>
    <message>
        <source>Restore a backup</source>
        <translation>Восстановить резервную копию</translation>
    </message>
    <message>
        <source>Could not restore the backup</source>
        <translation>Не удалось восстановить резервную копию</translation>
    </message>
    <message>
        <source>Restore the backup?</source>
        <translation>Восстановить резервную копию?</translation>
    </message>
    <message>
        <source>Saved %1.</source>
        <translation>Сохранена %1.</translation>
    </message>
    <message>
        <source>Saved %1 on «%2».</source>
        <translation>Сохранена %1 на «%2».</translation>
    </message>
    <message>
        <source>The servers and settings from the backup replace the current ones; this cannot be undone. The VPN turns off, and Crown restarts to finish.</source>
        <translation>Серверы и настройки из копии заменят текущие, отменить это нельзя. VPN выключится, и Crown перезапустится, чтобы закончить.</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отмена</translation>
    </message>
    <message>
        <source>Restore</source>
        <translation>Восстановить</translation>
    </message>
    <message>
        <source>OK</source>
        <translation>ОК</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::UpdateSettings</name>
    <message>
        <source>Check for updates</source>
        <translation>Проверить обновления</translation>
    </message>
    <message>
        <source>Check automatically</source>
        <translation>Проверять автоматически</translation>
    </message>
    <message>
        <source>When Crown starts and twice a day</source>
        <translation>При запуске Crown и дважды в день</translation>
    </message>
    <message>
        <source>Pre-release versions</source>
        <translation>Предварительные версии</translation>
    </message>
    <message>
        <source>Also offer versions of the preview channel</source>
        <translation>Также предлагать версии канала preview</translation>
    </message>
    <message>
        <source>preview</source>
        <translation>preview</translation>
    </message>
    <message>
        <source>stable</source>
        <translation>stable</translation>
    </message>
    <message>
        <source>Crown development build · %1 channel</source>
        <translation>Crown, сборка для разработки · канал %1</translation>
    </message>
    <message>
        <source>Crown %1 · %2 channel</source>
        <translation>Crown %1 · канал %2</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::UpdateUi</name>
    <message>
        <source>Crown %1 is available (preview)</source>
        <translation>Доступна Crown %1 (предварительная версия)</translation>
    </message>
    <message>
        <source>Crown %1 is available</source>
        <translation>Доступна Crown %1</translation>
    </message>
    <message>
        <source>A preview version can have bugs.</source>
        <translation>Предварительная версия может содержать ошибки.</translation>
    </message>
    <message>
        <source>Crown closes, installs the update and starts again. Windows asks for administrator rights.</source>
        <translation>Crown закроется, установит обновление и запустится снова. Windows запросит права администратора.</translation>
    </message>
    <message>
        <source>Crown downloads the archive and checks it. Then replace Crown with its contents yourself.</source>
        <translation>Crown скачает архив и проверит его. Затем замените Crown его содержимым сами.</translation>
    </message>
    <message>
        <source>Crown downloads the update, checks it, replaces its files and starts again.</source>
        <translation>Crown скачает обновление, проверит его, заменит свои файлы и запустится снова.</translation>
    </message>
    <message>
        <source>Later</source>
        <translation>Позже</translation>
    </message>
    <message>
        <source>Update</source>
        <translation>Обновить</translation>
    </message>
    <message>
        <source>Download</source>
        <translation>Скачать</translation>
    </message>
    <message>
        <source>OK</source>
        <translation>ОК</translation>
    </message>
    <message>
        <source>The update was not installed</source>
        <translation>Обновление не установлено</translation>
    </message>
    <message>
        <source>Quit Crown, unpack the archive and move Crown.app to Applications in place of the old one.</source>
        <translation>Закройте Crown, распакуйте архив и перенесите Crown.app в «Программы» вместо старого.</translation>
    </message>
    <message>
        <source>Quit Crown, unpack the archive and replace the files of the Crown folder with the ones from it.</source>
        <translation>Закройте Crown, распакуйте архив и замените файлы в папке Crown файлами из него.</translation>
    </message>
    <message>
        <source>The archive matches the release&apos;s checksum and is saved as %1.</source>
        <translation>Архив совпал с контрольной суммой релиза и сохранён в %1.</translation>
    </message>
    <message>
        <source>The update is downloaded</source>
        <translation>Обновление скачано</translation>
    </message>
    <message>
        <source>Open folder</source>
        <translation>Открыть папку</translation>
    </message>
    <message>
        <source>Checking for updates…</source>
        <translation>Проверяем обновления…</translation>
    </message>
    <message>
        <source>Downloading Crown %1…</source>
        <translation>Скачиваем Crown %1…</translation>
    </message>
    <message>
        <source>Installing Crown %1…</source>
        <translation>Устанавливаем Crown %1…</translation>
    </message>
    <message>
        <source>Development build</source>
        <translation>Сборка для разработки</translation>
    </message>
    <message>
        <source>Version %1 · Crown %2 is available</source>
        <translation>Версия %1 · доступна Crown %2</translation>
    </message>
    <message>
        <source>Version %1</source>
        <translation>Версия %1</translation>
    </message>
    <message>
        <source>Could not check for updates: %1</source>
        <translation>Не удалось проверить обновления: %1</translation>
    </message>
    <message>
        <source>Crown is up to date</source>
        <translation>Установлена последняя версия Crown</translation>
    </message>
    <message>
        <source>This build does not check for updates</source>
        <translation>Эта сборка не проверяет обновления</translation>
    </message>
    <message>
        <source>Crown update</source>
        <translation>Обновление Crown</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::WelcomePane</name>
    <message>
        <source>Where do I get a link?</source>
        <translation>Где взять ссылку?</translation>
    </message>
    <message>
        <source>Your VPN service gives it after you sign up or pay: in your account on its website, in a Telegram bot or in an email. Copy it, and the app will offer to add it. A file or a picture with a QR code can be dragged into this window.</source>
        <translation>Её даёт ваш VPN-сервис после регистрации или оплаты: в личном кабинете на сайте, в Telegram-боте или в письме. Скопируйте её — приложение само предложит добавить. Файл или картинку с QR-кодом можно перетащить в это окно.</translation>
    </message>
    <message>
        <source>Welcome</source>
        <translation>Добро пожаловать</translation>
    </message>
    <message>
        <source>To connect, add a server. The quickest way is a link from your VPN service.</source>
        <translation>Чтобы подключиться, добавьте сервер. Быстрее всего — по ссылке от вашего VPN-сервиса.</translation>
    </message>
</context>
<context>
    <name>Crown::Update::Updater</name>
    <message>
        <source>Could not save the update to %1</source>
        <translation>Не удалось сохранить обновление в %1</translation>
    </message>
    <message>
        <source>This build does not check for updates</source>
        <translation>Эта сборка не проверяет обновления</translation>
    </message>
    <message>
        <source>Could not create the folder %1</source>
        <translation>Не удалось создать папку %1</translation>
    </message>
    <message>
        <source>The download has %1 bytes instead of %2</source>
        <translation>Скачано %1 байт вместо %2</translation>
    </message>
    <message>
        <source>Could not read the download</source>
        <translation>Не удалось прочитать скачанный файл</translation>
    </message>
    <message>
        <source>The downloaded file does not match the checksum of the release</source>
        <translation>Скачанный файл не совпадает с контрольной суммой релиза</translation>
    </message>
    <message>
        <source>Crown could not replace all of its files and could not put the old ones back. Quit Crown and unpack %1 over it; the log says where the old files are.</source>
        <translation>Crown не смог заменить все свои файлы и вернуть старые. Закройте Crown и распакуйте %1 поверх него. Где лежат старые файлы, написано в журнале.</translation>
    </message>
    <message>
        <source>The update was installed, but not over this copy of Crown: start the installed Crown</source>
        <translation>Обновление установлено, но не поверх этой копии Crown: запустите установленный Crown</translation>
    </message>
    <message>
        <source>The installer could not start</source>
        <translation>Установщик не смог запуститься</translation>
    </message>
    <message>
        <source>The installation was cancelled</source>
        <translation>Установка отменена</translation>
    </message>
    <message>
        <source>The installer stopped with code %1</source>
        <translation>Установщик завершился с кодом %1</translation>
    </message>
    <message>
        <source>Could not start the installer (error %1)</source>
        <translation>Не удалось запустить установщик (ошибка %1)</translation>
    </message>
</context>
</TS>
