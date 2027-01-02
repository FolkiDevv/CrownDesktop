//! Чистое представление снимка Go: подписи, доступное основное действие, форматы.
//! Не знает о Slint, поэтому проверяется модульными тестами.
use crate::protocol::{Action, Availability, Phase, Scope, State};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Lang {
    Ru,
    En,
}

impl Lang {
    /// Qt uses the source language on an unrecognized system locale.
    /// The original stand renderer retains its own Russian fallback.
    pub fn detect(args: &[String], env: impl Fn(&str) -> Option<String>) -> Self {
        let pick = |v: &str| match v.get(..2).map(str::to_ascii_lowercase).as_deref() {
            Some("en") => Some(Lang::En),
            Some("ru") => Some(Lang::Ru),
            _ => None,
        };
        let catalog = args
            .iter()
            .any(|a| a == "--catalog-stream" || a == "--qt-return" || a == "--qt-wizard");
        let fallback = if catalog { Lang::En } else { Lang::Ru };
        if let Some(v) = args.iter().find_map(|a| a.strip_prefix("--lang=")) {
            return pick(v).unwrap_or(fallback);
        }
        ["CROWN_UI_LANG", "LC_ALL", "LC_MESSAGES", "LANG"]
            .iter()
            .filter_map(|k| env(k).filter(|v| !v.is_empty()))
            .find_map(|v| pick(&v).or(catalog.then_some(fallback)))
            .unwrap_or(fallback)
    }
    pub fn toggled(self) -> Self {
        match self {
            Lang::Ru => Lang::En,
            Lang::En => Lang::Ru,
        }
    }
    pub(crate) fn tr(self, ru: &'static str, en: &'static str) -> &'static str {
        match self {
            Lang::Ru => ru,
            Lang::En => en,
        }
    }
}

// The software renderer drops flags on a minimal Linux desktop, and
// the native tray may show two missing glyphs. Render a pair of regional
// indicators as its literal code everywhere without changing the saved name.
fn server_label(name: &str) -> String {
    let mut chars = name.chars().peekable();
    let mut label = String::with_capacity(name.len());
    let code = |c: char| (b'A' + (c as u32 - 0x1f1e6) as u8) as char;
    let regional = |c: &char| ('\u{1f1e6}'..='\u{1f1ff}').contains(c);
    while let Some(first) = chars.next() {
        if regional(&first)
            && let Some(second) = chars.next_if(regional)
        {
            label.push('[');
            label.push(code(first));
            label.push(code(second));
            label.push(']');
        } else {
            label.push(first);
        }
    }
    label
}

/// Что делает основная кнопка окна и тот же пункт Трея.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Cta {
    Send(Action),
    OpenImport,
    None,
}

impl Cta {
    pub fn enabled(&self, ended: bool, repairing: bool) -> bool {
        !ended
            && *self != Self::None
            && (!repairing || matches!(self, Self::Send(Action::Disconnect)))
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Screen {
    pub heading: String,
    pub warning: bool,
    pub detail: String,
    pub error: String,
    pub cta_label: String,
    pub cta: Cta,
    pub server: String,
    pub group: String,
    pub stats: bool,
    pub elapsed: String,
    pub down: String,
    pub up: String,
    pub proxy: String,
    pub can_add: bool,
    /// Нет выбранного сервера: вместо «Главной» экран «Добро пожаловать» с полем ссылки.
    pub welcome: bool,
    pub pending: String,
    pub tooltip: String,
    /// Первая строка меню Трея.
    pub status: String,
    pub window_action: Action,
    pub window_label: String,
}

/// Состояние до первого снимка: команды подключения недоступны.
pub fn waiting(lang: Lang) -> Screen {
    let heading = lang
        .tr("Ожидание службы Crown…", "Waiting for Crown service…")
        .to_owned();
    Screen {
        tooltip: format!("Crown — {heading}"),
        status: heading.clone(),
        warning: false,
        heading,
        detail: String::new(),
        error: String::new(),
        cta_label: lang.tr("Подключить", "Connect").to_owned(),
        cta: Cta::None,
        server: String::new(),
        group: String::new(),
        stats: false,
        elapsed: String::new(),
        down: String::new(),
        up: String::new(),
        proxy: String::new(),
        can_add: false,
        welcome: false,
        pending: String::new(),
        window_action: Action::Show,
        window_label: lang.tr("Открыть Crown", "Show Crown").to_owned(),
    }
}

/// Потеря связи со службой не подтверждает отключение VPN.
pub fn lost(lang: Lang) -> Screen {
    let heading = lang.tr("Состояние VPN неизвестно", "VPN state is unknown");
    Screen {
        heading: heading.into(),
        status: heading.into(),
        tooltip: format!("Crown — {heading}"),
        warning: true,
        cta_label: lang.tr("Недоступно", "Unavailable").into(),
        ..waiting(lang)
    }
}

pub fn invalid_source(error: &str) -> bool {
    matches!(
        error,
        "invalid_source" | "Не удалось проверить источник подписки."
    )
}

// A repeated owner snapshot must not reopen an acknowledged dialog.
// An explicit retry can return the very same failure.
pub fn opens_invalid_import(previous: Option<&State>, next: &State, submitted: bool) -> bool {
    next.phase == Phase::Failed
        && invalid_source(&next.error)
        && (submitted
            || previous.is_none_or(|old| old.phase != Phase::Failed || !invalid_source(&old.error)))
}

// Only these exact owner notices describe subscription refresh outcomes.
// A generic failed phase can also mean that Connect itself failed.
fn refresh_notice(message: &str) -> Option<&'static str> {
    match message {
        "Не удалось обновить подписку. Список серверов сохранён." => {
            Some("Could not refresh the subscription. Your server list was kept.")
        }
        "Время ожидания ответа истекло. Список серверов сохранён." => {
            Some("The request timed out. Your server list was kept.")
        }
        "Получен неполный ответ. Список серверов сохранён." => {
            Some("The response was incomplete. Your server list was kept.")
        }
        "Достигнут лимит устройств подписки." => {
            Some("Subscription device limit reached.")
        }
        "Поставщик заблокировал это устройство." => {
            Some(crate::catalog::ResultLabel::DeviceBlocked.plan_message(Lang::En))
        }
        "Поставщик требует идентификатор устройства (HWID)." => {
            Some(crate::catalog::ResultLabel::DeviceRequired.plan_message(Lang::En))
        }
        "Провайдер прислал сообщение вместо рабочих серверов." => {
            Some(crate::catalog::ResultLabel::Placeholders.plan_message(Lang::En))
        }
        "В ответе нет серверов с поддерживаемыми настройками." => {
            Some(crate::catalog::ResultLabel::Unsupported.plan_message(Lang::En))
        }
        "В ответе подписки нет доступных серверов." => {
            Some("The subscription returned no usable servers.")
        }
        "Выбранный сервер больше недоступен. Выберите другой сервер." => {
            Some("The selected server is no longer available. Choose another server.")
        }
        _ => None,
    }
}

pub fn refresh_failed(s: &State) -> bool {
    s.phase == Phase::Failed && refresh_notice(&s.error).is_some()
}

const PROXY_ONLY_SERVER: &str = "Выберите доступный сервер в режиме «Только прокси».";

// Go also uses the retired-route refusal on the command line. Translate
// the fixed owner messages at paint time so a language change needs no new import.
fn import_notice(message: &str, lang: Lang) -> &str {
    if invalid_source(message) {
        return lang.tr(
            "Не удалось проверить источник подписки.",
            "Could not verify the subscription source.",
        );
    }
    if lang == Lang::En
        && let Some(text) = refresh_notice(message)
    {
        return text;
    }
    match (lang, message) {
        (Lang::En, "Сервер не ответил вовремя. Повторите подключение.") => {
            "The server timed out. Try connecting again."
        }
        (Lang::En, "Локальный порт занят. Освободите его и повторите подключение.") => {
            "The local port is in use. Free the port and try connecting again."
        }
        (Lang::En, "Соединение недоступно. Проверьте сервер и повторите подключение.") => {
            "Could not connect. Check the server and try again."
        }
        (Lang::En, "Не удалось сохранить выбор. Прежние настройки сохранены.") => {
            "Could not save your selection. Your previous settings are unchanged."
        }
        (Lang::En, "В открытой копии профилей добавление подписок недоступно.") => {
            "You cannot add subscriptions to this copy of the profiles."
        }
        (Lang::En, "Не удалось зарегистрировать горячие клавиши.") => {
            "Could not register keyboard shortcuts."
        }
        (Lang::En, "Не удалось назначить сочетание. Выберите другое или откройте Трей.") => {
            "Could not assign the shortcut. Choose another or open the tray menu."
        }
        (Lang::En, "Не удалось сохранить выбор сервера. Прежний выбор сохранён.") => {
            "Could not save the selected server. Your previous selection is unchanged."
        }
        (Lang::En, "Адрес тестового сервера изменился. Обновите подписку.") => {
            "The test server address has changed. Refresh the subscription."
        }
        (Lang::En, "Не удалось загрузить тестовую подписку. Предыдущий выбор сохранён.") => {
            "Could not download the test subscription. Your previous selection is unchanged."
        }
        (Lang::En, "Нет ответа через прокси. Проверьте тестовый сервер и порт 2081.") => {
            "No response through the proxy. Check the test server and port 2081."
        }
        (Lang::En, PROXY_ONLY_SERVER) => "Proxy only mode requires an available server.",
        (Lang::En, "Профиль или настройки изменились. Обновите список серверов.") => {
            "The profile or settings have changed. Refresh the server list."
        }
        (
            Lang::En,
            "Импорт маршрутных профилей недоступен. Настройте „Маршрутизацию“ или откройте ссылку в совместимой версии.",
        ) => {
            "Routing profile import is unavailable. Set up Routing or open the link in a compatible version of Crown."
        }
        (Lang::En, "Для проверки используйте локальную тестовую подписку.") => {
            "Use the local test subscription for this check."
        }
        (Lang::En, "Не удалось проверить адрес подписки.") => {
            "Could not verify the subscription address."
        }
        _ => message,
    }
}

/// A stored profile can be listed even when none of the profiles can
/// create a listener. Never turn this case into a synthetic selection.
pub fn saved_only(s: &State) -> bool {
    s.phase == Phase::Failed
        && s.port == 0
        && s.server.is_empty()
        && s.servers
            .iter()
            .any(|row| !matches!(row.availability, Availability::Country | Availability::Auto))
        && !s
            .servers
            .iter()
            .any(|row| row.availability == Availability::Available)
}

// Project the owner snapshot together with the local import dialog. Keep
// the last error for Support, even after its modal has been acknowledged.
pub fn project(s: &State, lang: Lang, invalid_import_open: bool) -> Screen {
    let dismissed = !invalid_import_open && s.phase == Phase::Failed && invalid_source(&s.error);
    let t = |ru, en| lang.tr(ru, en).to_owned();
    let has_server = !s.server.is_empty();
    let unconfirmed = s.phase == Phase::Connected && s.error == "path_unconfirmed";
    let (heading, cta_label, cta) = match s.phase {
        Phase::Empty => (
            t("Нет подписки", "No subscription"),
            t("Добавить подписку", "Add subscription"),
            Cta::OpenImport,
        ),
        Phase::Ready => (
            t("Не подключено", "Not connected"),
            t("Подключить", "Connect"),
            Cta::Send(Action::Connect),
        ),
        Phase::Importing => (
            t("Загрузка серверов…", "Loading servers…"),
            t("Отменить", "Cancel"),
            Cta::Send(Action::Cancel),
        ),
        Phase::Connecting => (
            t("Подключение…", "Connecting…"),
            t("Отменить", "Cancel"),
            Cta::Send(Action::Cancel),
        ),
        Phase::Connected => (
            if unconfirmed {
                t("Нет ответа", "No response")
            } else {
                t("Подключено", "Connected")
            },
            t("Отключить", "Disconnect"),
            Cta::Send(Action::Disconnect),
        ),
        Phase::Stopping => (
            t("Отключение…", "Disconnecting…"),
            t("Отключение…", "Disconnecting…"),
            Cta::None,
        ),
        Phase::Failed if refresh_failed(s) => (
            t("Ошибка подписки", "Subscription error"),
            if has_server {
                t("Подключить", "Connect")
            } else {
                t("Добавить подписку", "Add subscription")
            },
            if has_server {
                Cta::Send(Action::Connect)
            } else {
                Cta::OpenImport
            },
        ),
        Phase::Failed if dismissed => (
            t("Отключено", "Disconnected"),
            if has_server {
                t("Подключить", "Connect")
            } else {
                t("Добавить подписку", "Add subscription")
            },
            if has_server {
                Cta::Send(Action::Connect)
            } else {
                Cta::OpenImport
            },
        ),
        Phase::Failed if has_server => (
            t("Ошибка", "Error"),
            t("Повторить", "Retry"),
            Cta::Send(Action::Connect),
        ),
        Phase::Failed => (
            t("Ошибка", "Error"),
            t("Добавить подписку", "Add subscription"),
            Cta::OpenImport,
        ),
    };
    let detail = match s.phase {
        Phase::Empty => t(
            "Добавьте ссылку на подписку. Запрос по ней начнётся только после подтверждения.",
            "Add a subscription link. Nothing is requested until you confirm.",
        ),
        Phase::Importing => t(
            "Загружаем список серверов. Остальные настройки не меняются.",
            "Loading the server list. Other settings stay the same.",
        ),
        _ => String::new(),
    };
    let stats = s.phase == Phase::Connected;
    let (window_action, window_label) = if s.visible {
        (Action::Hide, t("Скрыть окно", "Hide window"))
    } else {
        (Action::Show, t("Открыть Crown", "Show Crown"))
    };
    let status = if has_server && s.phase == Phase::Connected && s.scope == Scope::System {
        format!(
            "{heading} · {} · {}",
            t("Системный прокси", "System proxy"),
            server_label(&s.server)
        )
    } else if has_server && s.phase == Phase::Connected {
        format!("{heading} · {}", server_label(&s.server))
    } else {
        heading.clone()
    };
    let tooltip = format!("Crown — {status}");
    let welcome = cta == Cta::OpenImport && s.servers.is_empty();
    Screen {
        heading,
        warning: s.error == "path_unconfirmed" || (s.phase == Phase::Failed && !dismissed),
        detail,
        error: if saved_only(s) && matches!(s.error.as_str(), "storage_only" | PROXY_ONLY_SERVER) {
            t(
                "Серверы сохранены. Эта сборка не поддерживает подключение к ним.",
                "Servers saved. This build cannot connect to them.",
            )
        } else if unconfirmed {
            t(
                "Проверка соединения не прошла. Прокси включён. Повторим проверку автоматически.",
                "Connection check failed. The proxy is still on. We’ll check again automatically.",
            )
        } else if s.error == "saved_unavailable" {
            t(
                "Сервер недоступен. Временно выбран режим «Авто». Ваш выбор сохранён.",
                "The saved server is unavailable. Auto is active until it returns.",
            )
        } else if s.error == "country_empty" {
            t(
                "В этой стране не осталось серверов. Выберите другую страну или сервер.",
                "This country has no servers left. Choose another country or server.",
            )
        } else if s.error == "system_unavailable" {
            t(
                "Системный прокси недоступен. Проверьте права и настройки сети.",
                "System proxy unavailable. Check your permissions and network settings.",
            )
        } else if s.error == "restore_required" {
            t(
                "Не удалось вернуть системный прокси. Проверьте настройки системы и перезапустите Crown.",
                "Could not restore the system proxy. Check system settings and restart Crown.",
            )
        } else {
            import_notice(&s.error, lang).to_owned()
        },
        cta_label,
        cta,
        server: server_label(&s.server),
        group: s.group.clone(),
        stats,
        elapsed: if stats {
            elapsed(s.seconds)
        } else {
            String::new()
        },
        down: if stats {
            speed(s.rx, lang)
        } else {
            String::new()
        },
        up: if stats {
            speed(s.tx, lang)
        } else {
            String::new()
        },
        proxy: if stats && s.port != 0 {
            format!("{}:{}", s.listen, s.port)
        } else {
            String::new()
        },
        can_add: matches!(s.phase, Phase::Empty | Phase::Ready | Phase::Failed)
            && s.pending.is_empty(),
        welcome,
        pending: s.pending.clone(),
        tooltip,
        status,
        window_action,
        window_label,
    }
}

/// Home labels follow the effective selection in the committed catalog.
/// The tray retains its short phase and server text.
pub fn home_server(s: &State, lang: Lang, latency: u64) -> (String, String) {
    if s.server.is_empty() && !s.servers.is_empty() {
        return (
            lang.tr("Сервер не выбран", "No server selected").into(),
            lang.tr("Открыть список серверов", "View servers").into(),
        );
    }
    let choice = s
        .servers
        .iter()
        .find(|row| row.selected)
        .map(|row| row.availability);
    let mut name = server_label(&s.server);
    let detail = match choice {
        Some(Availability::Auto) if s.phase == Phase::Connecting => {
            return (
                lang.tr("Авто · проверяем серверы", "Auto · checking the servers")
                    .into(),
                lang.tr("Выбираем самый быстрый", "Picking the fastest one")
                    .into(),
            );
        }
        Some(Availability::Auto) if matches!(s.phase, Phase::Ready | Phase::Failed) => {
            let count = s
                .servers
                .iter()
                .filter(|row| row.availability == Availability::Available)
                .count();
            return (
                format!("{} {count}", lang.tr("Авто · лучший из", "Auto · best of")),
                lang.tr(
                    "Выберем самый быстрый при подключении",
                    "We pick the fastest one when connecting",
                )
                .into(),
            );
        }
        Some(Availability::Auto) => {
            if lang == Lang::Ru {
                name = name.replacen("Auto", "Авто", 1);
            }
            lang.tr("Лучший работающий сервер", "The best working server")
        }
        Some(Availability::Country) => {
            lang.tr("Лучший сервер страны", "Best server of the country")
        }
        _ if s.error == "path_unconfirmed" => lang.tr("Нет ответа", "No answer"),
        _ => lang.tr("Задержка ещё не измерена", "Ping not measured yet"),
    };
    (
        name,
        if latency > 0 && s.phase == Phase::Connected && s.error != "path_unconfirmed" {
            format!("{latency} {}", lang.tr("мс", "ms"))
        } else {
            detail.into()
        },
    )
}

/// Let the loopback address wrap as one word after the method separator.
/// Keep Qt's extra break points for long hosts only, leaving the port intact.
pub fn address_for_card(address: &str) -> String {
    if !address.is_ascii() {
        return address.to_owned();
    }
    let host = address.rsplit_once(':').map_or(address, |(host, _)| host);
    let mut display = String::with_capacity(address.len());
    for (i, c) in address.chars().enumerate() {
        if i >= 10 && i < host.len() {
            display.push('\u{200b}');
        }
        display.push(c);
    }
    display
}

pub fn home_clock(seconds: u64) -> String {
    format!(
        "{:02}:{:02}:{:02}",
        seconds / 3600,
        seconds / 60 % 60,
        seconds % 60
    )
}

pub fn elapsed(seconds: u64) -> String {
    let (h, m, s) = (seconds / 3600, seconds / 60 % 60, seconds % 60);
    if h > 0 {
        format!("{h}:{m:02}:{s:02}")
    } else {
        format!("{m}:{s:02}")
    }
}

pub fn speed(bytes_per_second: u64, lang: Lang) -> String {
    let units = match lang {
        Lang::Ru => ["Б/с", "КБ/с", "МБ/с", "ГБ/с"],
        Lang::En => ["B/s", "KB/s", "MB/s", "GB/s"],
    };
    if bytes_per_second < 1024 {
        return format!("{bytes_per_second} {}", units[0]);
    }
    let mut value = bytes_per_second as f64 / 1024.0;
    let mut unit = 1;
    while value >= 1024.0 && unit < units.len() - 1 {
        value /= 1024.0;
        unit += 1;
    }
    let text = format!("{value:.1}");
    let text = if lang == Lang::Ru {
        text.replace('.', ",")
    } else {
        text
    };
    format!("{text} {}", units[unit])
}

/// Постоянные подписи окна и Трея.
pub struct Labels {
    pub add: &'static str,
    pub add_title: &'static str,
    pub url_label: &'static str,
    pub import: &'static str,
    pub back: &'static str,
    pub server: &'static str,
    pub group: &'static str,
    pub elapsed: &'static str,
    pub down: &'static str,
    pub up: &'static str,
    pub proxy: &'static str,
    pub confirm_title: &'static str,
    pub confirm_body: &'static str,
    pub confirm: &'static str,
    pub cancel: &'static str,
    pub language: &'static str,
    pub quit: &'static str,
    pub no_tray: &'static str,
    pub too_long: &'static str,
    pub lost: &'static str,
    pub nav: &'static str,
    pub home: &'static str,
    pub servers: &'static str,
    pub settings: &'static str,
    pub choose: &'static str,
    pub language_title: &'static str,
    pub connection: &'static str,
    pub method: &'static str,
    pub address: &'static str,
    pub permissions: &'static str,
    pub about: &'static str,
    pub current: &'static str,
    pub confirm_trust: &'static str,
    pub welcome_title: &'static str,
    pub welcome_body: &'static str,
    pub stand_note: &'static str,
    pub where_title: &'static str,
    pub where_body: &'static str,
    pub change_server: &'static str,
    pub added_title: &'static str,
    pub updated_title: &'static str,
    pub added_next: &'static str,
    pub updated_body: &'static str,
    pub next: &'static str,
    pub done: &'static str,
    pub step_method: &'static str,
    pub step_traffic: &'static str,
    pub method_title: &'static str,
    pub method_body: &'static str,
    pub plus: &'static str,
    pub minus: &'static str,
    pub traffic_title: &'static str,
    pub traffic_body: &'static str,
    pub all_servers: &'static str,
    pub language_switch: &'static str,
}

pub fn labels(lang: Lang) -> Labels {
    let t = |ru, en| lang.tr(ru, en);
    Labels {
        add: t("Добавить подписку", "Add subscription"),
        add_title: t("Новая подписка", "New subscription"),
        url_label: t("Ссылка на подписку", "Subscription link"),
        import: t("Продолжить", "Continue"),
        back: t("Назад", "Back"),
        server: t("Сервер", "Server"),
        group: t("Подписка", "Subscription"),
        elapsed: t("Время", "Time"),
        down: t("Загрузка", "Download"),
        up: t("Отдача", "Upload"),
        proxy: t("Локальный прокси", "Local proxy"),
        confirm_title: t("Добавить подписку?", "Add subscription?"),
        confirm_body: t(
            "Crown загрузит список серверов с адреса:",
            "Crown will load the server list from:",
        ),
        confirm: t("Добавить", "Add"),
        cancel: t("Отмена", "Cancel"),
        language: "RU / EN",
        quit: t("Выйти", "Quit"),
        no_tray: t(
            "Значок в области уведомлений недоступен. Закрытие окна завершит Crown.",
            "The tray icon is unavailable. Closing the window quits Crown.",
        ),
        too_long: t("Ссылка слишком длинная.", "The link is too long."),
        lost: t(
            "Связь со службой Crown потеряна. Состояние VPN неизвестно.",
            "Lost connection to Crown service. VPN state is unknown.",
        ),
        nav: t("Разделы", "Sections"),
        home: t("Главная", "Home"),
        servers: t("Серверы", "Servers"),
        settings: t("Настройки", "Settings"),
        choose: t("Выбрать", "Select"),
        language_title: t("Язык", "Language"),
        connection: t("Подключение", "Connection"),
        method: t("Способ подключения", "Connection method"),
        address: t("Адрес прокси", "Proxy address"),
        permissions: t("Разрешения", "Permissions"),
        about: t("Сведения для поддержки", "Support information"),
        current: t("текущий раздел", "current section"),
        confirm_trust: t(
            "Добавляйте, только если доверяете источнику. До вашего ответа Crown ничего не скачивает.",
            "Add it only if you trust the source. Crown downloads nothing until you answer.",
        ),
        welcome_title: t("Добро пожаловать", "Welcome"),
        welcome_body: t(
            "Чтобы подключиться, добавьте сервер. Быстрее всего — по ссылке от вашего VPN-сервиса.",
            "To connect, add a server. The quickest way is a link from your VPN service.",
        ),
        stand_note: t(
            "Это тестовая сборка: она принимает только ссылку локального тестового стенда.",
            "This is a test build: it accepts only the local test stand link.",
        ),
        where_title: t("Где взять ссылку?", "Where do I get a link?"),
        where_body: t(
            "Её даёт ваш VPN-сервис после регистрации или оплаты: в личном кабинете на сайте, в Telegram-боте или в письме. Скопируйте её и нажмите «Вставить из буфера обмена». Файл или картинку с QR-кодом можно перетащить в это окно.",
            "Your VPN service gives it after you sign up or pay: in your account on its website, in a Telegram bot or in an email. Copy it and choose “Paste from the clipboard”. You can also drag a file or a picture with a QR code into this window.",
        ),
        change_server: t("Сменить сервер", "Change server"),
        added_title: t("Подписка добавлена", "Subscription added"),
        updated_title: t("Подписка обновлена", "Subscription updated"),
        added_next: t(
            "Дальше два коротких шага: как Crown подключается и что через него идёт.",
            "Next, two short steps: how Crown connects and what goes through it.",
        ),
        updated_body: t(
            "Серверы подписки обновлены в разделе «Серверы». Остальные настройки не менялись.",
            "The subscription's servers are updated in Servers. Other settings did not change.",
        ),
        next: t("Далее", "Next"),
        done: t("Готово", "Done"),
        step_method: t("Шаг 1 из 2", "Step 1 of 2"),
        step_traffic: t("Шаг 2 из 2", "Step 2 of 2"),
        method_title: t("Как подключаться?", "How to connect?"),
        method_body: t(
            "В этой сборке Crown подключается одним способом. Он показан в «Настройках».",
            "This build connects one way. You can see it in Settings.",
        ),
        plus: t("Плюс", "Pro"),
        minus: t("Минус", "Con"),
        traffic_title: t("Что идёт через VPN", "What goes through the VPN"),
        traffic_body: t(
            "Укажите этот адрес как прокси HTTP или SOCKS5 в браузере или другой программе:",
            "Set this address as the HTTP or SOCKS5 proxy in your browser or another app:",
        ),
        all_servers: t("Все серверы…", "All servers…"),
        language_switch: t(
            "Язык: русский. Переключить на английский",
            "Language: English. Switch to Russian",
        ),
    }
}

/// Строка раздела «Серверы». Порядок, доступность и выбор задаёт Go.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ServerRow {
    pub id: String,
    pub name: String,
    pub note: String,
    pub fixed: bool,
    pub selected: bool,
    pub selectable: bool,
}

/// Раздел «Серверы»: строки, подсказка над списком и сводка для озвучивания.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Servers {
    pub rows: Vec<ServerRow>,
    pub hint: String,
    pub summary: String,
}

// Only the coordinator can prepend managed choices. Keep them out of
// the subscription totals, including in the screen reader summary.
fn server_count(s: &State) -> usize {
    s.servers.len()
        - s.servers
            .iter()
            .take_while(|v| matches!(v.availability, Availability::Country | Availability::Auto))
            .count()
}

fn availability_note(a: Availability, lang: Lang) -> &'static str {
    match a {
        Availability::Auto => lang.tr("Лучший доступный сервер", "Best available server"),
        Availability::Country => lang.tr("Лучшая связь в стране", "Best in this country"),
        Availability::Available => "",
        Availability::Unsupported => lang.tr(
            "Не поддерживается: протокол или шифр",
            "Not supported: protocol or cipher",
        ),
        Availability::Unreachable => lang.tr(
            "Недоступен: адрес никуда не ведёт",
            "Unavailable: the address leads nowhere",
        ),
        Availability::Restricted => lang.tr(
            "Не из тестового стенда: в этой сборке выбрать нельзя",
            "Not on the test stand: this build cannot use it",
        ),
        Availability::Invalid => lang.tr(
            "Строка подписки не распознана",
            "Subscription line not recognised",
        ),
    }
}

pub fn servers(s: Option<&State>, lang: Lang) -> Servers {
    server_list(s, lang, usize::MAX)
}

pub struct ServerUpdate {
    // None keeps the current model. An empty vector clears it.
    pub rows: Option<Vec<ServerRow>>,
    pub hint: String,
    pub summary: String,
}

pub fn server_update(s: Option<&State>, lang: Lang, retained_lang: Option<Lang>) -> ServerUpdate {
    let reuse = retained_lang == Some(lang) && s.is_some_and(|s| !s.servers.is_empty());
    // A reference can change pending even when it preserves every row.
    let list = if reuse {
        server_list(s, lang, 0)
    } else {
        servers(s, lang)
    };
    ServerUpdate {
        rows: (!reuse).then_some(list.rows),
        hint: list.hint,
        summary: list.summary,
    }
}

fn server_list(s: Option<&State>, lang: Lang, limit: usize) -> Servers {
    let Some(s) = s else {
        return Servers {
            rows: Vec::new(),
            hint: String::new(),
            summary: String::new(),
        };
    };
    let rows: Vec<ServerRow> = s
        .servers
        .iter()
        .take(limit)
        .map(|v| ServerRow {
            id: v.id.clone(),
            name: if v.availability == Availability::Auto {
                lang.tr("Авто", "Auto").to_owned()
            } else if v.availability == Availability::Country {
                format!(
                    "{} · {}",
                    lang.tr("Страна", "Country"),
                    server_label(&v.name)
                )
            } else if v.name.is_empty() {
                lang.tr("Без имени", "Unnamed").to_owned()
            } else {
                server_label(&v.name)
            },
            note: if v.selected {
                lang.tr("Выбран", "Selected").to_owned()
            } else {
                availability_note(v.availability, lang).to_owned()
            },
            fixed: v.availability == Availability::Available,
            selected: v.selected,
            selectable: v.selectable,
        })
        .collect();
    let usable = s
        .servers
        .iter()
        .filter(|v| v.availability == Availability::Available)
        .count();
    // Go не дал выбрать доступный сервер: объяснить почему, по фазе Go.
    let locked = s.servers.iter().any(|v| {
        matches!(
            v.availability,
            Availability::Available | Availability::Auto | Availability::Country
        ) && !v.selected
            && !v.selectable
    });
    let hint = if s.servers.is_empty() {
        lang.tr(
            "Серверов нет. Добавьте подписку на Главной.",
            "No servers yet. Add a subscription on Home.",
        )
    } else if locked && !s.pending.is_empty() {
        lang.tr(
            "Сначала ответьте на запрос о подписке.",
            "Answer the subscription request first.",
        )
    } else if locked {
        lang.tr(
            "Сервер можно сменить после отключения.",
            "Disconnect to change the server.",
        )
    } else {
        ""
    };
    let summary = match lang {
        Lang::Ru => format!("Серверов: {}, доступно: {usable}", server_count(s)),
        Lang::En => format!("{} servers, {usable} available", server_count(s)),
    };
    Servers {
        rows,
        hint: hint.to_owned(),
        summary,
    }
}

/// Раздел «Настройки»: только то, что действительно действует в этой сборке.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Settings {
    pub method: String,
    pub address: String,
    pub scope: String,
    pub permissions: String,
    pub facts: Vec<(String, String)>,
}

/// Only the owner can distinguish the built-in group from a subscription
/// or an alias that happens to have exactly the same display name.
pub fn group_label(name: &str, lang: Lang, builtin_own: bool) -> &str {
    if builtin_own && !name.is_empty() {
        lang.tr("Мои серверы", "My servers")
    } else {
        name
    }
}

pub fn settings(
    s: Option<&State>,
    lang: Lang,
    tray_ok: bool,
    status: &str,
    group: &str,
) -> Settings {
    let t = |ru: &'static str, en: &'static str| lang.tr(ru, en).to_owned();
    let (method, address, scope, permissions) = match s {
        Some(s) => match s.scope {
            Scope::Tun => (
                t("Весь компьютер · TUN", "Whole computer · TUN"),
                if s.port != 0 && !s.listen.is_empty() {
                    format!("{}:{}", s.listen, s.port)
                } else {
                    String::new()
                },
                t(
                    "Правила маршрутизации действуют для всех программ.",
                    "Routing rules apply to all programs.",
                ),
                t(
                    "Для виртуального адаптера нужны дополнительные права. Изменить способ можно после отключения.",
                    "The virtual adapter requires additional permissions. Disconnect to change the method.",
                ),
            ),
            Scope::System => (
                t("Системный прокси", "System proxy"),
                if s.port != 0 {
                    format!("{}:{}", s.listen, s.port)
                } else {
                    String::new()
                },
                t(
                    "При подключении Crown изменит системный прокси. Программы, которые игнорируют настройки системы, могут выходить напрямую.",
                    "When you connect, Crown will change the system proxy. Apps that ignore system settings may connect directly.",
                ),
                t(
                    "При отключении Crown вернёт прежние значения. Изменения других программ сохранятся.",
                    "Disconnecting restores previous values and keeps changes made by other apps.",
                ),
            ),
            Scope::Manual | Scope::Proxy => (
                t("Только прокси", "Proxy only"),
                if s.port != 0 && !s.listen.is_empty() {
                    if s.listen.contains(':') {
                        format!("[{}]:{}", s.listen, s.port)
                    } else {
                        format!("{}:{}", s.listen, s.port)
                    }
                } else {
                    String::new()
                },
                t(
                    "Через Crown идут только программы, в которых этот адрес указан как прокси HTTP или SOCKS5. Остальной трафик идёт как обычно. Если сервер недоступен, трафик через прокси не уходит в обход него.",
                    "Only apps that use this address as an HTTP or SOCKS5 proxy go through Crown. Other traffic is unchanged. If the server is down, proxy traffic does not go around it.",
                ),
                t(
                    "Права администратора не нужны. Crown не меняет системный прокси, DNS и сетевые адаптеры.",
                    "No administrator rights needed. Crown does not change the system proxy, DNS or network adapters.",
                ),
            ),
        },
        None => (String::new(), String::new(), String::new(), String::new()),
    };
    let none = || t("нет", "none");
    let mut facts = vec![
        (
            t("Версия интерфейса", "Interface version"),
            format!(
                "CrownUI {} · {} {}",
                env!("CARGO_PKG_VERSION"),
                lang.tr("протокол", "protocol"),
                crate::protocol::PROTOCOL_VERSION
            ),
        ),
        (t("Состояние", "Status"), status.to_owned()),
        (
            t("Значок в трее", "Tray icon"),
            if tray_ok {
                t("доступен", "available")
            } else {
                t("недоступен", "unavailable")
            },
        ),
    ];
    if let Some(s) = s {
        let usable = s
            .servers
            .iter()
            .filter(|v| v.availability == Availability::Available)
            .count();
        facts.push((
            t("Подписка", "Subscription"),
            if group.is_empty() {
                none()
            } else {
                group.to_owned()
            },
        ));
        facts.push((
            t("Серверы", "Servers"),
            match lang {
                Lang::Ru => format!("{}, доступно {usable}", server_count(s)),
                Lang::En => format!("{}, {usable} available", server_count(s)),
            },
        ));
        facts.push((
            t("Последняя ошибка", "Last error"),
            if s.error.is_empty() {
                none()
            } else {
                import_notice(&s.error, lang).to_owned()
            },
        ));
    }
    Settings {
        method,
        address,
        scope,
        permissions,
        facts,
    }
}

/// Шаг знакомства после загрузки подписки. Это временное состояние UI, Go о нём не знает.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum Step {
    #[default]
    None,
    /// Local acknowledgement only. Never advances setup.
    DownloadFailed,
    /// Сводка загруженной подписки поверх окна.
    Summary,
    /// «Как подключаться?» на всё окно.
    Method,
    /// «Что идёт через Crown» на всё окно.
    Traffic,
}

impl Step {
    /// Returns true only for a local acknowledgement. Never let a stale click
    /// start a connection or let an old acknowledgement answer a new question.
    #[must_use]
    pub fn dispatch_window(self, name: &str, question: bool, send: impl FnOnce(&str)) -> bool {
        if name == "acknowledge-failure" {
            return self == Self::DownloadFailed && !question;
        }
        if self != Self::DownloadFailed
            || name == "quit"
            || (question && matches!(name, "confirm" | "cancel"))
        {
            send(name);
        }
        false
    }
}

/// A committed addition that needs only a transient notice.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum AdditionNotice {
    Personal(u32),
    Subscription(u32),
}

/// The private catalog pipe reports successful additions at commit. A phase
/// transition alone can also mean a scheduled refresh, cancellation or retry.
#[derive(Default)]
pub struct Onboarding {
    step: Step,
    first: bool,
    had_servers: bool,
    last: Option<Phase>,
    generation: i64,
    last_failed_attempt: i64,
    pending: Option<(crate::catalog::Addition, bool)>,
    displayed: Option<crate::catalog::Addition>,
}

impl Onboarding {
    /// The original v2 stand has neither library revisions nor page events.
    pub fn observe(&mut self, s: &State) {
        let loaded = self.last == Some(Phase::Importing)
            && s.phase == Phase::Ready
            && s.error.is_empty()
            && !s.servers.is_empty();
        if loaded {
            self.first = !self.had_servers;
            self.step = Step::Summary;
        }
        self.had_servers |= !s.servers.is_empty();
        self.last = Some(s.phase);
    }

    /// Called once per complete v4 state, after the reader's list has been
    /// restored. Advance even without a result so a late replay cannot win.
    pub fn observe_catalog(&mut self, s: &State, inbox: &mut crate::catalog::Inbox) {
        use crate::catalog::Addition;
        let generation = inbox.library_generation();
        let addition = inbox.take_addition();
        let had_servers = self.had_servers;
        self.had_servers |= !s.servers.is_empty();
        let fresh = generation.is_some_and(|g| g > self.generation);
        let current = generation == Some(self.generation);
        let idle = inbox.home.is_some()
            && s.error.is_empty()
            && match s.phase {
                Phase::Ready => !s.servers.is_empty(),
                Phase::Empty => s.servers.is_empty(),
                _ => false,
            };
        let ready = idle && s.phase == Phase::Ready;
        // A repaint or queued question may follow the event at the same
        // revision. A different library or another operation expires it.
        let recovering = self.step == Step::DownloadFailed
            || matches!(self.pending, Some((Addition::DownloadFailed { .. }, _)));
        if !current || !(ready || recovering && idle) {
            self.pending = None;
            if matches!(self.step, Step::Summary | Step::DownloadFailed) {
                self.close();
            }
        }
        // An owner question takes precedence even after we have shown the
        // acknowledgement. Resume through the same visibility/focus gate.
        if self.step == Step::DownloadFailed && (!s.pending.is_empty() || !s.visible) {
            self.step = Step::None;
            self.pending = self.displayed.take().map(|failure| (failure, false));
        }
        if let Some(g) = generation {
            self.generation = self.generation.max(g);
        }
        let onboarded = inbox.home.as_ref().is_some_and(|h| h.onboarded);
        if onboarded {
            if let Some((_, setup)) = &mut self.pending {
                *setup = false;
            }
            self.had_servers = true;
            self.first = false;
            if matches!(self.step, Step::Method | Step::Traffic) {
                self.close();
            }
        }
        let Some(result) = addition else { return };
        let setup = match &result {
            // The owner can coalesce the loading frame. Use its one-shot
            // attempt, never a phase transition or a provider identifier.
            Addition::DownloadFailed { attempt, .. } if *attempt > self.last_failed_attempt => {
                self.last_failed_attempt = *attempt;
                if !current || !idle {
                    return;
                }
                self.close();
                false
            }
            Addition::Personal { .. } if ready && fresh => !onboarded && !had_servers,
            Addition::Subscription(summary) if ready && fresh => !onboarded && summary.sole,
            _ => return,
        };
        self.pending = Some((result, setup));
    }

    /// Presentation can be delayed by a queued question, hidden window or
    /// local dialog. A wakeup is only a request to check current state again.
    pub fn present(&mut self, s: &State, available: bool) -> Option<AdditionNotice> {
        if !available || !s.visible || !s.pending.is_empty() || self.step != Step::None {
            return None;
        }
        let (addition, setup) = self.pending.take()?;
        match addition {
            failure @ crate::catalog::Addition::DownloadFailed { .. } => {
                self.displayed = Some(failure);
                self.step = Step::DownloadFailed;
                return None;
            }
            crate::catalog::Addition::Subscription(summary)
                if summary.generation != self.generation =>
            {
                return None;
            }
            crate::catalog::Addition::Subscription(summary) if !summary.sole => {
                return Some(AdditionNotice::Subscription(summary.servers));
            }
            crate::catalog::Addition::Personal { servers } if !setup => {
                return Some(AdditionNotice::Personal(servers));
            }
            result => self.displayed = Some(result),
        }
        self.first = setup;
        self.step = Step::Summary;
        None
    }

    pub fn download_error(&self, lang: Lang) -> &'static str {
        use crate::catalog::{Addition, DownloadFailure};
        let Some(Addition::DownloadFailed {
            reason: Some(reason),
            ..
        }) = &self.displayed
        else {
            return "";
        };
        match reason {
            DownloadFailure::Limit => lang.tr(
                "Достигнут лимит устройств. Ничего не добавлено. Уточните у провайдера, как освободить место для этого устройства.",
                "Device limit reached. Nothing was added. Ask your provider how to make room for this device.",
            ),
            DownloadFailure::Forbidden => lang.tr(
                "Провайдер отказал в доступе. Ничего не добавлено. Проверьте ссылку и статус подписки у провайдера.",
                "The provider denied access. Nothing was added. Check the link and your subscription status with your provider.",
            ),
            DownloadFailure::Timeout => lang.tr(
                "Время ожидания ответа истекло. Ничего не добавлено. Проверьте подключение к интернету и попробуйте ещё раз.",
                "The request timed out. Nothing was added. Check your internet connection and try again.",
            ),
            DownloadFailure::Incomplete => lang.tr(
                "Получен неполный ответ. Ничего не добавлено. Попробуйте ещё раз. Если ошибка повторится, обратитесь к провайдеру.",
                "The response was incomplete. Nothing was added. Try again. If the problem persists, contact your provider.",
            ),
        }
    }

    pub fn subscription(&self) -> Option<&crate::catalog::SubscriptionSummary> {
        match &self.displayed {
            Some(crate::catalog::Addition::Subscription(summary)) => Some(summary),
            _ => None,
        }
    }

    pub fn personal_servers(&self) -> Option<u32> {
        match &self.displayed {
            Some(crate::catalog::Addition::Personal { servers }) => Some(*servers),
            _ => None,
        }
    }

    pub fn step(&self) -> Step {
        self.step
    }
    /// Сводка первой подписки ведёт к двум шагам.
    pub fn first(&self) -> bool {
        self.first
    }
    /// Только завершение шага «Что идёт через Crown» отмечает знакомство пройденным.
    #[must_use]
    pub fn handle_action(&mut self, action: &str) -> bool {
        let completed =
            self.first && self.step == Step::Traffic && matches!(action, "next" | "routing");
        match action {
            "next" => self.next(),
            "back" => self.back(),
            _ => self.close(),
        }
        completed
    }

    pub fn next(&mut self) {
        self.displayed = None;
        self.step = match self.step {
            Step::Summary if self.first => Step::Method,
            Step::Method => Step::Traffic,
            _ => Step::None,
        };
        if self.step == Step::None {
            self.first = false;
        }
    }
    pub fn back(&mut self) {
        if self.step == Step::Traffic {
            self.step = Step::Method;
        }
    }
    pub fn close(&mut self) {
        self.pending = None;
        self.first = false;
        self.displayed = None;
        self.step = Step::None;
    }
}

/// Сводка загруженной подписки: только поля из снимка Go.
pub fn summary(s: &State, lang: Lang, group: &str) -> Vec<(String, String)> {
    let t = |ru: &'static str, en: &'static str| lang.tr(ru, en).to_owned();
    let usable = s
        .servers
        .iter()
        .filter(|v| v.availability == Availability::Available)
        .count();
    let mut facts = Vec::new();
    if !group.is_empty() {
        facts.push((t("Подписка", "Subscription"), group.to_owned()));
    }
    facts.push((
        t("Серверы", "Servers"),
        match lang {
            Lang::Ru => format!("{}, доступно {usable}", server_count(s)),
            Lang::En => format!("{}, {usable} available", server_count(s)),
        },
    ));
    if !s.server.is_empty() {
        facts.push((t("Выбран", "Selected"), server_label(&s.server)));
    }
    facts
}

/// Способ подключения для шага «Как подключаться?». Есть только то, что задаёт `scope` от Go.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Method {
    pub title: String,
    pub summary: String,
    pub pros: Vec<String>,
    pub cons: Vec<String>,
}

pub fn method(scope: Scope, lang: Lang) -> Method {
    let t = |ru: &'static str, en: &'static str| lang.tr(ru, en).to_owned();
    match scope {
        Scope::Tun => Method {
            title: t("Весь компьютер (TUN)", "Whole computer (TUN)"),
            summary: t(
                "Правила действуют для всех программ.",
                "Rules apply to all programs.",
            ),
            pros: vec![t(
                "Не нужно настраивать программы по отдельности",
                "No per-app setup",
            )],
            cons: vec![t(
                "Нужны дополнительные права и локальный прокси",
                "Requires additional permissions and the local proxy",
            )],
        },
        Scope::System => Method {
            title: t("Системный прокси", "System proxy"),
            summary: t(
                "Crown меняет системный прокси на время подключения.",
                "Crown changes the system proxy while connected.",
            ),
            pros: vec![t(
                "Совместимые приложения используют Crown автоматически",
                "Compatible apps use Crown automatically",
            )],
            cons: vec![t(
                "Другие программы могут выходить напрямую",
                "Other apps may connect directly",
            )],
        },
        Scope::Manual | Scope::Proxy => Method {
            title: t("Только прокси", "Proxy only"),
            summary: t(
                "Через Crown идут программы, в которых указан его адрес как прокси.",
                "Apps that use Crown's address as their proxy go through Crown.",
            ),
            pros: vec![
                t(
                    "Права администратора не нужны",
                    "No administrator rights needed",
                ),
                t(
                    "Системный прокси, DNS и сетевые адаптеры не меняются",
                    "System proxy, DNS and network adapters stay unchanged",
                ),
            ],
            cons: vec![
                t(
                    "Прокси нужно указать в каждой программе",
                    "Each app needs the proxy set",
                ),
                t(
                    "Программы без этой настройки идут напрямую",
                    "Apps without this setting go direct",
                ),
            ],
        },
    }
}

/// Сколько серверов помещается в подменю Трея. Остальные — в разделе «Серверы».
pub const TRAY_SERVERS: usize = 20;

/// Строка подменю «Сервер» в Трее.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct TrayServer {
    pub id: String,
    pub title: String,
    pub enabled: bool,
}

/// Подменю «Сервер» в Трее: те же строки, выбор и причины блокировки, что в разделе «Серверы».
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct TrayServers {
    pub title: String,
    pub enabled: bool,
    /// Почему выбор недоступен (неактивная строка над списком), пусто если доступен.
    pub hint: String,
    pub rows: Vec<TrayServer>,
    /// Показаны не все строки подписки.
    pub more: bool,
}

pub fn tray_servers(s: Option<&State>, lang: Lang) -> TrayServers {
    let label = lang.tr("Сервер", "Server");
    let list = server_list(s, lang, TRAY_SERVERS + 1);
    let selected = s.map(|s| s.server.as_str()).unwrap_or_default();
    let title = if selected.is_empty() {
        label.to_owned()
    } else {
        format!("{label}: {}", server_label(selected))
    };
    let enabled = !list.rows.is_empty();
    let hint = if enabled { list.hint } else { String::new() };
    let more = list.rows.len() > TRAY_SERVERS;
    let rows = list
        .rows
        .into_iter()
        .take(TRAY_SERVERS)
        .map(|r| TrayServer {
            title: if r.selected {
                format!("✓ {}", r.name)
            } else if r.selectable || r.note.is_empty() {
                r.name
            } else {
                format!("{} — {}", r.name, r.note)
            },
            enabled: r.selectable,
            id: r.id,
        })
        .collect();
    TrayServers {
        title,
        enabled,
        hint,
        rows,
        more,
    }
}

#[cfg(test)]
pub fn screen(s: &State, lang: Lang) -> Screen {
    project(s, lang, true)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::protocol::Server;

    #[test]
    fn country_codes_work_without_an_emoji_font() {
        assert_eq!(server_label("🇩🇪 Германия 2"), "[DE] Германия 2");
        assert_eq!(server_label("VPN 🇫🇮🇳🇱"), "VPN [FI][NL]");
        assert_eq!(server_label("A 🇮 B"), "A 🇮 B");
        assert_eq!(server_label("DE-3 Frankfurt"), "DE-3 Frankfurt");
    }

    #[test]
    fn managed_choices_are_shared_by_the_window_and_tray() {
        let mut s = state(Phase::Ready);
        s.servers
            .insert(0, row("g", "DE · A", Availability::Country, false, true));
        s.servers
            .insert(0, row("m", "Auto", Availability::Auto, false, true));
        let menu = tray_servers(Some(&s), Lang::Ru);
        let list = server_list(Some(&s), Lang::Ru, 100);
        assert_eq!(list.rows[0].name, "Авто");
        assert_eq!(list.rows[1].name, "Страна · DE · A");
        assert_eq!(menu.rows[1].id, list.rows[1].id);
        assert!(menu.rows[1].enabled);
        assert_eq!(list.summary, "Серверов: 4, доступно: 2");
        assert_eq!(
            server_list(Some(&s), Lang::En, 100).rows[1].name,
            "Country · DE · A"
        );
    }

    fn state(phase: Phase) -> State {
        State {
            version: 2,
            revision: 1,
            visible: true,
            phase,
            server: "Тест".into(),
            group: "Стенд".into(),
            pending: String::new(),
            error: String::new(),
            seconds: 3725,
            rx: 1536,
            tx: 10,
            port: 2081,
            listen: "127.0.0.1".into(),
            scope: Scope::Proxy,
            servers: vec![
                row("a", "Тест", Availability::Available, true, false),
                row("b", "Второй", Availability::Available, false, true),
                row("c", "Japan Tokyo", Availability::Unreachable, false, false),
                row("d", "", Availability::Unsupported, false, false),
            ],
        }
    }

    fn row(id: &str, name: &str, a: Availability, selected: bool, selectable: bool) -> Server {
        Server {
            id: id.into(),
            name: name.into(),
            availability: a,
            selected,
            selectable,
        }
    }

    #[test]
    fn retained_rows_keep_current_labels_and_refresh_the_hint() {
        let mut s = state(Phase::Connected);
        s.servers[1].selectable = false;
        let before = server_update(Some(&s), Lang::En, Some(Lang::En));
        assert!(before.rows.is_none());
        assert_eq!(before.hint, "Disconnect to change the server.");
        s.pending = "question".into();
        let after = server_update(Some(&s), Lang::En, Some(Lang::En));
        assert!(after.rows.is_none());
        assert_eq!(after.hint, "Answer the subscription request first.");
        assert_eq!(after.summary, "4 servers, 2 available");
        assert_eq!(after.hint, tray_servers(Some(&s), Lang::En).hint);
    }

    #[test]
    fn changed_or_absent_rows_and_language_switches_replace_the_model() {
        let mut s = state(Phase::Ready);
        for lang in [Lang::En, Lang::Ru] {
            for previous in [None, Some(lang.toggled())] {
                let update = server_update(Some(&s), lang, previous);
                assert_eq!(update.rows.unwrap(), servers(Some(&s), lang).rows);
            }
            let clear = server_update(None, lang, Some(lang));
            assert!(clear.rows.unwrap().is_empty());
            assert!(clear.hint.is_empty() && clear.summary.is_empty());
        }
        s.servers.clear();
        let clear = server_update(Some(&s), Lang::Ru, Some(Lang::Ru));
        assert!(clear.rows.unwrap().is_empty());
        assert!(clear.hint.contains("Добавьте"));
    }

    #[test]
    fn fixed_server_rows_use_availability_instead_of_localized_labels() {
        let mut s = state(Phase::Ready);
        for kind in [
            Availability::Auto,
            Availability::Country,
            Availability::Unsupported,
            Availability::Unreachable,
            Availability::Restricted,
            Availability::Invalid,
            Availability::Available,
        ] {
            s.servers[0].availability = kind;
            for lang in [Lang::En, Lang::Ru] {
                let v = servers(Some(&s), lang);
                assert_eq!(v.rows[0].fixed, kind == Availability::Available);
                assert!(v.rows[1].fixed);
            }
        }
    }

    #[test]
    fn server_rows_follow_go() {
        let s = state(Phase::Ready);
        let v = servers(Some(&s), Lang::Ru);
        assert_eq!(v.rows.len(), 4);
        assert!(v.rows[0].selected && !v.rows[0].selectable && v.rows[0].note == "Выбран");
        assert!(v.rows[1].selectable && v.rows[1].note.is_empty());
        assert!(!v.rows[2].selectable && v.rows[2].note.starts_with("Недоступен"));
        assert_eq!(v.rows[3].name, "Без имени");
        assert!(v.hint.is_empty());
        assert_eq!(v.summary, "Серверов: 4, доступно: 2");
        // Go заблокировал выбор: подсказка объясняет, кнопки не включаются.
        let mut busy = state(Phase::Connected);
        busy.servers[1].selectable = false;
        let v = servers(Some(&busy), Lang::En);
        assert!(v.rows.iter().all(|r| !r.selectable));
        assert_eq!(v.hint, "Disconnect to change the server.");
        busy.pending = "127.0.0.1".into();
        assert!(servers(Some(&busy), Lang::Ru).hint.contains("подписке"));
        let mut empty = state(Phase::Empty);
        empty.servers.clear();
        assert!(servers(Some(&empty), Lang::Ru).hint.contains("Добавьте"));
        assert!(servers(None, Lang::Ru).rows.is_empty());
    }

    #[test]
    fn tun_scope_has_distinct_permissions_and_no_manual_proxy_claims() {
        let mut s = state(Phase::Ready);
        s.scope = Scope::Tun;
        let v = settings(Some(&s), Lang::En, true, "Disconnected", &s.group);
        assert!(v.method.contains("TUN") && v.permissions.contains("permissions"));
        assert_ne!(
            method(Scope::Tun, Lang::Ru),
            method(Scope::Manual, Lang::Ru)
        );
    }

    #[test]
    fn system_mode_is_explicit() {
        let mut s = state(Phase::Connected);
        s.scope = Scope::System;
        assert!(screen(&s, Lang::En).tooltip.contains("System proxy"));
        for lang in [Lang::Ru, Lang::En] {
            let prefs = settings(Some(&s), lang, true, "", &s.group);
            assert_eq!(prefs.method, method(Scope::System, lang).title);
            assert_ne!(prefs.method, method(Scope::Manual, lang).title);
            assert_eq!(method(Scope::Manual, lang), method(Scope::Proxy, lang));
        }
    }

    #[test]
    fn settings_show_real_scope() {
        let s = state(Phase::Connected);
        let v = settings(Some(&s), Lang::Ru, false, "Подключено", &s.group);
        assert_eq!(v.method, "Только прокси");
        assert_eq!(v.address, "127.0.0.1:2081");
        assert!(v.permissions.contains("администратора"));
        let facts: Vec<&str> = v.facts.iter().map(|(_, value)| value.as_str()).collect();
        assert!(
            facts.contains(&"недоступен") && facts.contains(&"Стенд") && facts.contains(&"нет")
        );
        assert!(facts.contains(&"4, доступно 2"));
        let mut v6 = s.clone();
        v6.listen = "::1".into();
        assert_eq!(
            settings(Some(&v6), Lang::En, true, "", &v6.group).address,
            "[::1]:2081"
        );
        let mut off = s;
        off.port = 0;
        assert!(
            settings(Some(&off), Lang::En, true, "", &off.group)
                .address
                .is_empty()
        );
        let waiting = settings(None, Lang::En, true, "", "");
        assert!(waiting.method.is_empty() && waiting.facts.len() == 3);
    }

    #[test]
    fn wrapping_the_home_address_leaves_the_copy_target_intact() {
        let mut s = state(Phase::Ready);
        s.scope = Scope::Manual;
        s.port = 2080;
        let raw = settings(Some(&s), Lang::En, true, "", &s.group).address;
        let display = address_for_card(&raw);
        assert_eq!(raw, "127.0.0.1:2080");
        assert_eq!(display, raw);
        for port in [1, 80, 443, 2080, 12080, 65535] {
            let address = format!("127.0.0.1:{port}");
            assert_eq!(address_for_card(&address), address);
        }
        let long = "[2001:db8::1]:12080";
        let wrapped = address_for_card(long);
        assert!(wrapped.contains('\u{200b}'));
        assert!(wrapped.ends_with("]:12080"));
        assert_eq!(wrapped.replace('\u{200b}', ""), long);
        for value in ["", "[::1]:2080", "прокси:2080"] {
            assert_eq!(address_for_card(value), value);
        }
    }

    #[test]
    fn home_keeps_managed_selectors_out_of_counts_and_discards_stale_latency() {
        let mut s = state(Phase::Ready);
        s.servers[0].selected = false;
        s.servers
            .insert(0, row("auto", "Auto", Availability::Auto, true, false));
        s.servers
            .insert(1, row("country", "DE", Availability::Country, false, true));
        assert_eq!(home_server(&s, Lang::Ru, 34).0, "Авто · лучший из 2");
        assert_eq!(home_clock(65), "00:01:05");
        s.phase = Phase::Connected;
        s.server = "Auto · Berlin".into();
        assert_eq!(
            home_server(&s, Lang::Ru, 34),
            ("Авто · Berlin".into(), "34 мс".into())
        );
        s.error = "path_unconfirmed".into();
        assert!(!home_server(&s, Lang::En, 34).1.contains("34"));
    }

    #[test]
    fn each_phase_has_one_go_action() {
        let cta = |p| screen(&state(p), Lang::Ru).cta;
        assert_eq!(cta(Phase::Empty), Cta::OpenImport);
        assert_eq!(cta(Phase::Ready), Cta::Send(Action::Connect));
        assert_eq!(cta(Phase::Importing), Cta::Send(Action::Cancel));
        assert_eq!(cta(Phase::Connecting), Cta::Send(Action::Cancel));
        assert_eq!(cta(Phase::Connected), Cta::Send(Action::Disconnect));
        assert_eq!(cta(Phase::Stopping), Cta::None);
        assert_eq!(cta(Phase::Failed), Cta::Send(Action::Connect));
        let mut failed = state(Phase::Failed);
        failed.server.clear();
        assert_eq!(screen(&failed, Lang::Ru).cta, Cta::OpenImport);
        assert_eq!(waiting(Lang::Ru).cta, Cta::None);
    }

    #[test]
    fn stats_only_from_go_when_connected() {
        let on = screen(&state(Phase::Connected), Lang::Ru);
        assert_eq!(
            (on.elapsed.as_str(), on.down.as_str(), on.up.as_str()),
            ("1:02:05", "1,5 КБ/с", "10 Б/с")
        );
        assert_eq!(on.proxy, "127.0.0.1:2081");
        let off = screen(&state(Phase::Connecting), Lang::Ru);
        assert!(!off.stats && off.elapsed.is_empty() && off.proxy.is_empty());
    }

    #[test]
    fn failed_path_keeps_disconnect_and_updates_the_tray() {
        let mut s = state(Phase::Connected);
        s.error = "path_unconfirmed".into();
        let screen_en = screen(&s, Lang::En);
        assert_eq!(screen_en.heading, "No response");
        assert!(screen_en.tooltip.starts_with("Crown — No response"));
        assert!(screen_en.error.contains("still on"));
        assert_eq!(screen_en.cta, Cta::Send(Action::Disconnect));
        assert!(screen_en.stats);
        assert_eq!(screen(&s, Lang::Ru).heading, "Нет ответа");
        s.error.clear();
        assert_eq!(screen(&s, Lang::En).heading, "Connected");
    }

    #[test]
    fn retired_route_notice_follows_language_without_an_import_prompt() {
        let mut s = fresh(Phase::Failed);
        const RETIRED: &str = "Импорт маршрутных профилей недоступен. Настройте „Маршрутизацию“ или откройте ссылку в совместимой версии.";
        s.error = RETIRED.into();
        assert!(!invalid_source(&s.error));
        for lang in [Lang::En, Lang::Ru, Lang::En] {
            let v = screen(&s, lang);
            assert!(v.welcome && v.can_add && v.pending.is_empty());
            assert_eq!(v.cta, Cta::OpenImport);
            assert_eq!(v.error, lang.tr(
                RETIRED,
                "Routing profile import is unavailable. Set up Routing or open the link in a compatible version of Crown.",
            ));
            let info = settings(Some(&s), lang, false, "", "");
            assert!(info.facts.iter().any(|(_, value)| *value == v.error));
        }
    }

    #[test]
    fn invalid_import_notice_keeps_the_existing_dialog_and_localizes_last_error() {
        let mut s = fresh(Phase::Failed);
        for message in ["invalid_source", "Не удалось проверить источник подписки."]
        {
            s.error = message.into();
            assert!(invalid_source(&s.error));
            for lang in [Lang::Ru, Lang::En] {
                let v = screen(&s, lang);
                assert_eq!(
                    v.error,
                    lang.tr(
                        "Не удалось проверить источник подписки.",
                        "Could not verify the subscription source.",
                    )
                );
                let info = settings(Some(&s), lang, false, "", "");
                assert!(info.facts.iter().any(|(_, value)| *value == v.error));
            }
        }
        for message in [
            "Для проверки используйте локальную тестовую подписку.",
            "Не удалось проверить адрес подписки.",
        ] {
            s.error = message.into();
            assert!(!invalid_source(message));
            assert_eq!(screen(&s, Lang::Ru).error, message);
            assert!(screen(&s, Lang::En).error.is_ascii());
        }
    }

    #[test]
    fn error_and_pending_pass_through() {
        let mut s = state(Phase::Failed);
        s.error = "Сервер недоступен".into();
        s.pending = "sub.example.test".into();
        let v = screen(&s, Lang::En);
        assert_eq!(v.error, "Сервер недоступен");
        assert_eq!(v.pending, "sub.example.test");
        assert!(!v.can_add);
    }

    #[test]
    fn window_command_follows_go_visibility() {
        let mut s = state(Phase::Ready);
        assert_eq!(screen(&s, Lang::Ru).window_action, Action::Hide);
        s.visible = false;
        assert_eq!(screen(&s, Lang::Ru).window_action, Action::Show);
    }

    #[test]
    fn formats() {
        assert_eq!(elapsed(0), "0:00");
        assert_eq!(elapsed(59), "0:59");
        assert_eq!(elapsed(3600), "1:00:00");
        assert_eq!(speed(0, Lang::En), "0 B/s");
        assert_eq!(speed(1024 * 1024 * 3, Lang::En), "3.0 MB/s");
        assert!(speed(u64::MAX, Lang::Ru).ends_with("ГБ/с"));
    }

    #[test]
    fn private_system_language_uses_qt_source_fallback() {
        let args = ["--catalog-stream".to_owned()];
        assert_eq!(Lang::detect(&args, |_| None), Lang::En);
        assert_eq!(
            Lang::detect(&args, |k| match k {
                "LC_ALL" => Some("C.UTF-8".into()),
                "LANG" => Some("ru_RU".into()),
                _ => None,
            }),
            Lang::En
        );
        assert_eq!(
            Lang::detect(&args, |k| (k == "LANG").then(|| "ru_KZ.UTF-8".into())),
            Lang::Ru
        );
        assert_eq!(
            Lang::detect(&args, |k| (k == "CROWN_UI_LANG").then(|| "ru".into())),
            Lang::Ru
        );
    }

    #[test]
    fn language_detection() {
        let none = |_: &str| None;
        assert_eq!(Lang::detect(&[], none), Lang::Ru);
        assert_eq!(Lang::detect(&["--lang=en".into()], none), Lang::En);
        assert_eq!(
            Lang::detect(&[], |k: &str| (k == "LANG").then(|| "en_US.UTF-8".into())),
            Lang::En
        );
        assert_eq!(
            Lang::detect(&[], |k: &str| (k == "LANG").then(|| "C.UTF-8".into())),
            Lang::Ru
        );
        assert_eq!(Lang::En.toggled(), Lang::Ru);
    }

    #[test]
    fn tray_follows_invalid_dialog_across_refresh_and_reveal() {
        for error in ["invalid_source", "Не удалось проверить источник подписки."]
        {
            let mut s = fresh(Phase::Failed);
            s.port = 0;
            s.error = error.into();
            for lang in [Lang::En, Lang::Ru] {
                let mut open = opens_invalid_import(None, &s, false);
                assert!(open);
                for (visible, dismiss) in [
                    (true, false),
                    (false, false),
                    (true, true),
                    (false, false),
                    (true, false),
                ] {
                    let previous = s.clone();
                    s.visible = visible;
                    s.revision += 1;
                    assert!(!opens_invalid_import(Some(&previous), &s, false));
                    if dismiss {
                        open = false;
                    }
                    let v = project(&s, lang, open);
                    let status = if open {
                        lang.tr("Ошибка", "Error")
                    } else {
                        lang.tr("Отключено", "Disconnected")
                    };
                    assert_eq!(v.status, status);
                    assert_eq!(v.tooltip, format!("Crown — {status}"));
                    assert_eq!(
                        v.window_action,
                        if visible { Action::Hide } else { Action::Show }
                    );
                    assert_eq!(v.cta, Cta::OpenImport);
                    assert!(v.welcome && !v.error.is_empty());
                }
            }
        }
    }

    #[test]
    fn dismiss_before_refresh_keeps_last_error_and_rearms_for_a_new_import() {
        let mut s = state(Phase::Failed);
        s.error = "invalid_source".into();
        for lang in [Lang::En, Lang::Ru] {
            let open = project(&s, lang, true);
            assert!(open.warning);
            let dismissed = project(&s, lang, false);
            assert!(!dismissed.warning);
            assert_eq!(dismissed.status, lang.tr("Отключено", "Disconnected"));
            assert_eq!(dismissed.cta_label, lang.tr("Подключить", "Connect"));
            assert_eq!(dismissed.cta, Cta::Send(Action::Connect));
            assert_eq!(dismissed.error, open.error);
            let previous = s.clone();
            s.revision += 1;
            let refresh = opens_invalid_import(Some(&previous), &s, false);
            assert_eq!(project(&s, lang, refresh), dismissed);
            let retry = opens_invalid_import(Some(&previous), &s, true);
            assert_eq!(project(&s, lang, retry), open);
        }
    }

    #[test]
    fn dismiss_cannot_mask_a_new_connection_or_protection_failure() {
        for lang in [Lang::Ru, Lang::En] {
            for error in [
                "restore_required",
                "system_unavailable",
                "Connection lost",
                "Импорт маршрутных профилей недоступен. Настройте „Маршрутизацию“ или откройте ссылку в совместимой версии.",
                "Не удалось проверить адрес подписки.",
            ] {
                let mut s = state(Phase::Failed);
                s.error = error.into();
                assert!(!opens_invalid_import(None, &s, true));
                let after = project(&s, lang, false);
                assert_eq!(after, project(&s, lang, true));
                assert!(after.warning && !after.error.is_empty());
                assert_eq!(after.status, lang.tr("Ошибка", "Error"));
            }
            let mut s = state(Phase::Connected);
            s.error = "path_unconfirmed".into();
            let after = project(&s, lang, false);
            assert!(after.warning);
            assert_eq!(after.cta, Cta::Send(Action::Disconnect));
            assert_eq!(after, project(&s, lang, true));
        }
    }

    fn fresh(phase: Phase) -> State {
        let mut s = state(phase);
        s.servers.clear();
        s.server.clear();
        s.group.clear();
        s
    }

    #[test]
    fn refresh_failure_never_labels_connect_as_retry() {
        for message in [
            "Не удалось обновить подписку. Список серверов сохранён.",
            "Время ожидания ответа истекло. Список серверов сохранён.",
            "Получен неполный ответ. Список серверов сохранён.",
            "Достигнут лимит устройств подписки.",
            "Поставщик заблокировал это устройство.",
            "Поставщик требует идентификатор устройства (HWID).",
            "Провайдер прислал сообщение вместо рабочих серверов.",
            "В ответе нет серверов с поддерживаемыми настройками.",
            "В ответе подписки нет доступных серверов.",
            "Выбранный сервер больше недоступен. Выберите другой сервер.",
        ] {
            for mut s in [state(Phase::Failed), fresh(Phase::Failed)] {
                s.error = message.into();
                assert!(refresh_failed(&s));
                for lang in [Lang::En, Lang::Ru] {
                    let v = project(&s, lang, false);
                    assert!(v.warning && !v.error.is_empty());
                    assert_eq!(v.status, lang.tr("Ошибка подписки", "Subscription error"));
                    if s.server.is_empty() {
                        assert!(v.welcome);
                        assert_eq!(v.cta, Cta::OpenImport);
                    } else {
                        assert_eq!(v.cta_label, lang.tr("Подключить", "Connect"));
                        assert_eq!(v.cta, Cta::Send(Action::Connect));
                    }
                    if lang == Lang::En {
                        assert!(v.error.is_ascii());
                    } else {
                        assert_eq!(v.error, message);
                    }
                    let info = settings(Some(&s), lang, true, "", "");
                    assert!(info.facts.iter().any(|(_, value)| *value == v.error));
                }
                s.phase = Phase::Ready;
                assert!(!refresh_failed(&s));
            }
        }
        let mut s = state(Phase::Failed);
        s.error = "Соединение недоступно. Проверьте сервер и повторите подключение.".into();
        assert_eq!(
            project(&s, Lang::En, false).error,
            "Could not connect. Check the server and try again."
        );
        assert_eq!(project(&s, Lang::Ru, false).error, s.error);
        assert!(!refresh_failed(&s));
        assert_eq!(project(&s, Lang::En, false).cta_label, "Retry");
    }

    #[test]
    fn device_refusals_match_exact_owner_errors_only() {
        for (ru, en) in [
            (
                "Поставщик заблокировал это устройство.",
                "The provider blocked this device.",
            ),
            (
                "Поставщик требует идентификатор устройства (HWID).",
                "The provider requires a device ID (HWID).",
            ),
        ] {
            let mut s = state(Phase::Failed);
            s.error = ru.into();
            assert_eq!(project(&s, Lang::En, false).error, en);
            assert_eq!(project(&s, Lang::Ru, false).error, ru);
            assert!(!opens_invalid_import(None, &s, true));
            for other in [
                format!("{ru}\n"),
                format!("telemetry: {ru}"),
                en.into(),
                "deviceblocked".into(),
                "devicerequired".into(),
            ] {
                s.error = other;
                assert!(!refresh_failed(&s));
                assert_eq!(project(&s, Lang::En, false).cta_label, "Retry");
            }
        }
    }

    #[test]
    fn response_notices_require_exact_owner_errors() {
        use crate::catalog::ResultLabel;
        for (code, label) in [
            ("placeholders", ResultLabel::Placeholders),
            ("unsupported", ResultLabel::Unsupported),
            ("timeout", ResultLabel::Timeout),
            ("incomplete", ResultLabel::Incomplete),
        ] {
            let ru = label.plan_message(Lang::Ru);
            let mut s = state(Phase::Failed);
            for other in [
                format!("{ru}\n"),
                format!("telemetry: {ru}"),
                format!("{ru} Список серверов сохранён.\n"),
                label.plan_message(Lang::En).into(),
                code.into(),
            ] {
                s.error = other;
                assert!(!refresh_failed(&s));
                assert_eq!(project(&s, Lang::En, false).cta_label, "Retry");
            }
        }
    }

    #[test]
    fn repair_keeps_only_live_disconnect_available() {
        for phase in [
            Phase::Empty,
            Phase::Ready,
            Phase::Importing,
            Phase::Connecting,
            Phase::Connected,
            Phase::Stopping,
            Phase::Failed,
        ] {
            let action = screen(&state(phase), Lang::En).cta;
            assert_eq!(action.enabled(false, true), phase == Phase::Connected);
            assert!(!action.enabled(true, true));
            assert_eq!(action.enabled(false, false), action != Cta::None);
        }
    }

    #[test]
    fn zero_port_notices_keep_the_selected_server_and_owner_error() {
        let mut s = fresh(Phase::Failed);
        s.port = 0;
        s.scope = Scope::Manual;
        s.server = "West".into();
        s.servers
            .push(row("1", "West", Availability::Available, true, false));
        for (ru, en) in [
            (
                "Выберите доступный сервер в режиме «Только прокси».",
                "Proxy only mode requires an available server.",
            ),
            (
                "Профиль или настройки изменились. Обновите список серверов.",
                "The profile or settings have changed. Refresh the server list.",
            ),
        ] {
            s.error = ru.into();
            let v = screen(&s, Lang::En);
            assert!(!saved_only(&s) && !v.welcome && v.warning);
            assert_eq!(v.server, "West");
            assert_eq!(v.cta, Cta::Send(Action::Connect));
            assert_eq!(v.error, en);
            assert_eq!(s.error, ru);
            assert_eq!(screen(&s, Lang::Ru).error, ru);
            let info = settings(Some(&s), Lang::En, true, "", "");
            assert!(info.facts.iter().any(|(_, value)| value == en));
        }
    }

    #[test]
    fn stored_only_catalog_is_reachable_without_a_fake_selection() {
        let mut s = fresh(Phase::Failed);
        s.port = 0;
        s.error = "storage_only".into();
        s.servers
            .push(row("1", "West", Availability::Unsupported, false, false));
        let v = screen(&s, Lang::En);
        assert!(saved_only(&s) && !v.welcome && v.error.contains("cannot connect"));
        s.error = PROXY_ONLY_SERVER.into();
        assert_eq!(screen(&s, Lang::En), v);
        assert_eq!(
            screen(&s, Lang::Ru).error,
            "Серверы сохранены. Эта сборка не поддерживает подключение к ним."
        );
        assert_eq!(v.cta, Cta::OpenImport);
        assert_eq!(home_server(&s, Lang::En, 0).0, "No server selected");
        let list = servers(Some(&s), Lang::En);
        assert_eq!(list.rows.len(), 1);
        assert!(!list.rows[0].selectable && !list.rows[0].selected);
        s.error = "restore_required".into();
        assert_eq!(
            screen(&s, Lang::En).error,
            "Could not restore the system proxy. Check system settings and restart Crown."
        );
    }

    #[test]
    fn welcome_only_without_selected_server() {
        assert!(screen(&fresh(Phase::Empty), Lang::Ru).welcome);
        assert!(screen(&fresh(Phase::Failed), Lang::Ru).welcome);
        assert!(!screen(&fresh(Phase::Importing), Lang::Ru).welcome);
        assert!(!screen(&state(Phase::Ready), Lang::Ru).welcome);
        assert!(!screen(&state(Phase::Failed), Lang::Ru).welcome);
        assert!(!waiting(Lang::Ru).welcome);
    }

    #[test]
    fn lost_service_is_distinct_from_startup_in_window_and_tray() {
        for lang in [Lang::Ru, Lang::En] {
            let initial = waiting(lang);
            let expected = lang.tr("Состояние VPN неизвестно", "VPN state is unknown");
            let screen = lost(lang);
            assert!(screen.warning && !initial.warning);
            assert_ne!(screen.heading, initial.heading);
            assert_eq!(screen.heading, expected);
            assert_eq!(screen.status, expected);
            assert_eq!(screen.tooltip, format!("Crown — {expected}"));
            assert_eq!(screen.cta_label, lang.tr("Недоступно", "Unavailable"));
            assert_eq!(screen.cta, Cta::None);
            assert!(!screen.cta.enabled(false, false));
            assert_eq!(screen.window_action, Action::Show);
            assert_eq!(initial.cta_label, lang.tr("Подключить", "Connect"));
        }
    }

    #[test]
    fn lost_service_has_no_server_address_counters_or_prompt() {
        for lang in [Lang::Ru, Lang::En] {
            let v = lost(lang);
            assert!(!v.stats && !v.can_add && !v.welcome);
            assert!(v.server.is_empty() && v.group.is_empty() && v.proxy.is_empty());
            assert!(v.elapsed.is_empty() && v.down.is_empty() && v.up.is_empty());
            assert!(v.detail.is_empty() && v.error.is_empty() && v.pending.is_empty());
            let details = settings(None, lang, true, &v.heading, &v.group);
            assert!(details.address.is_empty() && details.method.is_empty());
            let menu = tray_servers(None, lang);
            assert!(!menu.enabled && menu.rows.is_empty() && !menu.more);
        }
    }

    #[test]
    fn status_line_names_server_only_when_connected() {
        assert_eq!(
            screen(&state(Phase::Connected), Lang::Ru).status,
            "Подключено · Тест"
        );
        assert_eq!(
            screen(&state(Phase::Connected), Lang::En).tooltip,
            "Crown — Connected · Тест"
        );
        assert_eq!(
            screen(&state(Phase::Ready), Lang::En).status,
            "Not connected"
        );
        assert_eq!(waiting(Lang::Ru).status, "Ожидание службы Crown…");
    }

    #[test]
    fn first_import_opens_summary_then_two_steps() {
        let mut o = Onboarding::default();
        o.observe(&fresh(Phase::Empty));
        o.observe(&fresh(Phase::Importing));
        assert_eq!(o.step(), Step::None);
        o.observe(&state(Phase::Ready));
        assert_eq!(o.step(), Step::Summary);
        assert!(o.first());
        o.next();
        assert_eq!(o.step(), Step::Method);
        o.next();
        assert_eq!(o.step(), Step::Traffic);
        o.back();
        assert_eq!(o.step(), Step::Method);
        o.next();
        o.next();
        assert_eq!(o.step(), Step::None);
        // Повторная загрузка той же установки: только сводка.
        o.observe(&state(Phase::Importing));
        o.observe(&state(Phase::Ready));
        assert_eq!(o.step(), Step::Summary);
        assert!(!o.first());
        o.next();
        assert_eq!(o.step(), Step::None);
    }

    fn first_method_step() -> Onboarding {
        let mut o = Onboarding::default();
        o.observe(&fresh(Phase::Importing));
        o.observe(&state(Phase::Ready));
        assert!(!o.handle_action("next"));
        assert_eq!(o.step(), Step::Method);
        o
    }

    #[test]
    fn onboarding_settings_and_close_never_complete_setup() {
        for action in ["settings", "close"] {
            let mut o = first_method_step();
            assert!(!o.handle_action(action));
            assert_eq!(o.step(), Step::None);
            assert!(!o.handle_action("next"));

            let mut o = first_method_step();
            assert!(!o.handle_action("next"));
            assert_eq!(o.step(), Step::Traffic);
            assert!(!o.handle_action(action));
            assert_eq!(o.step(), Step::None);
        }
    }

    #[test]
    fn onboarding_only_finishes_once_from_traffic() {
        for action in ["next", "routing"] {
            let mut o = first_method_step();
            assert!(!o.handle_action("next"));
            assert!(!o.handle_action("back"));
            assert_eq!(o.step(), Step::Method);
            assert!(!o.handle_action("next"));
            assert_eq!(o.step(), Step::Traffic);
            assert!(o.handle_action(action));
            assert_eq!(o.step(), Step::None);
            assert!(!o.handle_action(action));
        }
    }

    #[test]
    fn no_onboarding_without_successful_import() {
        let mut o = Onboarding::default();
        // Запуск с уже загруженной подпиской.
        o.observe(&state(Phase::Ready));
        assert_eq!(o.step(), Step::None);
        // Ошибка загрузки.
        o.observe(&state(Phase::Importing));
        let mut failed = state(Phase::Failed);
        failed.error = "Не удалось загрузить".into();
        o.observe(&failed);
        assert_eq!(o.step(), Step::None);
        // Отмена: importing → stopping → ready.
        o.observe(&state(Phase::Importing));
        o.observe(&state(Phase::Stopping));
        o.observe(&state(Phase::Ready));
        assert_eq!(o.step(), Step::None);
        // Пустой список после загрузки не считается подпиской.
        o.observe(&fresh(Phase::Importing));
        o.observe(&fresh(Phase::Ready));
        assert_eq!(o.step(), Step::None);
        o.observe(&state(Phase::Importing));
        o.observe(&state(Phase::Ready));
        o.close();
        assert_eq!(o.step(), Step::None);
    }

    #[test]
    fn built_in_group_is_localized_without_translating_matching_customer_names() {
        let mut s = state(Phase::Ready);
        s.group = "Мои серверы".into();
        s.server = s.group.clone();
        let label = group_label(&s.group, Lang::En, true);
        assert_eq!(label, "My servers");
        let facts = summary(&s, Lang::En, label);
        assert_eq!(facts[0].1, label);
        assert_eq!(facts.last().unwrap().1, s.server);
        assert!(
            settings(Some(&s), Lang::En, true, "", label)
                .facts
                .iter()
                .any(|(key, value)| key == "Subscription" && value == label)
        );
        assert_eq!(group_label(&s.group, Lang::Ru, true), s.group);
        assert_eq!(group_label(&s.group, Lang::En, false), s.group);
        assert_eq!(group_label("My servers", Lang::Ru, false), "My servers");
        assert_eq!(group_label("", Lang::En, true), "");
    }

    #[test]
    fn summary_uses_go_fields_only() {
        let s = state(Phase::Ready);
        let v = summary(&s, Lang::Ru, &s.group);
        assert_eq!(
            v,
            vec![
                ("Подписка".into(), "Стенд".into()),
                ("Серверы".into(), "4, доступно 2".into()),
                ("Выбран".into(), "Тест".into()),
            ]
        );
        let mut bare = state(Phase::Ready);
        bare.group.clear();
        bare.server.clear();
        assert_eq!(summary(&bare, Lang::En, &bare.group).len(), 1);
    }

    #[test]
    fn method_matches_scope() {
        for lang in [Lang::Ru, Lang::En] {
            let m = method(Scope::Proxy, lang);
            assert!(!m.title.is_empty() && m.pros.len() == 2 && m.cons.len() == 2);
        }
        assert_eq!(method(Scope::Proxy, Lang::Ru).title, "Только прокси");
    }

    #[test]
    fn tray_submenu_follows_server_rows() {
        let s = state(Phase::Ready);
        let v = tray_servers(Some(&s), Lang::Ru);
        assert_eq!(v.title, "Сервер: Тест");
        assert!(v.enabled && v.hint.is_empty() && !v.more);
        assert_eq!(v.rows[0].title, "✓ Тест");
        assert!(!v.rows[0].enabled);
        assert_eq!(
            (v.rows[1].title.as_str(), v.rows[1].enabled),
            ("Второй", true)
        );
        assert!(v.rows[2].title.starts_with("Japan Tokyo — Недоступен") && !v.rows[2].enabled);
        assert_eq!(v.rows[1].id, "b");
        // Go заблокировал выбор: строки неактивны, причина видна в меню.
        let mut busy = state(Phase::Connected);
        busy.servers[1].selectable = false;
        let v = tray_servers(Some(&busy), Lang::En);
        assert!(v.rows.iter().all(|r| !r.enabled));
        assert_eq!(v.hint, "Disconnect to change the server.");
        // Длинный список укорачивается, остальное — в окне.
        let mut long = state(Phase::Ready);
        long.servers = (0..TRAY_SERVERS + 5)
            .map(|i| row(&i.to_string(), "x", Availability::Available, false, true))
            .collect();
        let v = tray_servers(Some(&long), Lang::En);
        assert_eq!(v.rows.len(), TRAY_SERVERS);
        assert!(v.more);
        let none = tray_servers(None, Lang::En);
        assert!(!none.enabled && none.rows.is_empty() && none.title == "Server");
        let empty = tray_servers(Some(&fresh(Phase::Empty)), Lang::Ru);
        assert!(!empty.enabled && empty.hint.is_empty());
    }

    #[test]
    fn labels_are_translated() {
        let (ru, en) = (labels(Lang::Ru), labels(Lang::En));
        for (a, b) in [
            (ru.welcome_title, en.welcome_title),
            (ru.confirm_title, en.confirm_title),
            (ru.added_title, en.added_title),
            (ru.method_title, en.method_title),
            (ru.traffic_title, en.traffic_title),
            (ru.all_servers, en.all_servers),
            (ru.stand_note, en.stand_note),
        ] {
            assert!(!a.is_empty() && !b.is_empty() && a != b);
        }
    }
}
