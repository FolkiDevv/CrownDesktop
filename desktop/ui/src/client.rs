//! Commands available only to the private library renderer. Go owns all
//! persisted settings, subscription state, checks and game results.
use crate::catalog::ResultLabel;
use crate::link::Request;
use crate::protocol::{self, Action, Command};
use crate::ui::{CrownWindow, GameBridge};
use serde::Deserialize;
use serde_json::Value;
use slint::ComponentHandle;
use slint::winit_030::{
    EventResult, WinitWindowAccessor,
    winit::event::{ElementState, WindowEvent},
};

pub fn request(name: &str) -> Option<Request> {
    let (kind, raw) = name.split_once(':').unwrap_or((name, ""));
    let action = Action::parse(kind)?;
    let value = match action {
        Action::Game | Action::Pages | Action::Routing | Action::Protection | Action::Startup => {
            let v: Value = serde_json::from_str(raw).ok()?;
            let fields = v.as_object()?;
            if action == Action::Startup {
                let revision = fields.get("revision")?.as_str()?;
                if fields.len() != 2
                    || revision.is_empty()
                    || !revision.bytes().all(|b| b.is_ascii_digit())
                    || !["login", "connect"]
                        .iter()
                        .any(|key| fields.get(*key).is_some_and(Value::is_boolean))
                {
                    return None;
                }
            }
            if matches!(action, Action::Routing | Action::Protection) {
                let revision = fields.get("revision")?.as_str()?;
                if revision.is_empty() || revision.trim() != revision {
                    return None;
                }
                if action == Action::Routing {
                    fields.get("reconnect")?.as_bool()?;
                    if fields.contains_key("saved") {
                        if !crate::parity_pages::valid_selection(&v) {
                            return None;
                        }
                    } else if fields.len() != 3
                        || !["mode", "service", "add", "change", "remove", "offset"]
                            .iter()
                            .any(|key| fields.contains_key(*key))
                    {
                        return None;
                    }
                } else if fields.len() != 2
                    || ![
                        "tun",
                        "grant",
                        "kill_switch",
                        "mtu",
                        "ipv6",
                        "strict_route",
                        "remote_dns",
                        "direct_dns",
                        "dns_cache",
                        "reset_dns",
                    ]
                    .iter()
                    .any(|key| fields.contains_key(*key))
                {
                    return None;
                }
            }
            if action == Action::Pages {
                if fields.len() != 1 {
                    return None;
                }
                let (key, value) = fields.iter().next()?;
                let valid = match key.as_str() {
                    "updates" => crate::parity_pages::valid_update(value),
                    "hotkeys" => crate::parity_pages::valid_hotkey(value),
                    "card" => crate::parity_pages::valid_card(value),
                    "experience" => crate::parity_pages::valid_experience(value),
                    "port" => matches!(value.as_u64(), Some(2080..=2095)),
                    "disable_source" | "restore_source" => value
                        .as_u64()
                        .is_some_and(|id| id > 0 && id <= i64::MAX as u64),
                    "refresh_hours" => matches!(value.as_u64(), Some(0 | 1 | 6 | 12 | 24)),
                    _ => false,
                };
                if !valid {
                    return None;
                }
            }
            v
        }
        Action::Language if matches!(raw, "ru" | "en" | "auto") => raw.into(),
        Action::Theme if matches!(raw, "light" | "dark" | "system") => raw.into(),
        Action::Gamename if name.contains(':') && raw.len() <= 256 => raw.into(),
        Action::Onboarded
        | Action::Telemetryrefresh
        | Action::Telemetrysend
        | Action::Telemetryhistory
        | Action::Telemetryprev
        | Action::Telemetrynext
        | Action::Leaderboard
            if name == kind =>
        {
            return Some(Request::Action(action));
        }
        _ => return None,
    };
    let envelope = Command {
        value: Some(value.clone()),
        ..Command::new(u64::MAX, action)
    };
    protocol::encode(&envelope).ok()?;
    Some(Request::Value(action, value))
}

// X11 reports initial focus on MapNotify and size on the first ConfigureNotify.
// Only a deactivation or an actual size change dismisses the intro.
fn dismisses_intro(
    event: &WindowEvent,
    focused: &mut bool,
    prior_size: impl FnOnce() -> slint::PhysicalSize,
) -> bool {
    match event {
        WindowEvent::Focused(next) => std::mem::replace(focused, *next) && !next,
        WindowEvent::Resized(size) => {
            let old = prior_size();
            (old.width, old.height) != (size.width, size.height)
        }
        WindowEvent::MouseInput {
            state: ElementState::Pressed,
            ..
        } => true,
        _ => false,
    }
}

pub fn install(window: &CrownWindow) {
    let weak = window.as_weak();
    let mut focused = false;
    window.window().on_winit_window_event(move |native, event| {
        if let Some(window) = weak.upgrade() {
            #[cfg(target_os = "macos")]
            crate::visible_area::on_event(&window, event);
            #[cfg(target_os = "windows")]
            crate::work_area::on_event(&window, event);
            // Latch real user interaction even if Slint coalesces a fast
            // hide/show or focus change before the owner can respond.
            let lost = focused && matches!(event, WindowEvent::Focused(false));
            let input = matches!(
                event,
                WindowEvent::DroppedFile(_)
                    | WindowEvent::MouseInput {
                        state: ElementState::Pressed,
                        ..
                    }
                    | WindowEvent::KeyboardInput { .. }
                    | WindowEvent::Touch(_)
            );
            if lost
                || matches!(
                    event,
                    WindowEvent::Occluded(true) | WindowEvent::CloseRequested
                )
                || (input && !window.get_clipboard_question())
            {
                window.set_welcome_interrupted(true);
                if window.get_clipboard_question() {
                    crate::post(crate::Event::DismissWelcome);
                }
            }
            if dismisses_intro(event, &mut focused, || native.size()) {
                let game = window.global::<GameBridge>();
                if game.get_intro() {
                    game.invoke_input("skip".into(), 0);
                }
            }
            match event {
                WindowEvent::Focused(focused) => {
                    if window.get_window_focused() != *focused {
                        window.set_window_focused(*focused);
                        // Slint may coalesce a rapid blur and refocus. Reset
                        // both edges even for the same pending question.
                        window.invoke_reset_answer();
                    }
                    #[cfg(target_os = "windows")]
                    if *focused {
                        crate::motion::refresh(&window);
                    }
                    // A fast refocus can coalesce Slint property notifications.
                    if !focused {
                        crate::game::pause(&window);
                    }
                }
                WindowEvent::DroppedFile(path) if can_import(&window) => {
                    crate::import_input::drop_file(&window, path);
                }
                _ => {}
            }
        }
        EventResult::Propagate
    });
}

pub fn can_import(window: &CrownWindow) -> bool {
    window.get_s().can_add
        && window.get_step() == 0
        && !window.get_invalid_import()
        && window.get_window_shown()
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn first_map_is_not_deactivation_or_resize() {
        use slint::winit_030::winit::event::{DeviceId, MouseButton};
        let mut focused = false;
        let mut dismiss =
            |event| dismisses_intro(&event, &mut focused, || slint::PhysicalSize::new(980, 680));
        assert!(!dismiss(WindowEvent::Focused(false)));
        assert!(!dismiss(WindowEvent::Resized((980, 680).into())));
        assert!(!dismiss(WindowEvent::Focused(true)));
        assert!(!dismiss(WindowEvent::Focused(true)));
        assert!(dismiss(WindowEvent::Focused(false)));
        assert!(!dismiss(WindowEvent::Focused(false)));
        assert!(dismiss(WindowEvent::Resized((979, 680).into())));
        assert!(dismiss(WindowEvent::Resized((980, 681).into())));
        assert!(dismiss(WindowEvent::MouseInput {
            device_id: DeviceId::dummy(),
            state: ElementState::Pressed,
            button: MouseButton::Left,
        }));
    }

    #[test]
    fn experience_commands_require_an_action_and_current_revision() {
        for action in ["on", "off", "reset"] {
            let value = json!({"experience":{"action":action,"revision":"7"}});
            assert_eq!(
                request(&format!("pages:{value}")),
                Some(Request::Value(Action::Pages, value))
            );
        }
        for bad in [
            json!({"action":"on"}),
            json!({"action":"reset","revision":"0"}),
            json!({"action":"learn","revision":"7"}),
            json!({"action":"off","revision":"7","enabled":true}),
        ] {
            assert!(request(&format!("pages:{}", json!({"experience":bad}))).is_none());
        }
    }

    #[test]
    fn card_requests_are_bound_to_opaque_handles_and_revision() {
        let card = json!({"id":"0011aabbccddeeff","revision":"7","action":"rename","name":"West"});
        let value = json!({"card":card});
        assert_eq!(
            request(&format!("pages:{value}")),
            Some(Request::Value(Action::Pages, value))
        );
        for bad in [
            json!({"revision":"7","action":"show"}),
            json!({"id":"0011aabbccddeeff","action":"ping"}),
            json!({"id":"0011aabbccddeeff","revision":"7","action":"account","url":"https://example.invalid"}),
            json!({"id":"0011aabbccddeeff","revision":"7","action":"rename","name":"https://example.invalid"}),
        ] {
            assert!(request(&format!("pages:{}", json!({"card":bad}))).is_none());
        }
    }

    #[test]
    fn private_actions_only_accept_their_wire_value() {
        for (command, expected) in [
            (
                "game:{\"op\":\"tick\",\"width\":752}",
                Request::Value(Action::Game, json!({"op":"tick","width":752})),
            ),
            (
                "game:{\"op\":\"press\"}",
                Request::Value(Action::Game, json!({"op":"press"})),
            ),
            (
                "pages:{\"port\":2080}",
                Request::Value(Action::Pages, json!({"port":2080})),
            ),
            (
                "pages:{\"refresh_hours\":0}",
                Request::Value(Action::Pages, json!({"refresh_hours":0})),
            ),
            (
                r#"protection:{"revision":"r","tun":true}"#,
                Request::Value(Action::Protection, json!({"revision":"r","tun":true})),
            ),
            (
                r#"routing:{"revision":"r","reconnect":true,"mode":"smart"}"#,
                Request::Value(
                    Action::Routing,
                    json!({"revision":"r","reconnect":true,"mode":"smart"}),
                ),
            ),
            (
                r#"startup:{"revision":"1","login":true}"#,
                Request::Value(Action::Startup, json!({"revision":"1","login":true})),
            ),
            (
                r#"startup:{"revision":"52","connect":false}"#,
                Request::Value(Action::Startup, json!({"revision":"52","connect":false})),
            ),
            ("theme:dark", Request::Value(Action::Theme, json!("dark"))),
            (
                "language:auto",
                Request::Value(Action::Language, json!("auto")),
            ),
            ("telemetrysend", Request::Action(Action::Telemetrysend)),
            ("leaderboard", Request::Action(Action::Leaderboard)),
            (
                "gamename:a:b",
                Request::Value(Action::Gamename, json!("a:b")),
            ),
        ] {
            assert_eq!(request(command), Some(expected));
        }
        for bad in [
            r#"routing:{"mode":"smart","revision":"r"}"#,
            r#"routing:{"mode":"smart","revision":"r","reconnect":null}"#,
            r#"routing:{"mode":"smart","revision":"r","reconnect":false,"remove":1}"#,
            r#"protection:{"tun":true}"#,
            r#"protection:{"revision":"","grant":true}"#,
            r#"protection:{"revision":"r","grant":true,"tun":true}"#,
            r#"startup:{"revision":"r","login":true}"#,
            r#"startup:{"revision":"8","connect":true,"login":false}"#,
            r#"startup:{"revision":"8","connect":"true"}"#,
            "game:1",
            "gamescore:1000",
            "theme",
            "language:fr",
            "pages:{}",
            "pages:{\"port\":1}",
            "pages:{\"refresh_hours\":2}",
            "telemetrysend:",
            "pages:{\"port\":2081,\"refresh_hours\":1}",
            "select:x",
            "hello",
        ] {
            assert_eq!(request(bad), None, "{bad}");
        }
        assert!(
            request(&format!(
                "game:{{\"input\":\"{}\"}}",
                "x".repeat(protocol::MAX_LINE_BYTES)
            ))
            .is_none()
        );
    }
}

/// Keep the Home summary on the effective route, independent of which
/// page of individual rules the user is browsing in Settings.
#[derive(Default, Debug)]
pub struct ConnectionControls {
    pub route: String,
    saved_routes: bool,
    finding: String,
    pub rules: i32,
    pub paused: bool,
    pub tun_available: bool,
    pub locked: bool,
    pub kill_switch: bool,
}

pub struct RouteCard {
    pub title: &'static str,
    pub detail: &'static str,
    pub warning: bool,
}

impl ConnectionControls {
    // Match Qt ModeCard. A retained finding from a previous connection
    // must not describe a network while the owner is off or disconnecting.
    pub fn route_card(
        &self,
        phase: Option<protocol::Phase>,
        tun: bool,
        lang: crate::view::Lang,
    ) -> RouteCard {
        use protocol::Phase;
        let t = |ru, en| lang.tr(ru, en);
        let auto = t("Интеллектуальный", "Intelligence");
        let standard = t("Интеллектуальный · Стандартный", "Intelligence · Standard");
        let (title, detail, warning) = match self.route.as_str() {
            "auto" if !matches!(phase, Some(Phase::Connecting | Phase::Connected)) => (
                auto,
                t(
                    "Определим режим при подключении",
                    "The mode is chosen when you connect",
                ),
                false,
            ),
            "auto" => match self.finding.as_str() {
                "whitelist" => (
                    t(
                        "Интеллектуальный · Белые списки",
                        "Intelligence · Whitelists",
                    ),
                    t(
                        "Найдены белые списки: весь трафик через VPN",
                        "Whitelists found: all traffic through the VPN",
                    ),
                    true,
                ),
                "normal" => (
                    standard,
                    t(
                        "Обычная сеть: российские сайты — напрямую, остальные — через VPN",
                        "Ordinary network: Russian sites go direct, the rest through the VPN",
                    ),
                    false,
                ),
                "no_internet" => (
                    standard,
                    t(
                        "В этой сети пока нет интернета: проверяем ещё раз",
                        "No internet in this network yet: checking again",
                    ),
                    false,
                ),
                _ => (auto, t("Проверяем сеть…", "Checking the network…"), false),
            },
            "smart" => (
                t("Стандартный", "Standard"),
                t(
                    "Российские сайты — напрямую, остальные — через VPN",
                    "Russian sites go direct, the rest through the VPN",
                ),
                false,
            ),
            "whitelist" => (
                t("Белые списки", "Whitelists"),
                t(
                    "Весь трафик через VPN, кроме локальной сети",
                    "All traffic through the VPN except the local network",
                ),
                phase == Some(Phase::Connected),
            ),
            "custom" if self.saved_routes => (
                t("Сохранённые маршруты", "Saved routes"),
                t("Посмотреть правила и DNS", "Review routing rules and DNS"),
                false,
            ),
            "custom" => (
                t("Свои правила", "Own rules"),
                t(
                    "Заданы в классическом интерфейсе",
                    "Set in the classic interface",
                ),
                false,
            ),
            "proxy" => (
                t("Через VPN", "Through the VPN"),
                if tun {
                    t("Весь компьютер", "Whole computer")
                } else {
                    t("Весь трафик прокси", "All proxy traffic")
                },
                false,
            ),
            _ => (t("Недоступно", "Unavailable"), "", false),
        };
        RouteCard {
            title,
            detail,
            warning,
        }
    }

    pub fn from_pages(pages: Option<&Value>) -> Self {
        let Some(p) = pages else {
            return Self::default();
        };
        let routing = &p["routing"];
        let protection = &p["protection"];
        let saved_routes = routing.get("saved").is_some();
        let mode = if saved_routes {
            "custom"
        } else {
            routing["mode"]
                .as_str()
                .or_else(|| p["route"].as_str())
                .unwrap_or_default()
        };
        let rules = routing["total"]
            .as_u64()
            .unwrap_or_else(|| routing["rules"].as_array().map_or(0, |v| v.len() as u64));
        let kill_switch = protection["kill_switch"] == true;
        Self {
            route: mode.into(),
            saved_routes,
            finding: routing["finding"].as_str().unwrap_or_default().into(),
            rules: i32::try_from(rules).unwrap_or(i32::MAX),
            paused: matches!(mode, "whitelist" | "custom") || routing["overrides"] == false,
            tun_available: protection["tun_available"] == true && protection["editable"] == true,
            locked: protection["tun"] == true || kill_switch,
            kill_switch,
        }
    }
}

/// Only the coordinator knows which plan is active. The source browser can
/// show another subscription, even one whose display name is identical.
#[derive(Default, Debug)]
pub struct HomeDetails {
    pub name: String,
    pub usage: String,
    pub share: Option<f32>,
    pub notice: String,
    pub expires: String,
    pub local: String,
    pub storage: String,
}

pub(crate) fn quota_size(n: u64, lang: crate::view::Lang) -> String {
    let labels = match lang {
        crate::view::Lang::En => ["KB", "MB", "GB", "TB"],
        crate::view::Lang::Ru => ["КБ", "МБ", "ГБ", "ТБ"],
    };
    let mut value = n as f64 / 1024.;
    let mut unit = 0;
    while unit < 3 && value >= 1024. {
        unit += 1;
        value /= 1024.;
    }
    let rounded = if value >= 10. {
        value.round()
    } else {
        (value * 10.).round() / 10.
    };
    let text = format!("{rounded} {}", labels[unit]);
    if lang == crate::view::Lang::Ru {
        text.replace('.', ",")
    } else {
        text
    }
}

impl HomeDetails {
    pub fn from_pages(pages: Option<&Value>, lang: crate::view::Lang) -> Self {
        let mut d = Self::default();
        let Some(p) = pages else { return d };
        let count = p["pending_count"].as_u64().unwrap_or_default();
        let unavailable = p["pending_unavailable"].as_u64().unwrap_or_default();
        if count > 0 {
            d.local = format!(
                "{} {count}",
                lang.tr(
                    "Серверов для добавления в «Мои серверы»:",
                    "Servers to add to “My servers”:"
                )
            );
            if unavailable > 0 {
                d.storage = format!(
                    "{} {unavailable}. {}",
                    lang.tr("Только для хранения:", "Storage only:"),
                    lang.tr(
                        "Подключиться к этим серверам в этой сборке нельзя.",
                        "You cannot connect to these servers in this build."
                    )
                );
            }
        }
        let plan = &p["plan"];
        d.name = plan["name"].as_str().unwrap_or_default().into();
        if let Some(used) = plan["used"].as_u64() {
            let total = plan["total"].as_u64().unwrap_or_default();
            if total == 0 {
                d.usage = lang.tr("Безлимитный трафик", "Unlimited traffic").into();
            } else {
                let left = total.saturating_sub(used);
                d.share = Some(left as f32 / total as f32);
                let left = quota_size(left, lang);
                let total = quota_size(total, lang);
                d.usage = match lang {
                    crate::view::Lang::En => format!("{left} left of {total}"),
                    crate::view::Lang::Ru => format!("Осталось {left} из {total}"),
                };
            }
        }
        let mut notice = plan
            .get("notice")
            .filter(|value| value.is_string())
            .and_then(|value| ResultLabel::deserialize(value).ok());
        if notice == Some(ResultLabel::Failed)
            && let Some(reason) = ResultLabel::fetch_failure(&plan["failure"])
        {
            notice = Some(reason);
        }
        if let Some(label) = notice {
            d.notice = label.plan_message(lang).into();
        }
        if let Some(date) = plan["expires"].as_str().filter(|s| !s.is_empty()) {
            let label = crate::catalog::expiry_label(notice, lang);
            d.expires = format!("{label} {date} UTC");
        }
        d
    }
}

#[cfg(test)]
mod details_tests {
    use super::*;
    use crate::view::Lang;
    use serde_json::json;

    #[test]
    fn intelligence_findings_apply_to_the_active_connection_only() {
        use protocol::Phase;
        let card = |mode: &str, finding: &str, phase, lang| {
            ConnectionControls::from_pages(Some(
                &json!({"routing":{"mode":mode,"finding":finding}}),
            ))
            .route_card(Some(phase), false, lang)
        };
        for phase in [Phase::Ready, Phase::Stopping, Phase::Failed] {
            let off = card("auto", "whitelist", phase, Lang::En);
            assert!(
                !off.warning
                    && off.title == "Intelligence"
                    && off.detail.contains("when you connect")
            );
        }
        let live = card("auto", "whitelist", Phase::Connected, Lang::Ru);
        assert!(live.warning && live.title == "Интеллектуальный · Белые списки");
        for finding in ["", "checking"] {
            assert_eq!(
                card("auto", finding, Phase::Connecting, Lang::En).detail,
                "Checking the network…"
            );
        }
        assert!(
            card("auto", "normal", Phase::Connected, Lang::En)
                .detail
                .starts_with("Ordinary network")
        );
        assert!(
            card("auto", "no_internet", Phase::Connected, Lang::En)
                .detail
                .starts_with("No internet")
        );
        assert!(card("whitelist", "", Phase::Connected, Lang::En).warning);
        assert!(!card("whitelist", "", Phase::Ready, Lang::En).warning);
        assert!(!card("smart", "whitelist", Phase::Connected, Lang::En).warning);
        assert_eq!(
            card("unavailable", "", Phase::Connected, Lang::En).title,
            "Unavailable"
        );
    }

    #[test]
    fn effective_controls_ignore_rule_pagination_and_block_legacy_mode_changes() {
        let value = json!({"route":"unavailable","routing":{"mode":"custom","total":23,"rules":[{"id":11}]},"protection":{"tun_available":true,"editable":false,"kill_switch":true}});
        let c = ConnectionControls::from_pages(Some(&value));
        assert_eq!(c.route, "custom");
        assert_eq!(c.rules, 23);
        assert!(c.locked && c.paused && !c.tun_available);
        let c = ConnectionControls::from_pages(Some(
            &json!({"routing":{"mode":"smart","overrides":true},"protection":{"tun":true}}),
        ));
        assert!(c.locked && !c.paused);
        assert!(!ConnectionControls::from_pages(None).tun_available);
    }

    #[test]
    fn plan_warnings_follow_only_the_owner_notice() {
        for (code, ru, en) in [
            (
                "deviceblocked",
                "Поставщик заблокировал это устройство.",
                "The provider blocked this device.",
            ),
            (
                "devicerequired",
                "Поставщик требует идентификатор устройства (HWID).",
                "The provider requires a device ID (HWID).",
            ),
            ("expired", "Срок подписки истёк.", "Subscription expired."),
            ("exhausted", "Трафик закончился.", "Traffic quota used up."),
            (
                "expiring",
                "До конца подписки не более 3 дней.",
                "Subscription expires within 3 days.",
            ),
            (
                "low",
                "Осталось мало трафика.",
                "Traffic quota is running low.",
            ),
            (
                "failed",
                "Не удалось обновить подписку.",
                "Could not refresh the subscription.",
            ),
        ] {
            let p = json!({"plan":{"notice":code}});
            for (lang, expected) in [(Lang::En, en), (Lang::Ru, ru)] {
                assert_eq!(HomeDetails::from_pages(Some(&p), lang).notice, expected);
            }
        }
        for notice in [
            json!("updated"),
            json!("cancelled"),
            json!("EXPIRED"),
            json!("DeviceBlocked"),
            json!("devicerequired\n"),
            json!({"deviceblocked":null}),
            json!({"low":null}),
            Value::Null,
        ] {
            let p =
                json!({"plan":{"notice":notice,"used":10,"total":10,"expires":"2000-01-01 00:00"}});
            assert!(
                HomeDetails::from_pages(Some(&p), Lang::En)
                    .notice
                    .is_empty()
            );
        }
    }

    #[test]
    fn local_storage_warning_and_quota_come_from_same_snapshot() {
        let p = json!({"pending_count":3,"pending_unavailable":2,
                     "plan":{"name":"A","used":512,"total":2048}});
        let d = HomeDetails::from_pages(Some(&p), Lang::En);
        assert!(
            d.local.contains('3')
                && d.storage.contains('2')
                && d.storage.contains("cannot connect")
        );
        assert_eq!(d.share, Some(0.75));
        assert_eq!(d.usage, "1.5 KB left of 2 KB");
        let p = json!({"plan":{"name":"A","used":4096,"total":2048}});
        let d = HomeDetails::from_pages(Some(&p), Lang::Ru);
        assert_eq!(d.share, Some(0.));
        assert!(d.local.is_empty() && d.storage.is_empty());
        assert_eq!(HomeDetails::from_pages(None, Lang::Ru).share, None);
    }
}
