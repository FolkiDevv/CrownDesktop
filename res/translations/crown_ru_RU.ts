<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE TS>
<TS version="2.1" language="ru_RU">
<context>
    <name>Crown::AutoMode</name>
    <message>
        <source>Whitelists</source>
        <translation>Белые списки</translation>
    </message>
</context>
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
    <name>Crown::Connection</name>
    <message>
        <source>[Crown] The core did not take the start settings (%1); the managed «Auto» runs with the settings of the classic interface.</source>
        <translation>[Crown] Ядро не приняло настройки запуска (%1): управляемый «Авто» работает с настройками классического интерфейса.</translation>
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
        <source>TUN needs administrator rights, and Crown&apos;s core does not have them now. Try again: Crown will ask for them.</source>
        <translation>Для TUN нужны права администратора, а у ядра Crown их сейчас нет. Повторите попытку: Crown предложит их вернуть.</translation>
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
    <name>Crown::Managed</name>
    <message>
        <source>Crown · service</source>
        <translation>Crown · служебная</translation>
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
    <name>Crown::Routing</name>
    <message>
        <source>Games and launchers</source>
        <translation>Игры и лаунчеры</translation>
    </message>
    <message>
        <source>Popular games</source>
        <translation>Популярные игры</translation>
    </message>
    <message>
        <source>AI services</source>
        <translation>Нейросети</translation>
    </message>
    <message>
        <source>store, sign-in and downloads</source>
        <translation>магазин, вход и загрузки</translation>
    </message>
    <message>
        <source>game traffic by process name</source>
        <translation>сама игра, по имени процесса</translation>
    </message>
    <message>
        <source>Messaging and voice channels</source>
        <translation>Мессенджер и голосовые каналы</translation>
    </message>
    <message>
        <source>Messaging</source>
        <translation>Мессенджер</translation>
    </message>
    <message>
        <source>Video goes direct, service addresses through the VPN</source>
        <translation>Видео напрямую, служебные адреса — через VPN</translation>
    </message>
    <message>
        <source>ChatGPT, Claude, Gemini and others</source>
        <translation>ChatGPT, Claude, Gemini и другие</translation>
    </message>
    <message>
        <source>Twitch video</source>
        <translation>Видео Twitch</translation>
    </message>
    <message>
        <source>%1 service addresses</source>
        <translation>Служебные адреса %1</translation>
    </message>
    <message>
        <source>Own rules: programs direct</source>
        <translation>Свои правила: программы напрямую</translation>
    </message>
    <message>
        <source>Own rules: programs through the VPN</source>
        <translation>Свои правила: программы через VPN</translation>
    </message>
    <message>
        <source>Own rules: program folders direct</source>
        <translation>Свои правила: папки программ напрямую</translation>
    </message>
    <message>
        <source>Own rules: program folders through the VPN</source>
        <translation>Свои правила: папки программ через VPN</translation>
    </message>
    <message>
        <source>Own rules: sites direct</source>
        <translation>Свои правила: сайты напрямую</translation>
    </message>
    <message>
        <source>Own rules: sites through the VPN</source>
        <translation>Свои правила: сайты через VPN</translation>
    </message>
    <message>
        <source>Service: %1</source>
        <translation>Сервис: %1</translation>
    </message>
</context>
<context>
    <name>Crown::Routing::RoutingSettings</name>
    <message>
        <source>This service is no longer in the list.</source>
        <translation>Этого сервиса больше нет в списке.</translation>
    </message>
    <message>
        <source>Choose the program&apos;s file.</source>
        <translation>Выберите файл программы.</translation>
    </message>
    <message>
        <source>There are too many own rules. Remove some first.</source>
        <translation>Своих правил слишком много. Сначала удалите ненужные.</translation>
    </message>
    <message>
        <source>Enter a site&apos;s address, such as example.com.</source>
        <translation>Введите адрес сайта, например example.com.</translation>
    </message>
    <message>
        <source>This rule is no longer in the list.</source>
        <translation>Этого правила больше нет в списке.</translation>
    </message>
</context>
<context>
    <name>Crown::Servers</name>
    <message>
        <source>Unnamed server</source>
        <translation>Сервер без имени</translation>
    </message>
</context>
<context>
    <name>Crown::Servers::ServerChoice</name>
    <message>
        <source>There are no servers yet.</source>
        <translation>Серверов пока нет.</translation>
    </message>
    <message>
        <source>Crown · Auto</source>
        <translation>Crown · Авто</translation>
    </message>
    <message>
        <source>Crown · Auto · whitelists</source>
        <translation>Crown · Авто · белые списки</translation>
    </message>
    <message>
        <source>Crown could not set up «Auto»: %1</source>
        <translation>Не удалось настроить «Авто»: %1</translation>
    </message>
    <message>
        <source>This country has no server Crown can choose from.</source>
        <translation>В этой стране не осталось серверов, из которых можно выбрать.</translation>
    </message>
    <message>
        <source>Crown · %1</source>
        <translation>Crown · %1</translation>
    </message>
    <message>
        <source>Crown could not set up the country: %1</source>
        <translation>Не удалось настроить страну: %1</translation>
    </message>
    <message>
        <source>The server was deleted.</source>
        <translation>Сервер удалён.</translation>
    </message>
    <message>
        <source>Auto</source>
        <translation>Авто</translation>
    </message>
</context>
<context>
    <name>Crown::Subscriptions</name>
    <message>
        <source>%1 TB</source>
        <translation>%1 ТБ</translation>
    </message>
    <message>
        <source>%1 GB</source>
        <translation>%1 ГБ</translation>
    </message>
    <message>
        <source>%1 MB</source>
        <translation>%1 МБ</translation>
    </message>
    <message>
        <source>%1 KB</source>
        <translation>%1 КБ</translation>
    </message>
    <message>
        <source>Unlimited traffic</source>
        <translation>Трафик без ограничений</translation>
    </message>
    <message>
        <source>%1 left of %2</source>
        <translation>Осталось %1 из %2</translation>
    </message>
    <message>
        <source>Unlimited</source>
        <translation>Без ограничений</translation>
    </message>
    <message>
        <source>%1 left</source>
        <translation>Осталось %1</translation>
    </message>
    <message>
        <source>Ended on %1</source>
        <translation>Закончилась %1</translation>
    </message>
    <message numerus="yes">
        <source>Valid until %1, %n day(s) left</source>
        <translation>
            <numerusform>Действует до %1, осталось %n день</numerusform>
            <numerusform>Действует до %1, осталось %n дня</numerusform>
            <numerusform>Действует до %1, осталось %n дней</numerusform>
        </translation>
    </message>
    <message>
        <source>daily</source>
        <translation>ежедневно</translation>
    </message>
    <message numerus="yes">
        <source>every %n h</source>
        <translation>
            <numerusform>каждый %n ч</numerusform>
            <numerusform>каждые %n ч</numerusform>
            <numerusform>каждые %n ч</numerusform>
        </translation>
    </message>
    <message numerus="yes">
        <source>every %n min</source>
        <translation>
            <numerusform>каждую %n мин</numerusform>
            <numerusform>каждые %n мин</numerusform>
            <numerusform>каждые %n мин</numerusform>
        </translation>
    </message>
    <message>
        <source>Later</source>
        <translation>Позже</translation>
    </message>
    <message>
        <source>Check again</source>
        <translation>Проверить снова</translation>
    </message>
    <message>
        <source>More</source>
        <translation>Подробнее</translation>
    </message>
    <message>
        <source>Hide the message</source>
        <translation>Скрыть сообщение</translation>
    </message>
    <message>
        <source>Got it</source>
        <translation>Понятно</translation>
    </message>
    <message>
        <source>Account</source>
        <translation>Личный кабинет</translation>
    </message>
    <message>
        <source>Support</source>
        <translation>Поддержка</translation>
    </message>
    <message>
        <source>Message from %1</source>
        <translation>Сообщение от %1</translation>
    </message>
    <message>
        <source>The %1 subscription has ended</source>
        <translation>Подписка %1 закончилась</translation>
    </message>
    <message>
        <source>It ended on %1. Renew it: when you come back to Crown, the subscription is checked by itself.</source>
        <translation>Срок закончился %1. Продлите её — когда вернётесь в Crown, подписка проверится сама.</translation>
    </message>
    <message>
        <source>Renew it: when you come back to Crown, the subscription is checked by itself.</source>
        <translation>Продлите её — когда вернётесь в Crown, подписка проверится сама.</translation>
    </message>
    <message>
        <source>No traffic left in %1</source>
        <translation>Трафик подписки %1 закончился</translation>
    </message>
    <message>
        <source>Top it up: when you come back to Crown, the subscription is checked by itself.</source>
        <translation>Пополните его — когда вернётесь в Crown, подписка проверится сама.</translation>
    </message>
    <message>
        <source>Device limit in %1</source>
        <translation>Лимит устройств в %1</translation>
    </message>
    <message>
        <source>Every device the subscription allows is in use, so it gave no servers. Free a device in your account.</source>
        <translation>Все устройства, которые разрешает подписка, заняты, поэтому серверов нет. Освободите устройство в личном кабинете.</translation>
    </message>
    <message>
        <source>Every device the subscription allows is in use, so it did not update. The servers of the last update still work.</source>
        <translation>Все устройства, которые разрешает подписка, заняты, поэтому она не обновилась. Серверы из прошлого обновления пока работают.</translation>
    </message>
    <message>
        <source>%1 does not work</source>
        <translation>Подписка %1 не работает</translation>
    </message>
    <message>
        <source>Instead of servers the provider sent a message:</source>
        <translation>Вместо серверов провайдер прислал сообщение:</translation>
    </message>
    <message>
        <source>%1 did not update</source>
        <translation>Подписка %1 не обновилась</translation>
    </message>
    <message>
        <source>The provider sent a message instead of servers. The servers of the last update still work.</source>
        <translation>Провайдер прислал сообщение вместо серверов. Серверы из прошлого обновления пока работают.</translation>
    </message>
    <message>
        <source>The %1 subscription is ending</source>
        <translation>Подписка %1 заканчивается</translation>
    </message>
    <message>
        <source>It ends today. Renew it so the VPN keeps working.</source>
        <translation>Заканчивается сегодня. Продлите её, чтобы VPN не отключился.</translation>
    </message>
    <message numerus="yes">
        <source>%n day(s) left, until %1. Renew it in advance so the VPN keeps working.</source>
        <translation>
            <numerusform>Остался %n день, до %1. Продлите заранее, чтобы VPN не отключился.</numerusform>
            <numerusform>Осталось %n дня, до %1. Продлите заранее, чтобы VPN не отключился.</numerusform>
            <numerusform>Осталось %n дней, до %1. Продлите заранее, чтобы VPN не отключился.</numerusform>
        </translation>
    </message>
    <message>
        <source>Little traffic left in %1</source>
        <translation>В подписке %1 мало трафика</translation>
    </message>
    <message>
        <source>%1 of %2 left. Top it up in advance so the VPN keeps working.</source>
        <translation>Осталось %1 из %2. Пополните заранее, чтобы VPN не отключился.</translation>
    </message>
    <message>
        <source>Top up</source>
        <translation>Пополнить</translation>
    </message>
    <message>
        <source>Renew</source>
        <translation>Продлить</translation>
    </message>
</context>
<context>
    <name>Crown::Telemetry::RemoteChangeText</name>
    <message>
        <source>Settings changed by the administrator</source>
        <translation>Настройки изменены администратором</translation>
    </message>
    <message>
        <source>Administrator</source>
        <translation>Администратор</translation>
    </message>
    <message>
        <source>Applied</source>
        <translation>Применено</translation>
    </message>
    <message>
        <source>Applied in part</source>
        <translation>Применено частично</translation>
    </message>
    <message>
        <source>Rejected</source>
        <translation>Отклонено</translation>
    </message>
    <message>
        <source>Being applied</source>
        <translation>Применяется</translation>
    </message>
    <message>
        <source>Traffic mode</source>
        <translation>Режим трафика</translation>
    </message>
    <message>
        <source>Remote DNS</source>
        <translation>Удалённый DNS</translation>
    </message>
    <message>
        <source>Direct DNS</source>
        <translation>Прямой DNS</translation>
    </message>
    <message>
        <source>MTU</source>
        <translation>MTU</translation>
    </message>
    <message>
        <source>IPv6 in the VPN</source>
        <translation>IPv6 в VPN</translation>
    </message>
    <message>
        <source>Split tunneling</source>
        <translation>Раздельное туннелирование</translation>
    </message>
    <message>
        <source>Subscription auto-update</source>
        <translation>Автообновление подписок</translation>
    </message>
    <message>
        <source>Intelligence</source>
        <translation>Интеллектуальный</translation>
    </message>
    <message>
        <source>Standard</source>
        <translation>Стандартный</translation>
    </message>
    <message>
        <source>Whitelists</source>
        <translation>Белые списки</translation>
    </message>
    <message>
        <source>Selected apps only</source>
        <translation>Только выбранные приложения</translation>
    </message>
    <message>
        <source>Own rules</source>
        <translation>Свои правила</translation>
    </message>
    <message>
        <source>on</source>
        <translation>вкл.</translation>
    </message>
    <message>
        <source>off</source>
        <translation>выкл.</translation>
    </message>
    <message>
        <source>every %1 min</source>
        <translation>каждые %1 мин</translation>
    </message>
    <message>
        <source>%1: %2</source>
        <translation>%1: %2</translation>
    </message>
    <message>
        <source>%1: %2 → %3</source>
        <translation>%1: %2 → %3</translation>
    </message>
    <message>
        <source>Subscription update</source>
        <translation>Обновление подписки</translation>
    </message>
    <message>
        <source>Reconnect</source>
        <translation>Переподключение</translation>
    </message>
    <message>
        <source>Server: automatic choice</source>
        <translation>Сервер: автовыбор</translation>
    </message>
    <message>
        <source>Server: %1</source>
        <translation>Сервер: %1</translation>
    </message>
    <message>
        <source>Repair</source>
        <translation>Починка</translation>
    </message>
    <message>
        <source>The administrator asked for the log</source>
        <translation>Администратор запросил журнал</translation>
    </message>
    <message>
        <source>VPN was off</source>
        <translation>VPN был выключен</translation>
    </message>
    <message>
        <source>VPN is off: applied at the next connection</source>
        <translation>VPN выключен: применится при следующем подключении</translation>
    </message>
    <message>
        <source>not done</source>
        <translation>не выполнено</translation>
    </message>
    <message>
        <source>The mode «Selected apps only» is not available on a computer</source>
        <translation>Режима «Только выбранные приложения» на компьютере нет</translation>
    </message>
    <message>
        <source>%1: not available on a computer</source>
        <translation>%1: на компьютере недоступно</translation>
    </message>
    <message>
        <source>%1: not applied</source>
        <translation>%1: не применено</translation>
    </message>
</context>
<context>
    <name>Crown::TrafficModes</name>
    <message>
        <source>Crown · Whitelists</source>
        <translation>Crown · Белые списки</translation>
    </message>
    <message>
        <source>The routing profile of the whitelist mode is damaged.</source>
        <translation>Профиль маршрутизации режима «Белые списки» повреждён.</translation>
    </message>
    <message>
        <source>Close the routing settings of the classic interface first, then choose the mode again.</source>
        <translation>Сначала закройте настройки маршрутизации классического интерфейса, затем снова выберите режим.</translation>
    </message>
    <message>
        <source>Crown · Standard</source>
        <translation>Crown · Стандартный</translation>
    </message>
    <message>
        <source>The routing profile of Standard mode is damaged.</source>
        <translation>Профиль маршрутизации режима «Стандартный» повреждён.</translation>
    </message>
    <message>
        <source>Intelligence</source>
        <translation>Интеллектуальный</translation>
    </message>
    <message>
        <source>Standard</source>
        <translation>Стандартный</translation>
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
        <source>«Standard» on an ordinary network, «Whitelists» where they are found. Switches by itself.</source>
        <translation>В обычной сети действует «Стандартный». При ограниченном доступе автоматически включаются «Белые списки».</translation>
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
    <name>Crown::Ui::AutoSettings</name>
    <message>
        <source>«Auto» learns from experience</source>
        <translation>«Авто» учится на опыте</translation>
    </message>
    <message>
        <source>Remembers the server that worked in each network and the ones that froze. What it remembers stays on this device.</source>
        <translation>Помнит, какой сервер работал в каждой сети, а какие зависали. Всё, что он запомнил, остаётся на этом устройстве.</translation>
    </message>
    <message>
        <source>This takes effect with the next connection.</source>
        <translation>Подействует со следующего подключения.</translation>
    </message>
    <message>
        <source>Reconnect</source>
        <translation>Переподключиться</translation>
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
        <source>Connection time</source>
        <translation>Время подключения</translation>
    </message>
    <message>
        <source>Disconnected</source>
        <translation>Отключено</translation>
    </message>
    <message>
        <source>Connection lost</source>
        <translation>Связь прервана</translation>
    </message>
    <message>
        <source>Traffic goes directly</source>
        <translation>Трафик идёт напрямую</translation>
    </message>
    <message>
        <source>Connect</source>
        <translation>Подключить</translation>
    </message>
    <message>
        <source>Retry</source>
        <translation>Повторить</translation>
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
        <source>Connected</source>
        <translation>Подключено</translation>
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
</context>
<context>
    <name>Crown::Ui::ConnectionMethod</name>
    <message>
        <source>The system proxy did not turn on: Crown&apos;s local proxy is off in the classic interface.</source>
        <translation>Системный прокси не включился: локальный прокси Crown выключен в классическом интерфейсе.</translation>
    </message>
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
        <source>Crown has the permission, but the VPN core started without administrator rights. Set the TUN service up again: Windows will ask to confirm.</source>
        <translation>Разрешение у Crown есть, но ядро VPN запустилось без прав администратора. Настройте службу TUN заново: Windows попросит подтвердить.</translation>
    </message>
    <message>
        <source>The TUN service did not start</source>
        <translation>Служба TUN не запустилась</translation>
    </message>
    <message>
        <source>Set up again</source>
        <translation>Настроить заново</translation>
    </message>
    <message>
        <source>Starting the TUN service…</source>
        <translation>Запускаем службу TUN…</translation>
    </message>
    <message>
        <source>The TUN service works</source>
        <translation>Служба TUN работает</translation>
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
        <source>Whole computer (TUN)</source>
        <translation>Весь компьютер (TUN)</translation>
    </message>
    <message>
        <source>System proxy</source>
        <translation>Системный прокси</translation>
    </message>
    <message>
        <source>+ Browsers can connect without administrator rights.
− Games and voice calls may bypass the VPN.</source>
        <translation>+ Браузеры подключаются без прав администратора.
− Игры и голосовые звонки могут идти напрямую.</translation>
    </message>
    <message>
        <source>Proxy only</source>
        <translation>Только прокси</translation>
    </message>
    <message>
        <source>+ Choose individual apps without changing system settings.
− Enter the proxy address in each app manually.</source>
        <translation>+ Можно выбрать отдельные программы, не меняя настройки системы.
− Адрес прокси нужно указать в каждой программе вручную.</translation>
    </message>
    <message>
        <source>+ Games and calls work without configuring each app.</source>
        <translation>+ Работает с играми и звонками без настройки приложений.</translation>
    </message>
    <message>
        <source>− Routing rules apply to all apps.</source>
        <translation>− Правила маршрутизации затрагивают все программы.</translation>
    </message>
    <message>
        <source>− Setting up TUN may require administrator rights.</source>
        <translation>− Для настройки TUN могут понадобиться права администратора.</translation>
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
        <source>You are outside the whitelist zone</source>
        <translation>Вы вне зоны белых списков</translation>
    </message>
    <message>
        <source>Turn on «Intelligence»</source>
        <translation>Включить «Интеллектуальный»</translation>
    </message>
    <message>
        <source>Turn on «Standard»</source>
        <translation>Включить «Стандартный»</translation>
    </message>
    <message>
        <source>Add from the clipboard</source>
        <translation>Добавить из буфера обмена</translation>
    </message>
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
        <source>Auto · %1</source>
        <translation>Авто · %1</translation>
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
    <message>
        <source>Auto</source>
        <translation>Авто</translation>
    </message>
    <message>
        <source>Server</source>
        <translation>Сервер</translation>
    </message>
    <message>
        <source>Traffic mode</source>
        <translation>Режим трафика</translation>
    </message>
    <message>
        <source>Intelligence · Whitelists</source>
        <translation>Интеллектуальный · Белые списки</translation>
    </message>
    <message>
        <source>Intelligence · Standard</source>
        <translation>Интеллектуальный · Стандартный</translation>
    </message>
    <message>
        <source>Intelligence · checking the network</source>
        <translation>Интеллектуальный · проверяем сеть</translation>
    </message>
    <message>
        <source>This network opens any sites, and the «Whitelists» mode is on. Click to turn on «Intelligence» or «Standard».</source>
        <translation>Эта сеть открывает любые сайты, а включён режим «Белые списки». Нажмите, чтобы включить «Интеллектуальный» или «Стандартный».</translation>
    </message>
    <message>
        <source>This network opens any sites, and a server for whitelists is chosen. Click to turn on «Intelligence» or «Standard».</source>
        <translation>Эта сеть открывает любые сайты, а выбран сервер для белых списков. Нажмите, чтобы включить «Интеллектуальный» или «Стандартный».</translation>
    </message>
    <message>
        <source>%1 ms</source>
        <translation>%1 мс</translation>
    </message>
    <message>
        <source>Connects</source>
        <translation>Подключается</translation>
    </message>
    <message>
        <source>No answer</source>
        <translation>Нет ответа</translation>
    </message>
    <message>
        <source>My servers</source>
        <translation>Мои серверы</translation>
    </message>
    <message>
        <source>For whitelists</source>
        <translation>Для белых списков</translation>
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
    <message>
        <source>Connection settings</source>
        <translation>Настройки подключения</translation>
    </message>
    <message>
        <source>Quick access</source>
        <translation>Быстрый доступ</translation>
    </message>
    <message>
        <source>Paused</source>
        <translation>Приостановлены</translation>
    </message>
    <message>
        <source>Own rules</source>
        <translation>Свои правила</translation>
    </message>
    <message>
        <source>Add a program or a site</source>
        <translation>Добавить программу или сайт</translation>
    </message>
    <message>
        <source>%1 of %2 active</source>
        <translation>Действуют %1 из %2</translation>
    </message>
    <message>
        <source>%1 of %2 ready</source>
        <translation>Готовы %1 из %2</translation>
    </message>
    <message>
        <source>Local proxy, HTTP and SOCKS5: copy a link. The port is open to the local network.</source>
        <translation>Локальный прокси, HTTP и SOCKS5: скопировать ссылку. Порт открыт в локальную сеть.</translation>
    </message>
    <message>
        <source>Local proxy, HTTP and SOCKS5: copy a link</source>
        <translation>Локальный прокси, HTTP и SOCKS5: скопировать ссылку</translation>
    </message>
    <message>
        <source>Local proxy</source>
        <translation>Локальный прокси</translation>
    </message>
    <message>
        <source>Port turned off</source>
        <translation>Порт выключен</translation>
    </message>
    <message>
        <source>Connection method</source>
        <translation>Способ подключения</translation>
    </message>
    <message>
        <source>Proxy only · %1</source>
        <translation>Только прокси · %1</translation>
    </message>
    <message>
        <source>Only apps configured with this address</source>
        <translation>Только программы с указанным адресом</translation>
    </message>
    <message>
        <source>Rules for all programs</source>
        <translation>Правила для всех программ</translation>
    </message>
    <message>
        <source>Whole computer · TUN</source>
        <translation>Весь компьютер · TUN</translation>
    </message>
    <message>
        <source>System proxy</source>
        <translation>Системный прокси</translation>
    </message>
    <message>
        <source>Programs using the system proxy</source>
        <translation>Программы с системным прокси</translation>
    </message>
    <message>
        <source>Proxy only</source>
        <translation>Только прокси</translation>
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
        <source>Could not read the file</source>
        <translation>Не удалось открыть файл</translation>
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
    <message numerus="yes">
        <source>Subscription added: %n server(s)</source>
        <translation>
            <numerusform>Подписка добавлена: %n сервер</numerusform>
            <numerusform>Подписка добавлена: %n сервера</numerusform>
            <numerusform>Подписка добавлена: %n серверов</numerusform>
        </translation>
    </message>
    <message>
        <source>The subscription did not load, so nothing was added. Check the link and the internet connection, then try again.</source>
        <translation>Подписка не загрузилась, поэтому ничего не добавлено. Проверьте ссылку и интернет и попробуйте снова.</translation>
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
    <message numerus="yes">
        <source>Added %n server(s)</source>
        <translation>
            <numerusform>Добавлен %n сервер</numerusform>
            <numerusform>Добавлено %n сервера</numerusform>
            <numerusform>Добавлено %n серверов</numerusform>
        </translation>
    </message>
    <message>
        <source>Nothing was added.</source>
        <translation>Ничего не добавлено.</translation>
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
        <source>The mode is chosen when you connect</source>
        <translation>Определим режим при подключении</translation>
    </message>
    <message>
        <source>Whitelists found: all traffic through the VPN</source>
        <translation>Найдены белые списки: весь трафик через VPN</translation>
    </message>
    <message>
        <source>Intelligence · Whitelists</source>
        <translation>Интеллектуальный · Белые списки</translation>
    </message>
    <message>
        <source>Intelligence · Standard</source>
        <translation>Интеллектуальный · Стандартный</translation>
    </message>
    <message>
        <source>Ordinary network: Russian sites go direct, the rest through the VPN</source>
        <translation>Обычная сеть: российские сайты — напрямую, остальные — через VPN</translation>
    </message>
    <message>
        <source>No internet in this network yet: checking again</source>
        <translation>В этой сети пока нет интернета: проверяем ещё раз</translation>
    </message>
    <message>
        <source>Checking the network…</source>
        <translation>Проверяем сеть…</translation>
    </message>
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
        <source>Routing</source>
        <translation>Маршрутизация</translation>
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
    <message>
        <source>Repair</source>
        <translation>Починка</translation>
    </message>
    <message>
        <source>Subscription</source>
        <translation>Подписка</translation>
    </message>
    <message>
        <source>Quota not reported</source>
        <translation>Лимит не указан</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::OnboardingPage</name>
    <message>
        <source>Administrator permission is needed once</source>
        <translation>Один раз понадобится разрешение администратора</translation>
    </message>
    <message>
        <source>Games and downloads may go through the VPN too: «Routing» changes that</source>
        <translation>Игры и загрузки тоже могут пойти через VPN — это правится в «Маршрутизации»</translation>
    </message>
    <message>
        <source>Whole computer (TUN)</source>
        <translation>Весь компьютер (TUN)</translation>
    </message>
    <message>
        <source>All of the computer&apos;s traffic goes through the VPN.</source>
        <translation>Через VPN идёт весь трафик компьютера.</translation>
    </message>
    <message>
        <source>Every program works: browsers, messengers, games</source>
        <translation>Работают все программы: браузеры, мессенджеры, игры</translation>
    </message>
    <message>
        <source>Nothing to set up</source>
        <translation>Ничего не нужно настраивать</translation>
    </message>
    <message>
        <source>System proxy</source>
        <translation>Системный прокси</translation>
    </message>
    <message>
        <source>Programs that follow the system&apos;s proxy setting go through the VPN.</source>
        <translation>Через VPN идут программы, которые учитывают настройку прокси в системе.</translation>
    </message>
    <message>
        <source>No administrator rights needed</source>
        <translation>Не нужны права администратора</translation>
    </message>
    <message>
        <source>Games go directly: the ping does not grow</source>
        <translation>Игры идут напрямую: пинг не растёт</translation>
    </message>
    <message>
        <source>Works in browsers, but not in every program</source>
        <translation>Работает в браузерах, но не во всех программах</translation>
    </message>
    <message>
        <source>Discord voice and games go past the VPN</source>
        <translation>Голос в Discord и игры идут мимо VPN</translation>
    </message>
    <message>
        <source>Proxy only</source>
        <translation>Только прокси</translation>
    </message>
    <message>
        <source>Crown waits for connections on this computer and changes nothing in the system.</source>
        <translation>Crown ждёт подключений на этом компьютере и ничего не меняет в системе.</translation>
    </message>
    <message>
        <source>Crown waits for connections at %1 and changes nothing in the system.</source>
        <translation>Crown ждёт подключений на %1 и ничего не меняет в системе.</translation>
    </message>
    <message>
        <source>Crown changes nothing in the system</source>
        <translation>Crown ничего не меняет в системе</translation>
    </message>
    <message>
        <source>You decide which program goes through the VPN</source>
        <translation>Вы сами решаете, какая программа идёт через VPN</translation>
    </message>
    <message>
        <source>Each program has to be set up by hand: enter the proxy address in it</source>
        <translation>Каждую программу нужно настроить вручную: указать в ней адрес прокси</translation>
    </message>
    <message>
        <source>Plus: %1</source>
        <translation>Плюс: %1</translation>
    </message>
    <message>
        <source>Minus: %1</source>
        <translation>Минус: %1</translation>
    </message>
    <message>
        <source>Suits most people</source>
        <translation>Подходит большинству</translation>
    </message>
    <message>
        <source>Step 1 of 2</source>
        <translation>Шаг 1 из 2</translation>
    </message>
    <message>
        <source>How to connect?</source>
        <translation>Как подключаться?</translation>
    </message>
    <message>
        <source>Choose a method. You can change it in the settings at any time.</source>
        <translation>Выберите способ. Его можно поменять в настройках в любой момент.</translation>
    </message>
    <message>
        <source>Connection method</source>
        <translation>Способ подключения</translation>
    </message>
    <message>
        <source>Next</source>
        <translation>Далее</translation>
    </message>
    <message>
        <source>New in Crown</source>
        <translation>Новое в Crown</translation>
    </message>
    <message>
        <source>Step 2 of 2</source>
        <translation>Шаг 2 из 2</translation>
    </message>
    <message>
        <source>New section «Routing»</source>
        <translation>Новый раздел «Маршрутизация»</translation>
    </message>
    <message>
        <source>What goes through the VPN</source>
        <translation>Что идёт через VPN</translation>
    </message>
    <message>
        <source>Crown splits the traffic by itself. Now it is set up like this:</source>
        <translation>Crown сам делит трафик. Сейчас он настроен так:</translation>
    </message>
    <message>
        <source>Russian sites</source>
        <translation>Российские сайты</translation>
    </message>
    <message>
        <source>Banks, public services and marketplaces open as usual</source>
        <translation>Банки, госуслуги, маркетплейсы открываются как обычно</translation>
    </message>
    <message>
        <source>Games and launchers</source>
        <translation>Игры и лаунчеры</translation>
    </message>
    <message>
        <source>Steam, Epic Games, CS2, Dota 2 and others: the ping does not grow, the subscription&apos;s traffic is not spent</source>
        <translation>Steam, Epic Games, CS2, Dota 2 и другие: пинг не растёт, трафик подписки не тратится</translation>
    </message>
    <message>
        <source>Everything else</source>
        <translation>Всё остальное</translation>
    </message>
    <message>
        <source>Sites and programs that need the VPN</source>
        <translation>Сайты и программы, которым нужен VPN</translation>
    </message>
    <message>
        <source>Through the VPN</source>
        <translation>Через VPN</translation>
    </message>
    <message>
        <source>Directly</source>
        <translation>Напрямую</translation>
    </message>
    <message>
        <source>A game lags or a site does not open?</source>
        <translation>Игра лагает или сайт не открывается?</translation>
    </message>
    <message>
        <source>Open the «Routing» section and add the program or the site to your own rules: «Directly» goes past the VPN, «Through the VPN» always through it. A program can be picked from the running ones: on top are those that send the most through the VPN.</source>
        <translation>Откройте раздел «Маршрутизация» и добавьте программу или сайт в свои правила: «Напрямую» — мимо VPN, «Через VPN» — всегда через него. Программу можно выбрать из списка запущенных: сверху те, что больше всего ходят через VPN.</translation>
    </message>
    <message>
        <source>Back</source>
        <translation>Назад</translation>
    </message>
    <message>
        <source>Open «Routing»</source>
        <translation>Открыть «Маршрутизацию»</translation>
    </message>
    <message>
        <source>Done</source>
        <translation>Готово</translation>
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
    <name>Crown::Ui::ProxyAddressRow</name>
    <message>
        <source>Proxy address</source>
        <translation>Адрес прокси</translation>
    </message>
    <message>
        <source>Copy</source>
        <translation>Скопировать</translation>
    </message>
    <message>
        <source>Copy a link to the proxy</source>
        <translation>Скопировать ссылку на прокси</translation>
    </message>
    <message>
        <source>Turn on the local proxy in Connection settings.</source>
        <translation>Включите локальный прокси в настройках подключения.</translation>
    </message>
    <message>
        <source>Link %1 with the login and password copied</source>
        <translation>Ссылка %1 с логином и паролем скопирована</translation>
    </message>
    <message>
        <source>Link %1 copied</source>
        <translation>Ссылка %1 скопирована</translation>
    </message>
    <message>
        <source>HTTP link</source>
        <translation>Ссылка HTTP</translation>
    </message>
    <message>
        <source>SOCKS5 link</source>
        <translation>Ссылка SOCKS5</translation>
    </message>
    <message>
        <source>Address without a scheme</source>
        <translation>Адрес без схемы</translation>
    </message>
    <message>
        <source>Copy the address or a link for HTTP or SOCKS5.</source>
        <translation>Скопируйте адрес или ссылку для HTTP или SOCKS5.</translation>
    </message>
    <message>
        <source>The port is open to the local network: other devices can connect to it too.</source>
        <translation>Порт открыт в локальную сеть: к нему могут подключиться и другие устройства.</translation>
    </message>
    <message>
        <source>Address %1 copied</source>
        <translation>Адрес %1 скопирован</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ProxySettings</name>
    <message>
        <source>Use local proxy</source>
        <translation>Использовать локальный прокси</translation>
    </message>
    <message>
        <source>Require a password for the local proxy</source>
        <translation>Требовать пароль для локального прокси</translation>
    </message>
    <message>
        <source>Only apps with the login and password can use the proxy.</source>
        <translation>Прокси доступен только программам, которым вы указали логин и пароль.</translation>
    </message>
    <message>
        <source>Proxy without a password</source>
        <translation>Прокси без пароля</translation>
    </message>
    <message>
        <source>Any app on this computer can use the VPN and see its exit address.</source>
        <translation>Любая программа на этом компьютере может пользоваться VPN и узнать адрес выхода.</translation>
    </message>
    <message>
        <source>Enable password</source>
        <translation>Включить пароль</translation>
    </message>
    <message>
        <source>Copy</source>
        <translation>Копировать</translation>
    </message>
    <message>
        <source>Copy password</source>
        <translation>Скопировать пароль</translation>
    </message>
    <message>
        <source>Copy login</source>
        <translation>Скопировать логин</translation>
    </message>
    <message>
        <source>Password copied</source>
        <translation>Пароль скопирован</translation>
    </message>
    <message>
        <source>Login copied</source>
        <translation>Логин скопирован</translation>
    </message>
    <message>
        <source>Login</source>
        <translation>Логин</translation>
    </message>
    <message>
        <source>Password</source>
        <translation>Пароль</translation>
    </message>
    <message>
        <source>Show</source>
        <translation>Показать</translation>
    </message>
    <message>
        <source>New password</source>
        <translation>Новый пароль</translation>
    </message>
    <message>
        <source>Update the password in apps that use this proxy.</source>
        <translation>После смены пароля укажите его в программах, которые используют прокси.</translation>
    </message>
    <message>
        <source>This connection method needs the proxy. Switch to TUN to turn it off.</source>
        <translation>Этот способ подключения требует прокси. Чтобы выключить его, выберите TUN.</translation>
    </message>
    <message>
        <source>Set the port and local network access in the classic interface.</source>
        <translation>Порт и доступ из локальной сети можно настроить в классическом интерфейсе.</translation>
    </message>
    <message>
        <source>Crown creates a login and password for apps on this computer. The proxy works while connected.</source>
        <translation>Crown создаст логин и пароль для программ на этом компьютере. Прокси работает при подключении к VPN.</translation>
    </message>
    <message>
        <source>Hide</source>
        <translation>Скрыть</translation>
    </message>
    <message>
        <source>Remove the proxy password?</source>
        <translation>Отключить пароль прокси?</translation>
    </message>
    <message>
        <source>Create a new password?</source>
        <translation>Создать новый пароль?</translation>
    </message>
    <message>
        <source>Any app on this computer will be able to use the VPN and see its exit address. Crown will turn off local network access.</source>
        <translation>Любая программа на этом компьютере сможет пользоваться VPN и узнать адрес выхода. Crown закроет доступ из локальной сети.</translation>
    </message>
    <message>
        <source>Apps using the old password will lose access until you enter the new one.</source>
        <translation>Программы со старым паролем потеряют доступ к прокси, пока вы не укажете новый.</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отмена</translation>
    </message>
    <message>
        <source>Remove password</source>
        <translation>Отключить пароль</translation>
    </message>
    <message>
        <source>Create password</source>
        <translation>Создать пароль</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RemoteHistory</name>
    <message>
        <source>Administrator changes</source>
        <translation>Изменения администратора</translation>
    </message>
    <message>
        <source>No changes yet</source>
        <translation>Изменений пока не было</translation>
    </message>
    <message>
        <source>Close</source>
        <translation>Закрыть</translation>
    </message>
    <message>
        <source>What the administrator of your subscription changed on this computer</source>
        <translation>Что администратор вашей подписки изменил на этом компьютере</translation>
    </message>
    <message>
        <source>Could not read the history of changes</source>
        <translation>Не удалось получить историю изменений</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RepairActions</name>
    <message>
        <source>Open date and time settings</source>
        <translation>Открыть настройки даты и времени</translation>
    </message>
    <message>
        <source>Open network settings</source>
        <translation>Открыть параметры сети</translation>
    </message>
    <message>
        <source>Open VPN settings</source>
        <translation>Открыть параметры VPN</translation>
    </message>
    <message>
        <source>Open proxy settings</source>
        <translation>Открыть параметры прокси</translation>
    </message>
    <message>
        <source>Install the service</source>
        <translation>Установить службу</translation>
    </message>
    <message>
        <source>Open the firewall</source>
        <translation>Открыть брандмауэр</translation>
    </message>
    <message>
        <source>Open «Servers»</source>
        <translation>Открыть «Серверы»</translation>
    </message>
    <message>
        <source>Could not open the system settings</source>
        <translation>Не удалось открыть настройки системы</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RepairDemo</name>
    <message>
        <source>Demonstration: the real checks come in the next version of Crown.</source>
        <translation>Демонстрация: настоящие проверки появятся в следующей версии Crown.</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RepairEntry</name>
    <message>
        <source>Something does not work?</source>
        <translation>Что-то не работает?</translation>
    </message>
    <message>
        <source>«Repair» finds the cause and fixes what it can</source>
        <translation>«Починка» найдёт причину и исправит, что сможет</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RepairPage</name>
    <message>
        <source>Back</source>
        <translation>Назад</translation>
    </message>
    <message>
        <source>Repair</source>
        <translation>Починка</translation>
    </message>
    <message>
        <source>The check is stopped</source>
        <translation>Проверка остановлена</translation>
    </message>
    <message>
        <source>Save report</source>
        <translation>Сохранить отчёт</translation>
    </message>
    <message>
        <source>Send to support</source>
        <translation>Отправить в поддержку</translation>
    </message>
    <message>
        <source>Stopping: putting back the settings «Repair» changed…</source>
        <translation>Останавливаем: возвращаем настройки, изменённые «Починкой»…</translation>
    </message>
    <message>
        <source>Stopping…</source>
        <translation>Останавливаем…</translation>
    </message>
    <message>
        <source>Checking everything VPN depends on…</source>
        <translation>Проверяем всё, от чего зависит работа VPN…</translation>
    </message>
    <message>
        <source>Undoing fixes…</source>
        <translation>Отменяем исправления…</translation>
    </message>
    <message>
        <source>Stop</source>
        <translation>Остановить</translation>
    </message>
    <message>
        <source>Check again</source>
        <translation>Проверить снова</translation>
    </message>
    <message>
        <source>Start the check</source>
        <translation>Начать проверку</translation>
    </message>
    <message>
        <source>Preparing the report…</source>
        <translation>Готовим отчёт…</translation>
    </message>
    <message>
        <source>Sending to support…</source>
        <translation>Отправляем в поддержку…</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RepairReportSave</name>
    <message>
        <source>Could not prepare the report</source>
        <translation>Не удалось подготовить отчёт</translation>
    </message>
    <message>
        <source>A log is already being sent to support</source>
        <translation>Журнал уже отправляется в поддержку</translation>
    </message>
    <message>
        <source>Save report</source>
        <translation>Сохранить отчёт</translation>
    </message>
    <message>
        <source>ZIP archive (*.zip)</source>
        <translation>Архив ZIP (*.zip)</translation>
    </message>
    <message>
        <source>Report saved</source>
        <translation>Отчёт сохранён</translation>
    </message>
    <message>
        <source>Show in folder</source>
        <translation>Показать в папке</translation>
    </message>
    <message>
        <source>Could not save the report: %1</source>
        <translation>Не удалось сохранить отчёт: %1</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RepairTexts</name>
    <message>
        <source>Internet without VPN</source>
        <translation>Интернет без VPN</translation>
    </message>
    <message>
        <source>Whitelists in the network</source>
        <translation>Белые списки в сети</translation>
    </message>
    <message>
        <source>Time on the computer</source>
        <translation>Время на компьютере</translation>
    </message>
    <message>
        <source>Other VPNs and proxy clients</source>
        <translation>Другие VPN и прокси-клиенты</translation>
    </message>
    <message>
        <source>TUN service</source>
        <translation>Служба TUN</translation>
    </message>
    <message>
        <source>System proxy and port</source>
        <translation>Системный прокси и порт</translation>
    </message>
    <message>
        <source>Firewall</source>
        <translation>Брандмауэр</translation>
    </message>
    <message>
        <source>Direct DNS</source>
        <translation>DNS напрямую</translation>
    </message>
    <message>
        <source>Subscription</source>
        <translation>Подписка</translation>
    </message>
    <message>
        <source>Server availability</source>
        <translation>Доступность серверов</translation>
    </message>
    <message>
        <source>DNS through VPN</source>
        <translation>DNS через VPN</translation>
    </message>
    <message>
        <source>Sites through VPN</source>
        <translation>Сайты через VPN</translation>
    </message>
    <message>
        <source>Russian sites directly</source>
        <translation>Российские сайты напрямую</translation>
    </message>
    <message>
        <source>Not checked: no internet</source>
        <translation>Не проверено: нет интернета</translation>
    </message>
    <message>
        <source>Not checked: no working server</source>
        <translation>Не проверено: нет рабочего сервера</translation>
    </message>
    <message>
        <source>Not checked: another VPN is active</source>
        <translation>Не проверено: мешает другой VPN</translation>
    </message>
    <message>
        <source>Not checked: VPN is off. Turn it on and run «Repair» again</source>
        <translation>Не проверено: VPN выключен. Включите его и запустите «Починку» снова</translation>
    </message>
    <message>
        <source>Not checked: VPN did not turn on</source>
        <translation>Не проверено: VPN не включился</translation>
    </message>
    <message>
        <source>Not checked: no subscription added</source>
        <translation>Не проверено: подписка не добавлена</translation>
    </message>
    <message>
        <source>Not checked: the check does not support this kind of DNS server</source>
        <translation>Не проверено: такой тип DNS-сервера проверка не поддерживает</translation>
    </message>
    <message>
        <source>Not checked: could not get the exact time</source>
        <translation>Не проверено: не удалось узнать точное время</translation>
    </message>
    <message>
        <source>Not checked: another check is running</source>
        <translation>Не проверено: идёт другая проверка</translation>
    </message>
    <message>
        <source>Not checked: the check took too long</source>
        <translation>Не проверено: проверка заняла слишком много времени</translation>
    </message>
    <message>
        <source>Not checked: stopped</source>
        <translation>Не проверено: остановлено</translation>
    </message>
    <message>
        <source>Not checked: not needed for the chosen connection method</source>
        <translation>Не проверено: не нужно для выбранного способа подключения</translation>
    </message>
    <message>
        <source>Not checked: not available on this system</source>
        <translation>Не проверено: недоступно в этой системе</translation>
    </message>
    <message>
        <source>Not checked: the Crown TUN service is not running</source>
        <translation>Не проверено: служба Crown для TUN не работает</translation>
    </message>
    <message>
        <source>Not checked: another program took Crown&apos;s port</source>
        <translation>Не проверено: порт Crown занят другой программой</translation>
    </message>
    <message>
        <source>Not checked: the check failed</source>
        <translation>Не проверено: проверка не удалась</translation>
    </message>
    <message>
        <source>No network: the cable is unplugged, Wi‑Fi is off or not connected</source>
        <translation>Нет сети: кабель не подключён, Wi‑Fi выключен или не подключён</translation>
    </message>
    <message>
        <source>There is a network, but no site answers</source>
        <translation>Сеть есть, но ни один сайт не отвечает</translation>
    </message>
    <message>
        <source>Only allowed sites open in this network (whitelists)</source>
        <translation>В этой сети открываются только разрешённые сайты (белые списки)</translation>
    </message>
    <message>
        <source>No whitelists: the network lets any site through</source>
        <translation>Белых списков нет: сеть пропускает любые сайты</translation>
    </message>
    <message>
        <source>The clock is off by more than a minute. With the wrong time VPN may not connect</source>
        <translation>Часы ошибаются больше чем на минуту. С неверным временем VPN может не подключаться</translation>
    </message>
    <message>
        <source>Another program&apos;s VPN adapter is active: it may take the traffic past Crown</source>
        <translation>Активен VPN-адаптер другой программы: он может уводить трафик мимо Crown</translation>
    </message>
    <message>
        <source>Another VPN program is running (Throne or a second Crown)</source>
        <translation>Запущена другая программа для VPN (Throne или второй Crown)</translation>
    </message>
    <message>
        <source>Another program set the system proxy: browsers go through it, not through Crown</source>
        <translation>Системный прокси задала другая программа: браузеры идут через неё, а не через Crown</translation>
    </message>
    <message>
        <source>The system proxy points to a program that is no longer running: sites do not open</source>
        <translation>Системный прокси указывает на программу, которая уже не работает: сайты не открываются</translation>
    </message>
    <message>
        <source>The Crown TUN service is not installed or does not work</source>
        <translation>Служба Crown для TUN не установлена или не работает</translation>
    </message>
    <message>
        <source>The Crown TUN service is stopped</source>
        <translation>Служба Crown для TUN остановлена</translation>
    </message>
    <message>
        <source>Another program took Crown&apos;s local port</source>
        <translation>Локальный порт Crown занят другой программой</translation>
    </message>
    <message>
        <source>A firewall rule blocks Crown</source>
        <translation>Правило брандмауэра блокирует Crown</translation>
    </message>
    <message>
        <source>The DNS server for server addresses does not answer</source>
        <translation>DNS-сервер для адресов серверов не отвечает</translation>
    </message>
    <message>
        <source>The subscription has expired</source>
        <translation>Срок подписки истёк</translation>
    </message>
    <message>
        <source>The subscription traffic is used up</source>
        <translation>Трафик подписки закончился</translation>
    </message>
    <message>
        <source>The subscription has no servers</source>
        <translation>В подписке нет серверов</translation>
    </message>
    <message>
        <source>The subscription ends soon</source>
        <translation>Подписка скоро закончится</translation>
    </message>
    <message>
        <source>The subscription traffic is almost used up</source>
        <translation>Трафик подписки почти закончился</translation>
    </message>
    <message>
        <source>No servers added</source>
        <translation>Серверы не добавлены</translation>
    </message>
    <message>
        <source>No server answers</source>
        <translation>Ни один сервер не отвечает</translation>
    </message>
    <message>
        <source>The current server does not answer</source>
        <translation>Текущий сервер не отвечает</translation>
    </message>
    <message>
        <source>DNS through VPN does not answer</source>
        <translation>DNS через VPN не отвечает</translation>
    </message>
    <message>
        <source>Sites do not open through VPN</source>
        <translation>Сайты не открываются через VPN</translation>
    </message>
    <message>
        <source>Russian sites do not open directly</source>
        <translation>Российские сайты не открываются напрямую</translation>
    </message>
    <message>
        <source>Fixed: switched to a server that answers</source>
        <translation>Исправлено: переключились на отвечающий сервер</translation>
    </message>
    <message>
        <source>Fixed: direct DNS replaced with a DNS from the whitelist</source>
        <translation>Исправлено: DNS напрямую заменён на DNS из белого списка</translation>
    </message>
    <message>
        <source>Fixed: DNS through VPN replaced with another one</source>
        <translation>Исправлено: DNS через VPN заменён на другой</translation>
    </message>
    <message>
        <source>Fixed: the subscription is updated</source>
        <translation>Исправлено: подписка обновлена</translation>
    </message>
    <message>
        <source>Fixed: VPN MTU lowered to 1280</source>
        <translation>Исправлено: MTU VPN снижен до 1280</translation>
    </message>
    <message>
        <source>Fixed: the Crown TUN service is started</source>
        <translation>Исправлено: служба Crown для TUN запущена</translation>
    </message>
    <message>
        <source>Fixed: the stale system proxy is turned off</source>
        <translation>Исправлено: устаревший системный прокси отключён</translation>
    </message>
    <message>
        <source>Fixed: Crown&apos;s port changed to a free one</source>
        <translation>Исправлено: порт Crown сменён на свободный</translation>
    </message>
    <message>
        <source>Fixed</source>
        <translation>Исправлено</translation>
    </message>
    <message numerus="yes">
        <source>%n day(s)</source>
        <translation>
            <numerusform>%n день</numerusform>
            <numerusform>%n дня</numerusform>
            <numerusform>%n дней</numerusform>
        </translation>
    </message>
    <message numerus="yes">
        <source>%n hour(s)</source>
        <translation>
            <numerusform>%n час</numerusform>
            <numerusform>%n часа</numerusform>
            <numerusform>%n часов</numerusform>
        </translation>
    </message>
    <message numerus="yes">
        <source>%n minute(s)</source>
        <translation>
            <numerusform>%n минуту</numerusform>
            <numerusform>%n минуты</numerusform>
            <numerusform>%n минут</numerusform>
        </translation>
    </message>
    <message>
        <source>Internet works: %1 of %2 test addresses answered</source>
        <translation>Интернет работает: ответили %1 из %2 проверочных адресов</translation>
    </message>
    <message>
        <source>The clock is %1 fast. With the wrong time VPN may not connect</source>
        <translation>Часы спешат на %1. С неверным временем VPN может не подключаться</translation>
    </message>
    <message>
        <source>The clock is %1 slow. With the wrong time VPN may not connect</source>
        <translation>Часы отстают на %1. С неверным временем VPN может не подключаться</translation>
    </message>
    <message>
        <source>The time is right</source>
        <translation>Время верное</translation>
    </message>
    <message>
        <source>Other VPNs and proxy clients do not get in the way</source>
        <translation>Другие VPN и прокси-клиенты не мешают</translation>
    </message>
    <message>
        <source>The Crown TUN service is running</source>
        <translation>Служба Crown для TUN работает</translation>
    </message>
    <message>
        <source>The system proxy and Crown&apos;s port are fine</source>
        <translation>Системный прокси и порт Crown в порядке</translation>
    </message>
    <message>
        <source>The firewall does not block Crown</source>
        <translation>Брандмауэр не блокирует Crown</translation>
    </message>
    <message>
        <source>The DNS server answers</source>
        <translation>DNS-сервер отвечает</translation>
    </message>
    <message>
        <source>The subscription ends today</source>
        <translation>Подписка заканчивается сегодня</translation>
    </message>
    <message numerus="yes">
        <source>The subscription ends in %n day(s)</source>
        <translation>
            <numerusform>Подписка закончится через %n день</numerusform>
            <numerusform>Подписка закончится через %n дня</numerusform>
            <numerusform>Подписка закончится через %n дней</numerusform>
        </translation>
    </message>
    <message>
        <source>The subscription is active</source>
        <translation>Подписка действует</translation>
    </message>
    <message numerus="yes">
        <source>None of %n server(s) answers</source>
        <translation>
            <numerusform>Ни один из %n сервера не отвечает</numerusform>
            <numerusform>Ни один из %n серверов не отвечает</numerusform>
            <numerusform>Ни один из %n серверов не отвечает</numerusform>
        </translation>
    </message>
    <message>
        <source>The current server does not answer; servers answering: %1 of %2</source>
        <translation>Текущий сервер не отвечает; серверы отвечают: %1 из %2</translation>
    </message>
    <message>
        <source>Servers answering: %1 of %2, the current one too</source>
        <translation>Серверы отвечают: %1 из %2, текущий тоже</translation>
    </message>
    <message>
        <source>Servers for whitelists answering: %1 of %2</source>
        <translation>Серверы для белых списков отвечают: %1 из %2</translation>
    </message>
    <message>
        <source>Site addresses resolve through VPN</source>
        <translation>Адреса сайтов определяются через VPN</translation>
    </message>
    <message>
        <source>Sites open through VPN (%1 ms)</source>
        <translation>Сайты открываются через VPN (%1 мс)</translation>
    </message>
    <message>
        <source>Russian sites open directly: %1 of %2</source>
        <translation>Российские сайты открываются напрямую: %1 из %2</translation>
    </message>
    <message>
        <source>Problem found</source>
        <translation>Найдена проблема</translation>
    </message>
    <message>
        <source>No problem found</source>
        <translation>Проблем не найдено</translation>
    </message>
    <message>
        <source>Fix undone: the check was stopped</source>
        <translation>Исправление отменено: проверка остановлена</translation>
    </message>
    <message>
        <source>Fixed it ourselves</source>
        <translation>Исправили сами</translation>
    </message>
    <message>
        <source>Cause found</source>
        <translation>Причина найдена</translation>
    </message>
    <message>
        <source>Could not find the cause</source>
        <translation>Причину определить не удалось</translation>
    </message>
    <message>
        <source>The time on the computer is wrong</source>
        <translation>На компьютере неверное время</translation>
    </message>
    <message>
        <source>The problem is not VPN: the computer has no internet</source>
        <translation>Проблема не в VPN: на компьютере нет интернета</translation>
    </message>
    <message>
        <source>Another VPN or VPN program gets in the way</source>
        <translation>Мешает другой VPN или другая программа для VPN</translation>
    </message>
    <message>
        <source>The Crown TUN service does not work</source>
        <translation>Служба Crown для TUN не работает</translation>
    </message>
    <message>
        <source>Another program took Crown&apos;s port</source>
        <translation>Порт Crown занят другой программой</translation>
    </message>
    <message>
        <source>The firewall blocks Crown</source>
        <translation>Брандмауэр блокирует Crown</translation>
    </message>
    <message>
        <source>The subscription has ended</source>
        <translation>Подписка закончилась</translation>
    </message>
    <message>
        <source>The network has whitelists, and the subscription has no servers for them</source>
        <translation>В сети белые списки, а в подписке нет серверов для них</translation>
    </message>
    <message>
        <source>Servers for whitelists do not answer now</source>
        <translation>Серверы для белых списков сейчас не отвечают</translation>
    </message>
    <message>
        <source>The cause is in the report</source>
        <translation>Причина — в отчёте</translation>
    </message>
    <message>
        <source>Turn on setting the date and time automatically in the system settings.</source>
        <translation>Включите автоматическую установку даты и времени в настройках системы.</translation>
    </message>
    <message>
        <source>Check the cable or Wi‑Fi and that the computer is connected to a network.</source>
        <translation>Проверьте кабель или Wi‑Fi и подключение компьютера к сети.</translation>
    </message>
    <message>
        <source>Turn off the other VPN or close the other VPN program (Throne, a second Crown), then connect again.</source>
        <translation>Отключите другой VPN или закройте другую программу для VPN (Throne, второй Crown) и подключитесь снова.</translation>
    </message>
    <message>
        <source>Install the service again, or connect through the system proxy («Settings › Connection method»).</source>
        <translation>Установите службу заново или подключайтесь через системный прокси («Настройки › Способ подключения»).</translation>
    </message>
    <message>
        <source>Close the program that took the port (the report names it), then connect again.</source>
        <translation>Закройте программу, которая заняла порт (она названа в отчёте), и подключитесь снова.</translation>
    </message>
    <message>
        <source>Allow Crown in the firewall settings or remove the rule that blocks it.</source>
        <translation>Разрешите Crown в настройках брандмауэра или удалите правило, которое его блокирует.</translation>
    </message>
    <message>
        <source>Renew the subscription with the VPN service and update it in «Servers».</source>
        <translation>Продлите подписку у VPN-сервиса и обновите её в разделе «Серверы».</translation>
    </message>
    <message>
        <source>Update the subscription in «Servers». If it stays empty, contact the VPN service.</source>
        <translation>Обновите подписку в разделе «Серверы». Если она осталась пустой, обратитесь в VPN-сервис.</translation>
    </message>
    <message>
        <source>Add the subscription link or the servers the VPN service gave you.</source>
        <translation>Добавьте ссылку на подписку или серверы, которые дал VPN-сервис.</translation>
    </message>
    <message>
        <source>Ask the VPN service for a server that works with whitelists, or connect to another network.</source>
        <translation>Попросите у VPN-сервиса сервер, который работает при белых списках, или подключитесь к другой сети.</translation>
    </message>
    <message>
        <source>Probably the VPN service has a problem. Try later or connect to another network.</source>
        <translation>Вероятно, проблема на стороне VPN-сервиса. Попробуйте позже или подключитесь к другой сети.</translation>
    </message>
    <message>
        <source>Probably the VPN service has a problem or the servers are blocked in this network. Update the subscription or try another network.</source>
        <translation>Вероятно, проблема на стороне VPN-сервиса или серверы заблокированы в этой сети. Обновите подписку или попробуйте другую сеть.</translation>
    </message>
    <message>
        <source>Other servers work: choose one of them or «Auto» in «Servers».</source>
        <translation>Другие серверы работают: выберите один из них или «Авто» в разделе «Серверы».</translation>
    </message>
    <message>
        <source>Save the report and send it to your VPN service&apos;s support.</source>
        <translation>Сохраните отчёт и отправьте его в поддержку VPN-сервиса.</translation>
    </message>
    <message>
        <source>Some checks failed, but no known cause explains it. If the problem comes back, save the report and send it to your VPN service&apos;s support.</source>
        <translation>Часть проверок не прошла, но ни одна известная причина этого не объясняет. Если проблема повторяется, сохраните отчёт и отправьте его в поддержку VPN-сервиса.</translation>
    </message>
    <message>
        <source>The checks that ran found no problem; some checks did not run (the reason is next to them). If the problem comes back, save the report and send it to your VPN service&apos;s support.</source>
        <translation>Выполненные проверки проблем не нашли, часть проверок не выполнена (причина указана рядом с ними). Если проблема повторяется, сохраните отчёт и отправьте его в поддержку VPN-сервиса.</translation>
    </message>
    <message>
        <source>All checks passed. If the problem comes back, save the report and send it to your VPN service&apos;s support.</source>
        <translation>Все проверки прошли успешно. Если проблема повторяется, сохраните отчёт и отправьте его в поддержку VPN-сервиса.</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RoutingDialogs</name>
    <message>
        <source>Crown&apos;s core is not running, so only programs seen before are listed.</source>
        <translation>Ядро Crown не запущено, поэтому в списке только программы, замеченные раньше.</translation>
    </message>
    <message>
        <source>The core did not answer, so running programs are not listed.</source>
        <translation>Ядро не ответило, поэтому запущенных программ в списке нет.</translation>
    </message>
    <message>
        <source>%1 B</source>
        <translation>%1 Б</translation>
    </message>
    <message>
        <source>%1 KB</source>
        <translation>%1 КБ</translation>
    </message>
    <message>
        <source>%1 MB</source>
        <translation>%1 МБ</translation>
    </message>
    <message>
        <source>%1 GB</source>
        <translation>%1 ГБ</translation>
    </message>
    <message>
        <source>Its folder changes with updates, so the rule covers the program&apos;s whole folder</source>
        <translation>Папка меняется при обновлении, поэтому правило — на всю папку программы</translation>
    </message>
    <message>
        <source>%1 through VPN</source>
        <translation>%1 через VPN</translation>
    </message>
    <message>
        <source>Running</source>
        <translation>Запущена</translation>
    </message>
    <message>
        <source>Rule updated: %1</source>
        <translation>Правило обновлено: %1</translation>
    </message>
    <message>
        <source>%1: %2</source>
        <translation>%1: %2</translation>
    </message>
    <message>
        <source>Direct</source>
        <translation>Напрямую</translation>
    </message>
    <message>
        <source>Through VPN</source>
        <translation>Через VPN</translation>
    </message>
    <message>
        <source>direct</source>
        <translation>напрямую</translation>
    </message>
    <message>
        <source>through VPN</source>
        <translation>через VPN</translation>
    </message>
    <message>
        <source>Where is «%1» now?</source>
        <translation>Где теперь «%1»?</translation>
    </message>
    <message>
        <source>Add a program</source>
        <translation>Добавить программу</translation>
    </message>
    <message>
        <source>Running programs and those that went online while Crown was on. Those that send the most through the VPN are on top.</source>
        <translation>Запущенные программы и те, что уже выходили в сеть при включённом Crown. Сверху те, что больше всего ходят через VPN.</translation>
    </message>
    <message>
        <source>Where the program goes</source>
        <translation>Куда направить программу</translation>
    </message>
    <message>
        <source>Name or file name</source>
        <translation>Название или имя файла</translation>
    </message>
    <message>
        <source>Search</source>
        <translation>Поиск</translation>
    </message>
    <message>
        <source>Looking for programs…</source>
        <translation>Ищем программы…</translation>
    </message>
    <message>
        <source>Nothing found. A program not in the list can be chosen as a file.</source>
        <translation>Ничего не нашлось. Программу, которой нет в списке, можно выбрать файлом.</translation>
    </message>
    <message>
        <source>Choose a file…</source>
        <translation>Выбрать файл…</translation>
    </message>
    <message>
        <source>Programs (*.exe)</source>
        <translation>Программы (*.exe)</translation>
    </message>
    <message>
        <source>Choose a program</source>
        <translation>Выберите программу</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отмена</translation>
    </message>
    <message>
        <source>No programs yet. Choose the program&apos;s file.</source>
        <translation>Программ пока нет. Выберите файл программы.</translation>
    </message>
    <message>
        <source>Add a site</source>
        <translation>Добавить сайт</translation>
    </message>
    <message>
        <source>The rule covers the site and all its subdomains.</source>
        <translation>Правило действует на сайт и все его поддомены.</translation>
    </message>
    <message>
        <source>Where the site goes</source>
        <translation>Куда направить сайт</translation>
    </message>
    <message>
        <source>Site</source>
        <translation>Сайт</translation>
    </message>
    <message>
        <source>Add</source>
        <translation>Добавить</translation>
    </message>
    <message>
        <source>This does not look like a site&apos;s address. Example: example.com</source>
        <translation>Это не похоже на адрес сайта. Пример: example.com</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RoutingNotice</name>
    <message>
        <source>%1 and %2 more</source>
        <translation>%1 и ещё %2</translation>
    </message>
    <message>
        <source>Rules of «%1» do not apply for now: their list did not download. Crown will retry by itself.</source>
        <translation>Правила «%1» временно не действуют: их список не скачался. Crown повторит загрузку сам.</translation>
    </message>
    <message>
        <source>Rules of some services do not apply for now: %1. Their lists did not download, Crown will retry by itself.</source>
        <translation>Правила некоторых сервисов временно не действуют: %1. Их списки не скачались, Crown повторит загрузку сам.</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::RoutingPage</name>
    <message>
        <source>Not applied for now</source>
        <translation>Временно не действует</translation>
    </message>
    <message>
        <source>The service&apos;s rule list did not download. Until it does, the service&apos;s traffic goes by the other rules; Crown retries by itself, no reconnection needed.</source>
        <translation>Список правил сервиса не скачался. Пока он не скачается, трафик сервиса идёт по остальным правилам. Crown повторит загрузку сам, переподключаться не нужно.</translation>
    </message>
    <message>
        <source>Routing</source>
        <translation>Маршрутизация</translation>
    </message>
    <message>
        <source>Traffic mode</source>
        <translation>Режим трафика</translation>
    </message>
    <message>
        <source>«%1» mode is on</source>
        <translation>Режим «%1» включён</translation>
    </message>
    <message>
        <source>Services</source>
        <translation>Сервисы</translation>
    </message>
    <message>
        <source>Ready-made rules for popular services and games. The list updates by itself.</source>
        <translation>Готовые правила для популярных сервисов и игр. Список обновляется сам.</translation>
    </message>
    <message>
        <source>Own rules</source>
        <translation>Свои правила</translation>
    </message>
    <message>
        <source>For a program or a site that is not in the list. Own rules come before services.</source>
        <translation>Для программы или сайта, которых нет в списке. Свои правила важнее сервисов.</translation>
    </message>
    <message>
        <source>Add a program</source>
        <translation>Добавить программу</translation>
    </message>
    <message>
        <source>Add a site</source>
        <translation>Добавить сайт</translation>
    </message>
    <message>
        <source>In «Whitelists» mode all traffic goes through the VPN. Services and own rules do not apply.</source>
        <translation>В режиме «Белые списки» весь трафик идёт через VPN. Сервисы и свои правила не действуют.</translation>
    </message>
    <message>
        <source>This network has whitelists: all traffic goes through the VPN. Services and own rules apply again in an ordinary network.</source>
        <translation>Сейчас сеть с белыми списками: весь трафик идёт через VPN. Сервисы и свои правила снова начнут действовать в обычной сети.</translation>
    </message>
    <message>
        <source>The list appears once Crown&apos;s core has started.</source>
        <translation>Список появится, когда запустится ядро Crown.</translation>
    </message>
    <message>
        <source>%1 and %2 more</source>
        <translation>%1 и ещё %2</translation>
    </message>
    <message>
        <source>set individually</source>
        <translation>настроены по отдельности</translation>
    </message>
    <message>
        <source>Hide the list: %1</source>
        <translation>Скрыть список: %1</translation>
    </message>
    <message>
        <source>Show the list: %1</source>
        <translation>Показать список: %1</translation>
    </message>
    <message>
        <source>Direct</source>
        <translation>Напрямую</translation>
    </message>
    <message>
        <source>past the VPN</source>
        <translation>мимо VPN</translation>
    </message>
    <message>
        <source>Through VPN</source>
        <translation>Через VPN</translation>
    </message>
    <message>
        <source>Mode</source>
        <translation>Режим</translation>
    </message>
    <message>
        <source>Routing is set in the classic interface now. Services and own rules start to apply when you choose a mode on the Mode tab.</source>
        <translation>Маршрутизация настроена в классическом интерфейсе. Сервисы и свои правила начнут действовать, когда вы выберете режим на вкладке «Режим».</translation>
    </message>
    <message>
        <source>How traffic is routed</source>
        <translation>Как идёт трафик</translation>
    </message>
    <message>
        <source>After connecting</source>
        <translation>После подключения</translation>
    </message>
    <message>
        <source>The mode is chosen when you connect</source>
        <translation>Определим режим при подключении</translation>
    </message>
    <message>
        <source>Checking the network…</source>
        <translation>Проверяем сеть…</translation>
    </message>
    <message>
        <source>All apps</source>
        <translation>Все программы</translation>
    </message>
    <message>
        <source>Apps using the system proxy</source>
        <translation>Программы с системным прокси</translation>
    </message>
    <message>
        <source>Proxy port disabled</source>
        <translation>Порт прокси выключен</translation>
    </message>
    <message>
        <source>Apps using proxy %1</source>
        <translation>Программы с прокси %1</translation>
    </message>
    <message>
        <source>No services</source>
        <translation>Нет сервисов</translation>
    </message>
    <message>
        <source>Own rules · %1</source>
        <translation>Свои правила · %1</translation>
    </message>
    <message>
        <source>Through VPN %1 · direct %2</source>
        <translation>Через VPN %1 · напрямую %2</translation>
    </message>
    <message>
        <source> · inactive %1</source>
        <translation> · не действуют %1</translation>
    </message>
    <message>
        <source>Paused in this mode</source>
        <translation>Приостановлены в этом режиме</translation>
    </message>
    <message>
        <source>always through it</source>
        <translation>всегда через него</translation>
    </message>
    <message>
        <source>Nothing here yet</source>
        <translation>Пока пусто</translation>
    </message>
    <message>
        <source>The whole folder %1</source>
        <translation>Вся папка %1</translation>
    </message>
    <message>
        <source>The site and its subdomains</source>
        <translation>Сайт и его поддомены</translation>
    </message>
    <message>
        <source>File not found</source>
        <translation>Файл не найден</translation>
    </message>
    <message>
        <source>Choose again</source>
        <translation>Выбрать заново</translation>
    </message>
    <message>
        <source>Choose again: %1</source>
        <translation>Выбрать заново: %1</translation>
    </message>
    <message>
        <source>Delete the rule: %1</source>
        <translation>Удалить правило: %1</translation>
    </message>
    <message>
        <source>Rule deleted</source>
        <translation>Правило удалено</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::Runner::Game</name>
    <message>
        <source>Game volume</source>
        <translation>Громкость игры</translation>
    </message>
    <message>
        <source>Unmute (M)</source>
        <translation>Включить звук (M)</translation>
    </message>
    <message>
        <source>Mute (M)</source>
        <translation>Выключить звук (M)</translation>
    </message>
    <message>
        <source>Play</source>
        <translation>Играть</translation>
    </message>
    <message>
        <source>Resume</source>
        <translation>Продолжить</translation>
    </message>
    <message>
        <source>Play again</source>
        <translation>Ещё раз</translation>
    </message>
    <message>
        <source>Jump</source>
        <translation>Прыжок</translation>
    </message>
    <message>
        <source>Skiing</source>
        <translation>Лыжи</translation>
    </message>
    <message>
        <source>Crown</source>
        <translation>Корона</translation>
    </message>
    <message>
        <source>Click or press Space to jump. Hold to flip and release with skis down. Esc pauses.</source>
        <translation>Клик или пробел — прыжок. Удерживайте для сальто и отпустите, когда лыжи внизу. Esc — пауза.</translation>
    </message>
    <message>
        <source>Click or press Space to jump. Jump again in the air. Esc pauses.</source>
        <translation>Клик или пробел — прыжок. В воздухе можно прыгнуть ещё раз. Esc — пауза.</translation>
    </message>
    <message>
        <source>Travel album</source>
        <translation>Путевой альбом</translation>
    </message>
    <message>
        <source>Ranking</source>
        <translation>Рейтинг</translation>
    </message>
    <message>
        <source>Leaderboard</source>
        <translation>Таблица рекордов</translation>
    </message>
    <message>
        <source>← Start</source>
        <translation>← К началу</translation>
    </message>
    <message>
        <source>Pause</source>
        <translation>Пауза</translation>
    </message>
    <message>
        <source>Back to start</source>
        <translation>К началу игры</translation>
    </message>
    <message>
        <source>Paused</source>
        <translation>Пауза</translation>
    </message>
    <message>
        <source>Flip ×%1</source>
        <translation>Сальто ×%1</translation>
    </message>
    <message>
        <source>Combo · %1 × %2</source>
        <translation>Комбо · %1 × %2</translation>
    </message>
    <message>
        <source>Ramp</source>
        <translation>Трамплин</translation>
    </message>
    <message>
        <source>Combo +%1</source>
        <translation>Комбо +%1</translation>
    </message>
    <message>
        <source>Smashed +3</source>
        <translation>Разбито +3</translation>
    </message>
    <message>
        <source>Land on your skis</source>
        <translation>Приземлитесь на лыжи</translation>
    </message>
    <message>
        <source>Collision</source>
        <translation>Столкновение</translation>
    </message>
    <message>
        <source>Shield</source>
        <translation>Щит</translation>
    </message>
    <message>
        <source>Shield broken</source>
        <translation>Щит разбит</translation>
    </message>
    <message>
        <source>Jump before the rock</source>
        <translation>Прыжок перед камнем</translation>
    </message>
    <message>
        <source>Jump to the second cable</source>
        <translation>Прыжок на второй трос</translation>
    </message>
    <message>
        <source>Jump onto the cable</source>
        <translation>Прыгните на трос</translation>
    </message>
    <message>
        <source>Run under the bat</source>
        <translation>Бегите под летучей мышью</translation>
    </message>
    <message>
        <source>Jump again in the air</source>
        <translation>Прыгните ещё раз в воздухе</translation>
    </message>
    <message>
        <source>Jump over the crate</source>
        <translation>Перепрыгните ящик</translation>
    </message>
    <message>
        <source>Click or press Space to jump</source>
        <translation>Клик или пробел — прыжок</translation>
    </message>
    <message>
        <source>Smash rocks</source>
        <translation>Разбивайте камни</translation>
    </message>
    <message>
        <source>Best %1</source>
        <translation>Рекорд %1</translation>
    </message>
    <message>
        <source>Distance</source>
        <translation>Дистанция</translation>
    </message>
    <message>
        <source>Flips</source>
        <translation>Сальто</translation>
    </message>
    <message>
        <source>Best</source>
        <translation>Рекорд</translation>
    </message>
    <message>
        <source>%1 m</source>
        <translation>%1 м</translation>
    </message>
    <message>
        <source>Click or Space to jump   ·   Hold to flip   ·   Esc to pause</source>
        <translation>Клик или пробел — прыжок   ·   Удерживайте для сальто   ·   Esc — пауза</translation>
    </message>
    <message>
        <source>Discovered %1 of %2</source>
        <translation>Открыто %1 из %2</translation>
    </message>
    <message>
        <source>Start a run. The first place appears after 15–30 seconds.</source>
        <translation>Начните забег. Первое место появится через 15–30 секунд.</translation>
    </message>
    <message>
        <source>All places discovered! Choose one to open Wikipedia.</source>
        <translation>Все места открыты! Выберите любое, чтобы открыть Википедию.</translation>
    </message>
    <message>
        <source>Choose a discovered place to open Wikipedia.</source>
        <translation>Нажмите на открытое место, чтобы перейти в Википедию.</translation>
    </message>
    <message>
        <source>Back to game</source>
        <translation>К игре</translation>
    </message>
    <message>
        <source>Open Wikipedia in your browser?</source>
        <translation>Открыть Википедию в браузере?</translation>
    </message>
    <message>
        <source>The article will open in English.</source>
        <translation>Откроется статья на английском языке.</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отмена</translation>
    </message>
    <message>
        <source>Open</source>
        <translation>Открыть</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::Runner::Leaderboard</name>
    <message>
        <source>Leaderboard</source>
        <translation>Таблица рекордов</translation>
    </message>
    <message>
        <source>Back to game</source>
        <translation>К игре</translation>
    </message>
    <message>
        <source>Edit nickname</source>
        <translation>Изменить ник</translation>
    </message>
    <message>
        <source>Refresh</source>
        <translation>Обновить</translation>
    </message>
    <message>
        <source>Nickname</source>
        <translation>Ник</translation>
    </message>
    <message>
        <source>Your nickname is public. Use 2–16 Russian or Latin letters, digits, hyphens or underscores.</source>
        <translation>Ник виден в рейтинге. От 2 до 16 символов. Подойдут русские и латинские буквы, цифры, дефис и подчёркивание.</translation>
    </message>
    <message>
        <source>Save</source>
        <translation>Сохранить</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отмена</translation>
    </message>
    <message>
        <source>Loading results…</source>
        <translation>Загружаем результаты…</translation>
    </message>
    <message>
        <source>Leaderboard unavailable. Your local best is saved on this device.</source>
        <translation>Рейтинг недоступен. Рекорд сохранён на устройстве.</translation>
    </message>
    <message>
        <source>Choose a nickname</source>
        <translation>Выбрать ник</translation>
    </message>
    <message>
        <source>Your rank</source>
        <translation>Ваше место</translation>
    </message>
    <message>
        <source>Your best</source>
        <translation>Ваш рекорд</translation>
    </message>
    <message>
        <source>Points to first</source>
        <translation>До первого места</translation>
    </message>
    <message>
        <source>Top 10</source>
        <translation>Топ-10</translation>
    </message>
    <message>
        <source>Points</source>
        <translation>Очки</translation>
    </message>
    <message>
        <source>No results yet.</source>
        <translation>В рейтинге пока нет результатов.</translation>
    </message>
    <message>
        <source>%1 (you)</source>
        <translation>%1 (вы)</translation>
    </message>
    <message>
        <source>The best run per device counts. Scores are sent via telemetry.</source>
        <translation>Учитывается лучший забег с каждого устройства. Очки передаются через телеметрию.</translation>
    </message>
    <message>
        <source>Finish a run to join the leaderboard. Scores are sent via telemetry.</source>
        <translation>Завершите забег, чтобы попасть в рейтинг. Очки передаются через телеметрию.</translation>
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
    <message>
        <source>My server</source>
        <translation>Мой сервер</translation>
    </message>
    <message>
        <source>Server · %1</source>
        <translation>Сервер · %1</translation>
    </message>
    <message>
        <source>Auto · checking the servers</source>
        <translation>Авто · проверяем серверы</translation>
    </message>
    <message>
        <source>Picking the fastest one</source>
        <translation>Выбираем самый быстрый</translation>
    </message>
    <message>
        <source>Auto · %1</source>
        <translation>Авто · %1</translation>
    </message>
    <message>
        <source>Auto</source>
        <translation>Авто</translation>
    </message>
    <message>
        <source>The best working server</source>
        <translation>Лучший рабочий сервер</translation>
    </message>
    <message numerus="yes">
        <source>Auto · best of %n</source>
        <translation>
            <numerusform>Авто · лучший из %n</numerusform>
            <numerusform>Авто · лучший из %n</numerusform>
            <numerusform>Авто · лучший из %n</numerusform>
        </translation>
    </message>
    <message>
        <source>We pick the fastest one when connecting</source>
        <translation>Выберем самый быстрый при подключении</translation>
    </message>
    <message>
        <source>Best server of the country · %1 ms</source>
        <translation>Лучший сервер страны · %1 мс</translation>
    </message>
    <message>
        <source>Best server of the country</source>
        <translation>Лучший сервер страны</translation>
    </message>
    <message>
        <source>the previous server stopped answering</source>
        <translation>прежний сервер перестал отвечать</translation>
    </message>
    <message>
        <source>the previous server froze</source>
        <translation>прежний сервер завис</translation>
    </message>
    <message>
        <source>the previous server was unstable</source>
        <translation>прежний сервер работал с перебоями</translation>
    </message>
    <message>
        <source>faster than the previous server</source>
        <translation>быстрее прежнего</translation>
    </message>
    <message>
        <source>the previous server froze here before</source>
        <translation>прежний сервер уже зависал в этой сети</translation>
    </message>
    <message>
        <source>worked in this network last time</source>
        <translation>работал в этой сети в прошлый раз</translation>
    </message>
    <message>
        <source>suits this network better</source>
        <translation>лучше подходит для этой сети</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ServerRow</name>
    <message>
        <source>Chosen</source>
        <translation>Выбрано</translation>
    </message>
    <message>
        <source>%1 ms</source>
        <translation>%1 мс</translation>
    </message>
    <message>
        <source>No answer</source>
        <translation>Нет ответа</translation>
    </message>
    <message>
        <source>Connects</source>
        <translation>Подключается</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::ServersPage</name>
    <message>
        <source>Updated just now</source>
        <translation>Обновлено только что</translation>
    </message>
    <message numerus="yes">
        <source>Updated %n min ago</source>
        <translation>
            <numerusform>Обновлено %n мин назад</numerusform>
            <numerusform>Обновлено %n мин назад</numerusform>
            <numerusform>Обновлено %n мин назад</numerusform>
        </translation>
    </message>
    <message numerus="yes">
        <source>Updated %n h ago</source>
        <translation>
            <numerusform>Обновлено %n ч назад</numerusform>
            <numerusform>Обновлено %n ч назад</numerusform>
            <numerusform>Обновлено %n ч назад</numerusform>
        </translation>
    </message>
    <message>
        <source>Updated %1</source>
        <translation>Обновлено %1</translation>
    </message>
    <message>
        <source>Servers</source>
        <translation>Серверы</translation>
    </message>
    <message>
        <source>Add</source>
        <translation>Добавить</translation>
    </message>
    <message>
        <source>No servers yet.</source>
        <translation>Серверов пока нет.</translation>
    </message>
    <message>
        <source>Add a server</source>
        <translation>Добавить сервер</translation>
    </message>
    <message>
        <source>Subscription</source>
        <translation>Подписка</translation>
    </message>
    <message numerus="yes">
        <source>%n server(s)</source>
        <translation>
            <numerusform>%n сервер</numerusform>
            <numerusform>%n сервера</numerusform>
            <numerusform>%n серверов</numerusform>
        </translation>
    </message>
    <message numerus="yes">
        <source>in %n country(ies)</source>
        <translation>
            <numerusform>в %n стране</numerusform>
            <numerusform>в %n странах</numerusform>
            <numerusform>в %n странах</numerusform>
        </translation>
    </message>
    <message numerus="yes">
        <source>%n for whitelists</source>
        <translation>
            <numerusform>%n для белых списков</numerusform>
            <numerusform>%n для белых списков</numerusform>
            <numerusform>%n для белых списков</numerusform>
        </translation>
    </message>
    <message>
        <source>Other</source>
        <translation>Другие</translation>
    </message>
    <message>
        <source>Hide the servers: %1</source>
        <translation>Скрыть серверы: %1</translation>
    </message>
    <message>
        <source>Show the servers: %1</source>
        <translation>Показать серверы: %1</translation>
    </message>
    <message>
        <source>My servers</source>
        <translation>Мои серверы</translation>
    </message>
    <message>
        <source>Added by a link</source>
        <translation>Добавлены по ссылке</translation>
    </message>
    <message>
        <source>Server actions: %1</source>
        <translation>Действия с сервером: %1</translation>
    </message>
    <message>
        <source>For whitelists</source>
        <translation>Для белых списков</translation>
    </message>
    <message>
        <source>They work when the network lets only whitelisted sites through, for example mobile internet through a modem or a phone. Choose «Auto» in Servers to use them automatically.</source>
        <translation>Работают, когда сеть пропускает только сайты из белых списков, например мобильный интернет через модем или телефон. При выборе сервера «Авто» они подключаются автоматически.</translation>
    </message>
    <message>
        <source>Best server of the country</source>
        <translation>Лучший сервер страны</translation>
    </message>
    <message>
        <source>The best working server is chosen by itself</source>
        <translation>Лучший рабочий сервер выбирается сам</translation>
    </message>
    <message>
        <source>Now: %1</source>
        <translation>Сейчас: %1</translation>
    </message>
    <message>
        <source>Auto</source>
        <translation>Авто</translation>
    </message>
    <message>
        <source>Connect</source>
        <translation>Подключиться</translation>
    </message>
    <message>
        <source>Check the ping</source>
        <translation>Проверить пинг</translation>
    </message>
    <message>
        <source>Another check is running. Try again in a moment.</source>
        <translation>Уже идёт другая проверка. Попробуйте чуть позже.</translation>
    </message>
    <message>
        <source>Rename</source>
        <translation>Переименовать</translation>
    </message>
    <message>
        <source>Delete</source>
        <translation>Удалить</translation>
    </message>
    <message>
        <source>Edit the parameters</source>
        <translation>Изменить параметры</translation>
    </message>
    <message>
        <source>Rename the server</source>
        <translation>Переименовать сервер</translation>
    </message>
    <message>
        <source>Save</source>
        <translation>Сохранить</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отмена</translation>
    </message>
    <message>
        <source>Could not rename the server: %1</source>
        <translation>Не удалось переименовать сервер: %1</translation>
    </message>
    <message>
        <source>This server has no link to share.</source>
        <translation>У этого сервера нет ссылки, которой можно поделиться.</translation>
    </message>
    <message>
        <source>The link is copied</source>
        <translation>Ссылка скопирована</translation>
    </message>
    <message>
        <source>Could not delete the server: %1</source>
        <translation>Не удалось удалить сервер: %1</translation>
    </message>
    <message>
        <source>«%1» is deleted</source>
        <translation>«%1» удалён</translation>
    </message>
    <message>
        <source>Undo</source>
        <translation>Вернуть</translation>
    </message>
    <message>
        <source>Could not bring the server back: %1</source>
        <translation>Не удалось вернуть сервер: %1</translation>
    </message>
    <message>
        <source>Could not open the page</source>
        <translation>Не удалось открыть страницу</translation>
    </message>
    <message>
        <source>Share link</source>
        <translation>Поделиться ссылкой</translation>
    </message>
    <message>
        <source>Update now</source>
        <translation>Обновить сейчас</translation>
    </message>
    <message>
        <source>Personal account</source>
        <translation>Личный кабинет</translation>
    </message>
    <message>
        <source>Support</source>
        <translation>Поддержка</translation>
    </message>
    <message>
        <source>All parameters</source>
        <translation>Все параметры</translation>
    </message>
    <message>
        <source>Delete the subscription</source>
        <translation>Удалить подписку</translation>
    </message>
    <message>
        <source>The subscription was deleted while you were editing it</source>
        <translation>Подписку удалили, пока вы её редактировали</translation>
    </message>
    <message>
        <source>The subscription is updated</source>
        <translation>Подписка обновлена</translation>
    </message>
    <message>
        <source>Could not update the subscription: %1</source>
        <translation>Не удалось обновить подписку: %1</translation>
    </message>
    <message>
        <source>Rename the subscription</source>
        <translation>Переименовать подписку</translation>
    </message>
    <message>
        <source>Could not rename the subscription: %1</source>
        <translation>Не удалось переименовать подписку: %1</translation>
    </message>
    <message>
        <source>Delete the subscription?</source>
        <translation>Удалить подписку?</translation>
    </message>
    <message>
        <source>«%1» and its servers will be deleted from Crown.</source>
        <translation>«%1» и её серверы будут удалены из Crown.</translation>
    </message>
    <message>
        <source>Disconnect first: a server of this subscription is connected.</source>
        <translation>Сначала отключитесь: подключён сервер этой подписки.</translation>
    </message>
    <message>
        <source>Could not delete the subscription: %1</source>
        <translation>Не удалось удалить подписку: %1</translation>
    </message>
    <message>
        <source>The subscription is deleted</source>
        <translation>Подписка удалена</translation>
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
        <source>Local proxy</source>
        <translation>Локальный прокси</translation>
    </message>
    <message>
        <source>At startup</source>
        <translation>При запуске</translation>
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
        <source>Subscriptions</source>
        <translation>Подписки</translation>
    </message>
    <message>
        <source>Telemetry</source>
        <translation>Телеметрия</translation>
    </message>
    <message>
        <source>Logs for support</source>
        <translation>Журнал для поддержки</translation>
    </message>
    <message>
        <source>Support</source>
        <translation>Поддержка</translation>
    </message>
    <message>
        <source>Advanced</source>
        <translation>Расширенные</translation>
    </message>
    <message>
        <source>Application</source>
        <translation>Приложение</translation>
    </message>
    <message>
        <source>Connection method</source>
        <translation>Способ подключения</translation>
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
    <message>
        <source>Choosing a server</source>
        <translation>Выбор сервера</translation>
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
        <source>Routing</source>
        <translation>Маршрутизация</translation>
    </message>
    <message>
        <source>Settings</source>
        <translation>Настройки</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::SubscriptionCard</name>
    <message>
        <source>Update the subscription</source>
        <translation>Обновить подписку</translation>
    </message>
    <message>
        <source>Manage the subscription</source>
        <translation>Управление подпиской</translation>
    </message>
    <message>
        <source>Manage subscription: %1</source>
        <translation>Управление подпиской %1</translation>
    </message>
    <message>
        <source>Your subscription %1</source>
        <translation>Ваша подписка %1</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::SubscriptionDialogs</name>
    <message>
        <source>Share the subscription</source>
        <translation>Поделиться подпиской</translation>
    </message>
    <message>
        <source>The link is personal: whoever has it uses your subscription and its traffic. Share it only with your own devices.</source>
        <translation>Ссылка личная: кто её получит, будет пользоваться вашей подпиской и её трафиком. Передавайте её только на свои устройства.</translation>
    </message>
    <message>
        <source>QR code of the subscription link</source>
        <translation>QR-код ссылки на подписку</translation>
    </message>
    <message>
        <source>Close</source>
        <translation>Закрыть</translation>
    </message>
    <message>
        <source>Copy the link</source>
        <translation>Скопировать ссылку</translation>
    </message>
    <message>
        <source>The link is copied</source>
        <translation>Ссылка скопирована</translation>
    </message>
    <message>
        <source>Subscription added</source>
        <translation>Подписка добавлена</translation>
    </message>
    <message>
        <source>Subscription</source>
        <translation>Подписка</translation>
    </message>
    <message numerus="yes">
        <source>%n server(s)</source>
        <translation>
            <numerusform>%n сервер</numerusform>
            <numerusform>%n сервера</numerusform>
            <numerusform>%n серверов</numerusform>
        </translation>
    </message>
    <message numerus="yes">
        <source>in %n country(ies)</source>
        <translation>
            <numerusform>в %n стране</numerusform>
            <numerusform>в %n странах</numerusform>
            <numerusform>в %n странах</numerusform>
        </translation>
    </message>
    <message>
        <source>Servers</source>
        <translation>Серверы</translation>
    </message>
    <message>
        <source>Traffic</source>
        <translation>Трафик</translation>
    </message>
    <message>
        <source>Term</source>
        <translation>Срок</translation>
    </message>
    <message>
        <source>«Auto»: the best server is chosen by itself</source>
        <translation>«Авто»: лучший сервер выбирается сам</translation>
    </message>
    <message>
        <source>Subscription updates: %1</source>
        <translation>Обновление подписки: %1</translation>
    </message>
    <message>
        <source>Standard mode: Russian sites go directly</source>
        <translation>Режим «Стандартный»: российские сайты — напрямую</translation>
    </message>
    <message>
        <source>We turned on:</source>
        <translation>Мы включили:</translation>
    </message>
    <message>
        <source>Next</source>
        <translation>Далее</translation>
    </message>
    <message>
        <source>Done</source>
        <translation>Готово</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::SubscriptionNotice</name>
    <message>
        <source>The subscription is updated</source>
        <translation>Подписка обновлена</translation>
    </message>
    <message>
        <source>Could not update the subscription: %1</source>
        <translation>Не удалось обновить подписку: %1</translation>
    </message>
    <message>
        <source>Could not open the page</source>
        <translation>Не удалось открыть страницу</translation>
    </message>
</context>
<context>
    <name>Crown::Ui::TelemetrySettings</name>
    <message>
        <source>%1: no network</source>
        <translation>%1: нет сети</translation>
    </message>
    <message>
        <source>%1: the server is unreachable</source>
        <translation>%1: сервер недоступен</translation>
    </message>
    <message>
        <source>%1: the server refused the data</source>
        <translation>%1: сервер отклонил данные</translation>
    </message>
    <message>
        <source>%1: the server asked to wait</source>
        <translation>%1: сервер попросил подождать</translation>
    </message>
    <message>
        <source>%1: the data was not delivered</source>
        <translation>%1: данные не доставлены</translation>
    </message>
    <message>
        <source>Telemetry of your provider</source>
        <translation>Телеметрия для вашего провайдера</translation>
    </message>
    <message>
        <source>Your administrator issued the subscription, so Crown sends them reports of connection failures and crashes. Server addresses of other subscriptions and your traffic are not sent. There is no switch: you agreed to it when you got the subscription.</source>
        <translation>Подписку выдал ваш администратор, поэтому Crown отправляет ему сведения о сбоях подключения и падениях. Адреса серверов других подписок и ваш трафик не отправляются. Переключателя нет: согласие дано при выдаче подписки.</translation>
    </message>
    <message>
        <source>Last delivery</source>
        <translation>Последняя доставка</translation>
    </message>
    <message>
        <source>Waiting to be sent</source>
        <translation>Ждут отправки</translation>
    </message>
    <message>
        <source>The last attempt failed</source>
        <translation>Последняя попытка не удалась</translation>
    </message>
    <message>
        <source>A log waits to be sent</source>
        <translation>Журнал ждёт отправки</translation>
    </message>
    <message>
        <source>It goes with the next delivery.</source>
        <translation>Уйдёт со следующей отправкой.</translation>
    </message>
    <message>
        <source>Last log sent</source>
        <translation>Последний отправленный журнал</translation>
    </message>
    <message>
        <source>Farewell send in progress</source>
        <translation>Идёт прощальная отправка</translation>
    </message>
    <message>
        <source>The subscription was removed. The waiting reports are sent, then deleted from this computer.</source>
        <translation>Подписка удалена. Ждущие события отправляются, затем удаляются с компьютера.</translation>
    </message>
    <message>
        <source>Send the log to support</source>
        <translation>Отправить журнал в поддержку</translation>
    </message>
    <message>
        <source>Save the log</source>
        <translation>Сохранить журнал</translation>
    </message>
    <message>
        <source>To a file, to give it to support yourself</source>
        <translation>В файл, чтобы передать поддержке самому</translation>
    </message>
    <message>
        <source>Not yet</source>
        <translation>Ещё не было</translation>
    </message>
    <message>
        <source>Number %1, %2. Click to copy.</source>
        <translation>Номер %1, %2. Нажмите, чтобы скопировать.</translation>
    </message>
    <message>
        <source>Number %1. Click to copy.</source>
        <translation>Номер %1. Нажмите, чтобы скопировать.</translation>
    </message>
    <message>
        <source>Sending… This can take up to two minutes.</source>
        <translation>Отправляем… Это может занять до двух минут.</translation>
    </message>
    <message>
        <source>Not available yet. Save the log to a file and give it to support.</source>
        <translation>Пока недоступно. Сохраните журнал в файл и передайте его поддержке.</translation>
    </message>
    <message>
        <source>The log of the app and the core, cleaned of keys and addresses. Support gets a number to find it.</source>
        <translation>Журнал приложения и ядра, очищенный от ключей и адресов. Вы получите номер, по которому поддержка его найдёт.</translation>
    </message>
    <message>
        <source>The log is sent</source>
        <translation>Журнал отправлен</translation>
    </message>
    <message>
        <source>Give this number to support:</source>
        <translation>Назовите этот номер поддержке:</translation>
    </message>
    <message>
        <source>Number for support</source>
        <translation>Номер для поддержки</translation>
    </message>
    <message>
        <source>Close</source>
        <translation>Закрыть</translation>
    </message>
    <message>
        <source>Copy</source>
        <translation>Скопировать</translation>
    </message>
    <message>
        <source>We will send it when there is a connection</source>
        <translation>Отправим, когда появится связь</translation>
    </message>
    <message>
        <source>The log is kept on this computer and goes to support with the next delivery.</source>
        <translation>Журнал сохранён на компьютере и уйдёт в поддержку со следующей отправкой.</translation>
    </message>
    <message>
        <source>OK</source>
        <translation>ОК</translation>
    </message>
    <message>
        <source>The server did not accept the log</source>
        <translation>Сервер не принял журнал</translation>
    </message>
    <message>
        <source>Save the log to a file and give it to support yourself.</source>
        <translation>Сохраните журнал в файл и передайте его поддержке сами.</translation>
    </message>
    <message>
        <source>Could not collect the log</source>
        <translation>Не удалось собрать журнал</translation>
    </message>
    <message>
        <source>Try again later, or save the log to a file and give it to support yourself.</source>
        <translation>Попробуйте позже или сохраните журнал в файл и передайте его поддержке сами.</translation>
    </message>
    <message>
        <source>Sending the log is not available</source>
        <translation>Отправка журнала недоступна</translation>
    </message>
    <message>
        <source>Number %1 copied</source>
        <translation>Номер %1 скопирован</translation>
    </message>
    <message>
        <source>Log files (*.log);;All files (*)</source>
        <translation>Файлы журнала (*.log);;Все файлы (*)</translation>
    </message>
    <message>
        <source>Log saved: %1</source>
        <translation>Журнал сохранён: %1</translation>
    </message>
    <message>
        <source>Could not save the log</source>
        <translation>Не удалось сохранить журнал</translation>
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
        <source>Download updates on Wi-Fi</source>
        <translation>Скачивать обновления по Wi-Fi</translation>
    </message>
    <message>
        <source>Only on unmetered Wi-Fi. You choose when to install.</source>
        <translation>Только по безлимитному Wi-Fi. Вы решаете, когда установить обновление.</translation>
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
        <source>Install</source>
        <translation>Установить</translation>
    </message>
    <message>
        <source>Save archive</source>
        <translation>Сохранить архив</translation>
    </message>
    <message>
        <source>Download in browser</source>
        <translation>Скачать в браузере</translation>
    </message>
    <message>
        <source>Retry</source>
        <translation>Повторить</translation>
    </message>
    <message>
        <source>Cancel</source>
        <translation>Отмена</translation>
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
        <source>Crown %1 is ready · %2</source>
        <translation>Crown %1 готова · %2</translation>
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
    <name>Crown::Ui::WhitelistZoneCard</name>
    <message>
        <source>You are outside the whitelist zone</source>
        <translation>Вы вне зоны белых списков</translation>
    </message>
    <message>
        <source>Use Intelligence</source>
        <translation>Интеллектуальный</translation>
    </message>
    <message>
        <source>Use Standard</source>
        <translation>Стандартный</translation>
    </message>
    <message>
        <source>This network opens any sites, and the «Whitelists» mode is on. «Intelligence» turns the whitelists on by itself when they are needed.</source>
        <translation>Эта сеть открывает любые сайты, а включён режим «Белые списки». «Интеллектуальный» сам включит белые списки, когда они понадобятся.</translation>
    </message>
    <message>
        <source>This network opens any sites, and a server for whitelists is chosen. «Intelligence» picks such a server by itself when the whitelists are needed.</source>
        <translation>Эта сеть открывает любые сайты, а выбран сервер для белых списков. «Интеллектуальный» сам выберет такой, когда белые списки понадобятся.</translation>
    </message>
</context>
<context>
    <name>Crown::Update::Updater</name>
    <message>
        <source>No permitted route for updates</source>
        <translation>Нет разрешённого подключения для обновлений</translation>
    </message>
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
        <source>Crown could not replace all of its files and could not put the old ones back. Restart Crown: at start it puts the old files back.</source>
        <translation>Crown не смог заменить все свои файлы и вернуть старые. Перезапустите Crown: при запуске он вернёт старые файлы.</translation>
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
