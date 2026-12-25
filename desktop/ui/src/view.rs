//! Чистое представление снимка Go: подписи, доступное основное действие, форматы.
//! Не знает о Slint, поэтому проверяется модульными тестами.
use crate::protocol::{Action, Phase, State};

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
    pub pending: String,
    pub tooltip: String,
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
        _ => String::new(),
    };
    let stats = s.phase == Phase::Connected;
    let (window_action, window_label) = if s.visible {
        (Action::Hide, t("Скрыть окно", "Hide window"))
    } else {
        (Action::Show, t("Открыть Crown", "Show Crown"))
    };
    let tooltip = if has_server && s.phase == Phase::Connected {
        format!("Crown — {heading}: {}", s.server)
    } else {
        format!("Crown — {heading}")
    };
    Screen {
        heading,
        detail,
        error: s.error.clone(),
        cta_label,
        cta,
        server: s.server.clone(),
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
            format!("127.0.0.1:{}", s.port)
        } else {
            String::new()
        },
        can_add: matches!(s.phase, Phase::Empty | Phase::Ready | Phase::Failed)
            && s.pending.is_empty(),
        pending: s.pending.clone(),
        tooltip,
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
        confirm_title: t("Загрузить подписку?", "Load subscription?"),
        confirm_body: t(
            "Crown обратится к этому адресу только после подтверждения:",
            "Crown contacts this address only after you confirm:",
        ),
        confirm: t("Загрузить", "Load"),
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
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn state(phase: Phase) -> State {
        State {
            version: 1,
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
        }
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
}
