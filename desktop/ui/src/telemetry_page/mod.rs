//! Display only. The coordinator decides consent and accepts no log contents,
//! subscription identity or backend addresses from this page.
use crate::ui::{CrownWindow, TelemetryBridge};
use serde::Deserialize;
use serde_json::Value;
use slint::ComponentHandle;

#[derive(Default, Deserialize)]
#[serde(default)]
struct State {
    mode: String,
    delivered: String,
    waiting: i32,
    failed: String,
    failure: String,
    pending: bool,
    can_refresh: bool,
    can_send: bool,
    send: String,
    number: String,
    sent: String,
    history_error: bool,
    position: i32,
    count: i32,
    entry: Option<Entry>,
    #[serde(skip)]
    alert: Alert,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Entry {
    when: String,
    status: String,
    lines: Vec<Line>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Line {
    key: String,
    before: String,
    after: String,
    skipped: String,
}

fn tr(ru: bool, english: &'static str, russian: &'static str) -> &'static str {
    if ru { russian } else { english }
}

// The counter belongs to one consent session. Keep it as a decimal string
// across the Slint boundary, where an int would truncate a large sequence.
// No external text (including dates and setting values) enters the banner.
#[derive(Debug, Default, PartialEq)]
struct Alert {
    sequence: String,
    en: &'static str,
    ru: &'static str,
}

impl Alert {
    fn read(value: &Value) -> Option<Self> {
        let seq = value.get("seq")?.as_u64().filter(|n| *n > 0)?;
        let status = value.get("entry")?.get("status")?.as_str()?;
        if !matches!(status, "applied" | "partially_skipped") {
            return None;
        }
        Some(Self {
            sequence: seq.to_string(),
            en: status_label(status, false)?,
            ru: status_label(status, true)?,
        })
    }
}

fn status_label(status: &str, ru: bool) -> Option<&'static str> {
    Some(match status {
        "applied" => tr(ru, "Applied", "Применено"),
        "partially_skipped" => tr(ru, "Applied in part", "Применено частично"),
        "rejected" => tr(ru, "Rejected", "Отклонено"),
        "" => tr(ru, "Pending", "Ожидает применения"),
        _ => return None,
    })
}

impl State {
    fn read(data: Option<&Value>) -> Self {
        let mut state = data
            .and_then(|v| Self::deserialize(v).ok())
            .unwrap_or_default();
        if !matches!(
            state.mode.as_str(),
            "enabled" | "farewell" | "off" | "blocked" | "unconfigured" | "loading" | "unavailable"
        ) || !(0..=100).contains(&state.count)
            || !(0..=state.count).contains(&state.position)
            || state.waiting < 0
        {
            return Self::default();
        }
        if state.mode == "enabled" {
            state.alert = data
                .and_then(|v| v.get("alert"))
                .and_then(Alert::read)
                .unwrap_or_default();
        }
        state.can_refresh &= state.mode == "unavailable";
        state.can_send &=
            state.mode == "enabled" && !matches!(state.send.as_str(), "busy" | "unavailable");
        if !matches!(state.mode.as_str(), "enabled" | "farewell") || !valid_number(&state.number) {
            state.number.clear();
        }
        state
    }

    fn failure(&self, ru: bool) -> String {
        if self.failed.is_empty() {
            return String::new();
        }
        let reason = match self.failure.as_str() {
            "no_network" => tr(ru, "No network", "Нет сети"),
            "rejected" => tr(ru, "The server refused the data", "Сервер отклонил данные"),
            "waiting" => tr(ru, "The server asked to wait", "Сервер попросил подождать"),
            "unreachable" => tr(ru, "The server is unreachable", "Сервер недоступен"),
            _ => tr(ru, "Delivery failed", "Не удалось доставить отчёты"),
        };
        format!("{} · {reason}", self.failed)
    }

    fn result(&self, ru: bool) -> &'static str {
        match self.send.as_str() {
            "busy" => tr(
                ru,
                "Sending… This can take up to two minutes.",
                "Отправляем… Это может занять до двух минут.",
            ),
            "sent" if !self.number.is_empty() => tr(
                ru,
                "Log sent. Give the number below to support.",
                "Журнал отправлен. Сообщите номер ниже поддержке.",
            ),
            "queued" => tr(
                ru,
                "The log will be sent when a connection is available.",
                "Журнал отправится, когда появится связь.",
            ),
            "rejected" => tr(
                ru,
                "The server did not accept the log.",
                "Сервер не принял журнал.",
            ),
            "unavailable" => tr(
                ru,
                "Sending a log is unavailable.",
                "Отправка журнала недоступна.",
            ),
            "failed" => tr(
                ru,
                "Could not collect or send the log. Try again later.",
                "Не удалось собрать или отправить журнал. Повторите позже.",
            ),
            _ => "",
        }
    }

    fn history(&self, ru: bool) -> String {
        let Some(e) = &self.entry else {
            return String::new();
        };
        let author = tr(ru, "Administrator", "Администратор");
        let Some(status) = status_label(&e.status, ru) else {
            return String::new();
        };
        let mut text = format!("{} · {author}\n{status}", e.when);
        if e.status != "rejected" {
            for line in e.lines.iter().take(12) {
                if let Some(s) = line.describe(ru) {
                    text.push('\n');
                    text.push_str(&s);
                }
            }
        }
        text
    }
}

impl Line {
    fn value(&self, raw: &str, ru: bool) -> Option<String> {
        match self.key.as_str() {
            "traffic_mode" => Some(
                match raw {
                    "auto" => tr(ru, "Intelligence", "Авто"),
                    "smart" => tr(ru, "Standard", "Умный"),
                    "whitelist" => tr(ru, "Whitelists", "Белые списки"),
                    "apps" => tr(ru, "Selected apps only", "Только выбранные приложения"),
                    "custom" => tr(ru, "Own rules", "Свои правила"),
                    _ => return None,
                }
                .into(),
            ),
            "vpn_ipv6" => Some(
                match raw {
                    "true" => tr(ru, "on", "вкл."),
                    "false" => tr(ru, "off", "выкл."),
                    _ => return None,
                }
                .into(),
            ),
            "sub_auto_update" => Some(match raw.parse::<u32>().ok()? {
                0 => tr(ru, "off", "выкл.").into(),
                n if ru => format!("каждые {n} мин"),
                n => format!("every {n} min"),
            }),
            "mtu" => Some(raw.parse::<u32>().ok()?.to_string()),
            "select_server" if raw.is_empty() => {
                Some(tr(ru, "automatic choice", "автоматически").into())
            }
            "select_server" | "direct_dns" | "remote_dns" if !raw.is_empty() => {
                Some(raw.to_owned())
            }
            _ => None,
        }
    }

    fn describe(&self, ru: bool) -> Option<String> {
        let title = match self.key.as_str() {
            "traffic_mode" => tr(ru, "Traffic mode", "Режим трафика"),
            "remote_dns" => tr(ru, "Remote DNS", "Удалённый DNS"),
            "direct_dns" => tr(ru, "Direct DNS", "Прямой DNS"),
            "mtu" => "MTU",
            "vpn_ipv6" => tr(ru, "IPv6 in the VPN", "IPv6 в VPN"),
            "sub_auto_update" => tr(ru, "Subscription auto-update", "Автообновление подписок"),
            "split_tunnel" => tr(ru, "Split tunneling", "Раздельное туннелирование"),
            "update_subscription" => tr(ru, "Subscription update", "Обновление подписки"),
            "reconnect" => tr(ru, "Reconnect", "Переподключение"),
            "select_server" => tr(ru, "Server", "Сервер"),
            "run_repair" => tr(ru, "Repair", "Починка"),
            "send_log" => tr(
                ru,
                "The administrator asked for the log",
                "Администратор запросил журнал",
            ),
            _ => return None,
        };
        if !self.skipped.is_empty() {
            let reason = match self.skipped.as_str() {
                "service_off" if self.key == "reconnect" => {
                    tr(ru, "VPN was off", "VPN был выключен")
                }
                "service_off" => tr(
                    ru,
                    "applies on the next connection",
                    "при следующем подключении",
                ),
                "not_remote" if self.key == "traffic_mode" => tr(
                    ru,
                    "Selected apps only is unavailable on desktop",
                    "Режим «Только выбранные приложения» недоступен на компьютере",
                ),
                "not_remote" => tr(ru, "unavailable on desktop", "недоступно на компьютере"),
                _ => tr(ru, "not applied", "не применено"),
            };
            // With the VPN off the selection was saved. Keep its actual
            // target alongside the reason, as in the Qt history.
            if self.key == "select_server" {
                let target = self.value(&self.after, ru)?;
                return Some(format!("{title} · {target} — {reason}"));
            }
            return Some(format!("{title} — {reason}"));
        }
        let Some(after) = self.value(&self.after, ru) else {
            return Some(title.into());
        };
        if !self.before.is_empty()
            && let Some(before) = self.value(&self.before, ru)
        {
            return Some(format!("{title} · {before} → {after}"));
        }
        Some(format!("{title} · {after}"))
    }
}

fn valid_number(s: &str) -> bool {
    (1..=64).contains(&s.len())
        && s.bytes()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, b'-' | b'_' | b'.'))
}

pub fn install(window: &CrownWindow) {
    let weak = window.as_weak();
    window
        .global::<TelemetryBridge>()
        .on_command(move |command| {
            if let Some(window) = weak.upgrade() {
                if command == "telemetrysend" && !window.global::<TelemetryBridge>().get_can_send()
                {
                    return;
                }
                if command == "telemetryhistory" {
                    let b = window.global::<TelemetryBridge>();
                    if !b.get_alert_sequence().is_empty() {
                        b.set_alert_opened(true);
                    }
                }
                window.invoke_command(command);
            }
        });
    let weak = window.as_weak();
    // Keep the clipboard alive while this window owns the X11 selection.
    let clipboard = std::cell::RefCell::new(None);
    window.global::<TelemetryBridge>().on_copy(move || {
        if let Some(window) = weak.upgrade() {
            let b = window.global::<TelemetryBridge>();
            let number = b.get_number();
            if valid_number(&number) {
                let mut slot = clipboard.borrow_mut();
                if slot.is_none() {
                    *slot = arboard::Clipboard::new().ok();
                }
                let copied = slot
                    .as_mut()
                    .is_some_and(|c| c.set_text(number.to_string()).is_ok());
                b.set_copy_state(if copied { 1 } else { -1 });
            }
        }
    });
}

pub fn update(window: &CrownWindow, data: Option<&Value>) {
    let s = State::read(data);
    let b = window.global::<TelemetryBridge>();
    b.set_failure_ru(s.failure(true).into());
    b.set_failure_en(s.failure(false).into());
    b.set_result_ru(s.result(true).into());
    b.set_result_en(s.result(false).into());
    b.set_entry_ru(s.history(true).into());
    b.set_entry_en(s.history(false).into());
    b.set_mode(s.mode.into());
    // Replayed frames must not reopen an alert the user has just read.
    // An empty frame also clears the marker for a new consent session.
    if b.get_alert_sequence().as_str() != s.alert.sequence {
        b.set_alert_en(s.alert.en.into());
        b.set_alert_ru(s.alert.ru.into());
        b.set_alert_sequence(s.alert.sequence.into());
        b.set_alert_opened(false);
    }
    b.set_delivered(s.delivered.into());
    b.set_waiting(s.waiting);
    b.set_pending(s.pending);
    b.set_can_refresh(s.can_refresh);
    b.set_can_send(s.can_send);
    if b.get_number().as_str() != s.number {
        b.set_copy_state(0)
    }
    b.set_number(s.number.into());
    b.set_sent(s.sent.into());
    b.set_history_error(s.history_error || (s.position > 0 && s.entry.is_none()));
    b.set_position(s.position);
    b.set_count(s.count);
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn only_a_live_unavailable_status_offers_refresh() {
        let live = json!({"mode":"unavailable","can_refresh":true,"can_send":true});
        let state = State::read(Some(&live));
        assert!(state.can_refresh && !state.can_send);
        assert!(!State::read(None).can_refresh);
        for frame in [
            json!({"mode":"unavailable"}),
            json!({"mode":"unavailable","can_refresh":false}),
            json!({"mode":"unavailable","can_refresh":"true"}),
            json!({"mode":"unavailable","can_refresh":true,"count":101}),
        ] {
            assert!(!State::read(Some(&frame)).can_refresh);
        }
        for mode in [
            "off",
            "enabled",
            "farewell",
            "unconfigured",
            "blocked",
            "loading",
            "invalid",
        ] {
            let frame = json!({"mode":mode,"can_refresh":true,"history_error":true});
            let state = State::read(Some(&frame));
            assert!(!state.can_refresh);
            if mode != "invalid" {
                assert!(state.history_error);
            }
        }
    }

    #[test]
    fn unavailable_and_farewell_never_allow_uploads() {
        for mode in ["unconfigured", "off", "blocked", "farewell", "invalid"] {
            let frame = json!({"mode":mode,"can_send":true,"number":"SECRET\n"});
            let s = State::read(Some(&frame));
            assert!(!s.can_send && s.number.is_empty());
        }
        assert!(!State::read(None).can_send);
        let invalid = json!({"mode":"enabled","can_send":true,"count":101});
        assert!(!State::read(Some(&invalid)).can_send);
        let valid = json!({"mode":"enabled","can_send":true,"number":"K7F2","send":"sent"});
        let s = State::read(Some(&valid));
        assert!(s.can_send && s.number == "K7F2");
        assert!(s.result(false).contains("sent"));
    }

    #[test]
    fn localized_history_shows_changes_and_skips_but_never_rejected_payloads() {
        let mut frame = json!({"mode":"off","position":1,"count":2,"entry":{
            "status":"partially_skipped","when":"2026-12-10 12:45",
            "lines":[{"key":"mtu","before":"1400","after":"1450"},
            {"key":"sub_auto_update","after":"0"},
            {"key":"traffic_mode","skipped":"not_remote","after":"SECRET"},
            {"key":"reconnect","skipped":"service_off"},
            {"key":"unknown","after":"SECRET"}]}});
        let s = State::read(Some(&frame));
        assert!(s.history(true).contains("1400 → 1450"));
        assert!(s.history(true).contains("выключен"));
        assert!(s.history(false).contains("Selected apps only"));
        assert!(s.history(false).contains("Subscription auto-update · off"));
        assert!(s.history(true).contains("Автообновление подписок · выкл."));
        assert!(!s.history(false).contains("SECRET"));
        frame["entry"]["status"] = json!("rejected");
        let s = State::read(Some(&frame));
        assert!(s.history(false).contains("Rejected"));
        assert!(!s.history(true).contains("1450"));
    }

    #[test]
    fn only_a_live_enabled_owner_can_present_an_alert() {
        let mut frame = json!({"mode":"enabled","alert":{"seq":1,"entry":{"status":"applied"}}});
        let first = State::read(Some(&frame)).alert;
        assert_eq!(
            first,
            Alert {
                sequence: "1".into(),
                en: "Applied",
                ru: "Применено"
            }
        );
        assert_eq!(State::read(Some(&frame)).alert, first);
        for mode in [
            "off",
            "farewell",
            "unavailable",
            "blocked",
            "loading",
            "unconfigured",
            "invalid",
        ] {
            frame["mode"] = json!(mode);
            assert_eq!(State::read(Some(&frame)).alert, Alert::default());
        }
        frame["mode"] = json!("enabled");
        assert_eq!(State::read(None).alert, Alert::default());
        assert_eq!(
            State::read(Some(&json!({"mode":"enabled"}))).alert,
            Alert::default()
        );
        assert_eq!(State::read(Some(&frame)).alert, first);
        frame["count"] = json!(101);
        assert_eq!(State::read(Some(&frame)).alert, Alert::default());
    }

    #[test]
    fn invalid_alerts_do_not_break_telemetry() {
        for alert in [
            json!(null),
            json!({"seq":1}),
            json!({"seq":1,"entry":{}}),
            json!({"seq":1,"entry":{"status":"SECRET"}}),
            json!({"seq":1,"entry":{"status":"rejected"}}),
            json!({"seq":1,"entry":{"status":""}}),
            json!({"entry":{"status":"applied"}}),
            json!({"seq":0,"entry":{"status":"applied"}}),
            json!({"seq":-1,"entry":{"status":"applied"}}),
            json!({"seq":"1","entry":{"status":"applied"}}),
            json!({"seq":1.5,"entry":{"status":"applied"}}),
        ] {
            let frame = json!({"mode":"enabled","alert":alert,"count":3});
            let state = State::read(Some(&frame));
            assert_eq!(state.alert, Alert::default());
            assert_eq!(state.mode, "enabled");
            assert_eq!(state.count, 3);
        }
    }

    #[test]
    fn localized_alerts_use_history_status_only_and_preserve_the_counter() {
        for (status, en, ru) in [
            ("partially_skipped", "Applied in part", "Применено частично"),
            ("applied", "Applied", "Применено"),
        ] {
            let entry = json!({"status":status,"when":"SECRET","lines":[
                {"key":"select_server","after":"SECRET"},{"key":"remote_dns","before":"SECRET"}]});
            let frame = json!({"mode":"enabled","alert":{"seq":u64::MAX,"entry":entry}});
            let alert = State::read(Some(&frame)).alert;
            assert_eq!(
                alert,
                Alert {
                    sequence: u64::MAX.to_string(),
                    en,
                    ru
                }
            );
        }
    }

    #[test]
    fn history_keeps_the_selected_target_with_the_vpn_off() {
        for (target, en, ru) in [
            ("", "automatic choice", "автоматически"),
            ("North", "North", "North"),
        ] {
            let frame = json!({"mode":"enabled","position":1,"count":1,"entry":{
                "status":"applied","lines":[{"key":"select_server","after":target,"skipped":"service_off"}]}});
            let s = State::read(Some(&frame));
            assert!(
                s.history(false)
                    .contains(&format!("Server · {en} — applies on the next connection"))
            );
            assert!(
                s.history(true)
                    .contains(&format!("Сервер · {ru} — при следующем подключении"))
            );
        }
    }

    #[test]
    fn error_categories_do_not_echo_transport_diagnostics() {
        let frame = json!({"mode":"enabled","failure":"raw secret","failed":"2026-12-26 12:30","send":"busy","can_send":true});
        let s = State::read(Some(&frame));
        assert!(!s.can_send);
        assert!(s.failure(false).contains("Delivery failed"));
        assert!(!s.failure(true).contains("secret"));
    }
}
