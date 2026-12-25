//! Чистое представление снимка Go: подписи, доступное основное действие, форматы.
//! Не знает о Slint, поэтому проверяется модульными тестами.
use crate::protocol::{Action, Availability, Phase, Scope, State};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Lang {
    Ru,
    En,
}

impl Lang {
    /// `--lang=en|ru`, затем CROWN_UI_LANG, LC_ALL, LC_MESSAGES, LANG. По умолчанию русский.
    pub fn detect(args: &[String], env: impl Fn(&str) -> Option<String>) -> Self {
        let pick = |v: &str| match v.get(..2).map(str::to_ascii_lowercase).as_deref() {
            Some("en") => Some(Lang::En),
            Some("ru") => Some(Lang::Ru),
            _ => None,
        };
        if let Some(v) = args.iter().find_map(|a| a.strip_prefix("--lang=")) {
            return pick(v).unwrap_or(Lang::Ru);
        }
        ["CROWN_UI_LANG", "LC_ALL", "LC_MESSAGES", "LANG"]
            .iter()
            .filter_map(|k| env(k).filter(|v| !v.is_empty()))
            .find_map(|v| pick(&v))
            .unwrap_or(Lang::Ru)
    }
    pub fn toggled(self) -> Self {
        match self {
            Lang::Ru => Lang::En,
            Lang::En => Lang::Ru,
        }
    }
    fn tr(self, ru: &'static str, en: &'static str) -> &'static str {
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

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Screen {
    pub heading: String,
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

pub fn screen(s: &State, lang: Lang) -> Screen {
    let t = |ru, en| lang.tr(ru, en).to_owned();
    let has_server = !s.server.is_empty();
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
            t("Загрузка подписки…", "Loading subscription…"),
            t("Отменить", "Cancel"),
            Cta::Send(Action::Cancel),
        ),
        Phase::Connecting => (
            t("Подключение…", "Connecting…"),
            t("Отменить", "Cancel"),
            Cta::Send(Action::Cancel),
        ),
        Phase::Connected => (
            t("Подключено", "Connected"),
            t("Отключить", "Disconnect"),
            Cta::Send(Action::Disconnect),
        ),
        Phase::Stopping => (
            t("Отключение…", "Disconnecting…"),
            t("Отключение…", "Disconnecting…"),
            Cta::None,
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
    let status = if has_server && s.phase == Phase::Connected {
        format!("{heading} · {}", server_label(&s.server))
    } else {
        heading.clone()
    };
    let tooltip = format!("Crown — {status}");
    let welcome = cta == Cta::OpenImport;
    Screen {
        heading,
        detail,
        error: s.error.clone(),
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
            "Чтобы подключиться, добавьте подписку по ссылке. Crown спросит подтверждение, прежде чем что-либо загрузить.",
            "To connect, add a subscription link. Crown asks you to confirm before it downloads anything.",
        ),
        stand_note: t(
            "Это тестовая сборка: она принимает только ссылку локального тестового стенда.",
            "This is a test build: it accepts only the local test stand link.",
        ),
        where_title: t("Где взять ссылку?", "Where do I get a link?"),
        where_body: t(
            "Её даёт VPN-сервис: в личном кабинете на сайте, в Telegram-боте или в письме.",
            "Your VPN service provides it: in your account on its website, in a Telegram bot or by email.",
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
        traffic_title: t("Что идёт через Crown", "What goes through Crown"),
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

fn availability_note(a: Availability, lang: Lang) -> &'static str {
    match a {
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
        .map(|v| ServerRow {
            id: v.id.clone(),
            name: if v.name.is_empty() {
                lang.tr("Без имени", "Unnamed").to_owned()
            } else {
                server_label(&v.name)
            },
            note: if v.selected {
                lang.tr("Выбран", "Selected").to_owned()
            } else {
                availability_note(v.availability, lang).to_owned()
            },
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
    let locked = s
        .servers
        .iter()
        .any(|v| v.availability == Availability::Available && !v.selected && !v.selectable);
    let hint = if rows.is_empty() {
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
        Lang::Ru => format!("Серверов: {}, доступно: {usable}", rows.len()),
        Lang::En => format!("{} servers, {usable} available", rows.len()),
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

pub fn settings(s: Option<&State>, lang: Lang, tray_ok: bool, status: &str) -> Settings {
    let t = |ru: &'static str, en: &'static str| lang.tr(ru, en).to_owned();
    let (method, address, scope, permissions) = match s {
        Some(s) => match s.scope {
            Scope::Proxy => (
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
            if s.group.is_empty() {
                none()
            } else {
                s.group.clone()
            },
        ));
        facts.push((
            t("Серверы", "Servers"),
            match lang {
                Lang::Ru => format!("{}, доступно {usable}", s.servers.len()),
                Lang::En => format!("{}, {usable} available", s.servers.len()),
            },
        ));
        facts.push((
            t("Последняя ошибка", "Last error"),
            if s.error.is_empty() {
                none()
            } else {
                s.error.clone()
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
    /// Сводка загруженной подписки поверх окна.
    Summary,
    /// «Как подключаться?» на всё окно.
    Method,
    /// «Что идёт через Crown» на всё окно.
    Traffic,
}

/// Знакомство открывает только успешная загрузка подписки, которую закончил Go:
/// снимок `importing` сменился на `ready` без ошибки и со списком серверов.
/// Если до этого серверов не было, после сводки идут два шага, иначе только сводка.
#[derive(Debug, Default)]
pub struct Onboarding {
    step: Step,
    first: bool,
    had_servers: bool,
    last: Option<Phase>,
}

impl Onboarding {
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
    pub fn step(&self) -> Step {
        self.step
    }
    /// Сводка первой подписки ведёт к двум шагам.
    pub fn first(&self) -> bool {
        self.first
    }
    pub fn next(&mut self) {
        self.step = match self.step {
            Step::Summary if self.first => Step::Method,
            Step::Method => Step::Traffic,
            _ => Step::None,
        };
    }
    pub fn back(&mut self) {
        if self.step == Step::Traffic {
            self.step = Step::Method;
        }
    }
    pub fn close(&mut self) {
        self.step = Step::None;
    }
}

/// Сводка загруженной подписки: только поля из снимка Go.
pub fn summary(s: &State, lang: Lang) -> Vec<(String, String)> {
    let t = |ru: &'static str, en: &'static str| lang.tr(ru, en).to_owned();
    let usable = s
        .servers
        .iter()
        .filter(|v| v.availability == Availability::Available)
        .count();
    let mut facts = Vec::new();
    if !s.group.is_empty() {
        facts.push((t("Подписка", "Subscription"), s.group.clone()));
    }
    facts.push((
        t("Серверы", "Servers"),
        match lang {
            Lang::Ru => format!("{}, доступно {usable}", s.servers.len()),
            Lang::En => format!("{}, {usable} available", s.servers.len()),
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
        Scope::Proxy => Method {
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
    let list = servers(s, lang);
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
    fn settings_show_real_scope() {
        let s = state(Phase::Connected);
        let v = settings(Some(&s), Lang::Ru, false, "Подключено");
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
            settings(Some(&v6), Lang::En, true, "").address,
            "[::1]:2081"
        );
        let mut off = s;
        off.port = 0;
        assert!(settings(Some(&off), Lang::En, true, "").address.is_empty());
        let waiting = settings(None, Lang::En, true, "");
        assert!(waiting.method.is_empty() && waiting.facts.len() == 3);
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

    fn fresh(phase: Phase) -> State {
        let mut s = state(phase);
        s.servers.clear();
        s.server.clear();
        s.group.clear();
        s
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
    fn summary_uses_go_fields_only() {
        let v = summary(&state(Phase::Ready), Lang::Ru);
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
        assert_eq!(summary(&bare, Lang::En).len(), 1);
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
