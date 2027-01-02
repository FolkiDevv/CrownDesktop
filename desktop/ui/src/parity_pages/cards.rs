use serde_json::Value;

pub(super) fn handle(id: &str) -> bool {
    id.len() == 16
        && id
            .bytes()
            .all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase())
}

pub(super) fn valid_revision(revision: &str) -> bool {
    revision
        .parse::<i64>()
        .is_ok_and(|r| r > 0 && r.to_string() == revision)
}

fn display_name(name: &str) -> bool {
    !name.is_empty()
        && name.len() <= 96
        && name.trim() == name
        && !name.chars().any(|c| {
            c.is_control()
                || matches!(c,
            '/' | '\\' | ':' | '@' | '?' | '#' | '=' | '\u{fffd}' | '\u{061c}' |
            '\u{200e}'..='\u{200f}' | '\u{2028}'..='\u{202e}' | '\u{2066}'..='\u{2069}')
        })
}

pub(crate) fn valid_card(value: &Value) -> bool {
    let Some(fields) = value.as_object() else {
        return false;
    };
    let Some(rev) = value["revision"].as_str() else {
        return false;
    };
    if !value["id"].as_str().is_some_and(handle) || !valid_revision(rev) {
        return false;
    }
    match value["action"].as_str() {
        Some(
            "show" | "refresh" | "ping" | "account" | "support" | "prepare" | "connect" | "remove"
            | "undo" | "refresh_all" | "cancel_all",
        ) => fields.len() == 3,
        Some("rename") => fields.len() == 4 && value["name"].as_str().is_some_and(display_name),
        _ => false,
    }
}

use crate::ui::{CrownWindow, PagesBridge};
use serde::Deserialize;
use serde_json::json;
use slint::{ComponentHandle, SharedString};

#[derive(Default, Deserialize)]
#[serde(default)]
pub(super) struct Cards {
    pub(super) revision: String,
    browse: bool,
    refresh: bool,
    edit: bool,
    prepare: bool,
    connect: String,
    remove: bool,
    remove_selected: bool,
    undo: String,
    source: String,
    label: String,
    account: bool,
    support: bool,
    link_failed: bool,
    current: String,
    ping: String,
    millis: u64,
    pub(super) personal: Vec<String>,
    has_sources: bool,
}

pub(super) fn request(action: &str, id: &str, revision: &str, name: &str) -> Option<String> {
    let mut card = json!({"action":action,"id":id,"revision":revision});
    if action == "rename" {
        card["name"] = json!(name.trim());
    }
    valid_card(&card).then(|| format!("pages:{}", json!({"card":card})))
}

pub(super) fn install(window: &CrownWindow) {
    let weak = window.as_weak();
    let bridge = window.global::<PagesBridge>();
    bridge.on_valid_name(|name| display_name(name.trim()));
    bridge.on_card(move |action, id, revision, name| {
        let Some(window) = weak.upgrade() else { return };
        let bridge = window.global::<PagesBridge>();
        if revision != bridge.get_card_revision()
            || window.get_page() != 1
            || window.get_step() != 0
            || !window.get_s().pending.is_empty()
            || window.get_invalid_import()
        {
            return;
        }
        let allowed = match action.as_str() {
            "prepare" => bridge.get_card_prepare(),
            "connect" => bridge.get_card_connect() == id && window.get_s().cta_enabled,
            "remove" => bridge.get_card_edit() && bridge.get_card_remove(),
            "undo" => bridge.get_card_edit() && bridge.get_card_undo() == id,
            // Home closes an existing source before asking to show its target.
            // Go checks the revision and the closed browser on receipt.
            "show" => {
                bridge.get_card_browse()
                    || (!bridge.get_source_id().is_empty()
                        && (bridge.get_home_card() == id || bridge.get_problem_card() == id))
            }
            "refresh" => bridge.get_card_refresh(),
            "rename" => bridge.get_card_edit(),
            "ping" => bridge.get_ping_id() == id && bridge.get_ping_state() != "checking",
            "support" => bridge.get_card_source() == id && bridge.get_card_support(),
            "account" => bridge.get_card_source() == id && bridge.get_card_account(),
            _ => false,
        };
        if allowed && let Some(message) = request(&action, &id, &revision, &name) {
            window.invoke_command(message.into());
        }
    });
}

// Titles, hosts and the browser position do not identify a subscription.
fn home_targets<'a>(cards: &Cards, pages: Option<&'a Value>) -> (&'a str, &'a str) {
    let Some(p) = pages else { return ("", "") };
    if !valid_revision(&cards.revision) || !cards.has_sources {
        return ("", "");
    }
    let key = |value: &'a Value| value.as_str().filter(|s| handle(s)).unwrap_or_default();
    (key(&p["plan"]["card"]), key(&p["problem_card"]))
}

// These optional labels describe already validated Home targets. They never
// identify a subscription or participate in an action or duplicate check.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct HomeSource<'a> {
    position: i32,
    count: i32,
    #[serde(default)]
    name: &'a str,
}

// A display alias may be suitable for editing but too sensitive for a warning
// or a screen reader. Check the entire name before shortening it.
fn warning_name(name: &str) -> bool {
    display_name(name)
        && name.chars().any(char::is_alphabetic)
        && name.chars().all(|c| {
            (c.is_alphanumeric() || matches!(c, ' ' | '-'))
                && !matches!(c, '\u{115f}' | '\u{1160}' | '\u{3164}' | '\u{ffa0}')
        })
        && !name.split(' ').any(|word| {
            (word.len() > 24 && word.is_ascii())
                || (word.len() >= 16 && word.bytes().all(|b| b.is_ascii_hexdigit()))
        })
}

fn home_source(value: Option<&Value>, id: &str, ru: bool) -> String {
    let Some(source) = value.and_then(|v| HomeSource::deserialize(v).ok()) else {
        return String::new();
    };
    let HomeSource {
        position,
        count,
        name,
    } = source;
    if !handle(id) || count < 2 || !(1..=count).contains(&position) {
        return String::new();
    }
    let mut label = if ru {
        format!("Подписка {position} из {count}")
    } else {
        format!("Subscription {position} of {count}")
    };
    if warning_name(name) {
        const LIMIT: usize = 24;
        label.push_str(" · ");
        if name.chars().count() > LIMIT {
            let short: String = name.chars().take(LIMIT - 1).collect();
            label.push_str(short.trim_end());
            label.push('…');
        } else {
            label.push_str(name);
        }
    }
    label
}

pub(super) fn update(bridge: &PagesBridge<'_>, cards: &Cards, pages: Option<&Value>, ru: bool) {
    let (home, problem) = home_targets(cards, pages);
    bridge.set_home_card(home.into());
    bridge.set_problem_card(problem.into());
    bridge.set_problem_source(
        home_source(pages.and_then(|p| p.get("problem_source")), problem, ru).into(),
    );
    bridge.set_plan_source(home_source(pages.and_then(|p| p.get("plan_source")), home, ru).into());
    bridge.set_card_revision(cards.revision.as_str().into());
    bridge.set_card_browse(cards.browse);
    bridge.set_card_refresh(cards.refresh);
    bridge.set_card_edit(cards.edit);
    bridge.set_card_prepare(cards.prepare);
    bridge.set_card_connect(cards.connect.as_str().into());
    bridge.set_card_remove(cards.remove);
    bridge.set_card_remove_selected(cards.remove_selected);
    bridge.set_card_undo(cards.undo.as_str().into());
    bridge.set_card_account(cards.account);
    bridge.set_card_support(cards.support);
    bridge.set_card_link_failed(cards.link_failed);
    bridge.set_card_source(cards.source.as_str().into());
    bridge.set_card_label(cards.label.as_str().into());
    // The compact header can retain the batch and revision alone. Keep
    // individual inspection reachable without enabling card mutations.
    bridge.set_card_sources(
        cards.has_sources || cards.revision.is_empty() || bridge.get_batch_total() != "0",
    );
    bridge.set_ping_id(cards.current.as_str().into());
    bridge.set_ping_state(cards.ping.as_str().into());
    bridge.set_ping_value(if cards.ping == "measured" {
        cards.millis.to_string().into()
    } else {
        SharedString::new()
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    const ID: &str = "ed410068ca3ea43f";

    #[test]
    fn home_source_localizes_matching_targets_and_keeps_equal_names_distinct() {
        let cards = Cards {
            revision: "9".into(),
            has_sources: true,
            ..Default::default()
        };
        let other = "0123456789abcdef";
        let mut pages = json!({
            "plan":{"card":ID,"notice":"empty"},
            "problem_card":other,
            "plan_source":{"position":1,"count":2,"name":"South"},
            "problem_source":{"position":2,"count":2,"name":"South"}
        });
        let (plan, problem) = home_targets(&cards, Some(&pages));
        assert_eq!(
            home_source(pages.get("plan_source"), plan, true),
            "Подписка 1 из 2 · South"
        );
        assert_eq!(
            home_source(pages.get("problem_source"), problem, false),
            "Subscription 2 of 2 · South"
        );
        pages["problem_card"] = json!("invalid");
        let (plan, problem) = home_targets(&cards, Some(&pages));
        assert!(home_source(pages.get("problem_source"), problem, true).is_empty());
        assert_eq!(
            home_source(pages.get("plan_source"), plan, false),
            "Subscription 1 of 2 · South"
        );
    }

    #[test]
    fn home_source_requires_strict_shape_position_and_handle() {
        let valid = json!({"position":2,"count":2});
        assert_eq!(home_source(Some(&valid), ID, true), "Подписка 2 из 2");
        assert_eq!(home_source(Some(&valid), ID, false), "Subscription 2 of 2");
        assert!(home_source(None, ID, false).is_empty());
        for id in ["", "Aa1234567890ffff", "trial", "0123456789abcdef0"] {
            assert!(home_source(Some(&valid), id, false).is_empty());
        }
        for bad in [
            json!(null),
            json!([]),
            json!({}),
            json!({"count":2}),
            json!({"position":1}),
            json!({"position":2,"count":2,"id":ID}),
            json!({"position":1,"count":1}),
            json!({"position":0,"count":2}),
            json!({"position":-1,"count":2}),
            json!({"position":3,"count":2}),
            json!({"position":1,"count":2147483648_u64}),
            json!({"position":1,"count":"2"}),
            json!({"position":true,"count":2}),
            json!({"position":1.0,"count":2}),
            json!({"position":1,"count":2.5}),
            json!({"position":2,"count":2,"name":null}),
            json!({"position":2,"count":2,"name":[]}),
        ] {
            assert!(home_source(Some(&bad), ID, true).is_empty());
        }
    }

    #[test]
    fn home_source_never_displays_unsafe_names_or_partial_tokens() {
        for name in [
            "",
            "  ",
            "---",
            "0091",
            " West",
            "East ",
            "provider.example",
            "https://foo.test",
            "x@y",
            "tag=secret",
            "x\nY",
            "A\u{200b}z",
            "A\u{202e}z",
            "A\u{3164}z",
            "East/West",
            "0123456789abcdef",
            "A bbbbbbbbbbbbbbbb",
            "abcdefghijklmnopqrstuvwxy",
            &"Я".repeat(49),
            &format!("{}@hidden", "Ю".repeat(32)),
        ] {
            let source = json!({"position":7,"count":9,"name":name});
            assert_eq!(home_source(Some(&source), ID, false), "Subscription 7 of 9");
        }
    }

    #[test]
    fn home_source_truncates_at_unicode_boundaries_only_when_needed() {
        let label =
            |name: &str| home_source(Some(&json!({"position":2,"count":3,"name":name})), ID, true);
        let full = "С".repeat(24);
        assert_eq!(label(&full), format!("Подписка 2 из 3 · {full}"));
        let short = "京".repeat(23);
        assert_eq!(
            label(&"京".repeat(32)),
            format!("Подписка 2 из 3 · {short}…")
        );
        assert_eq!(
            label("Север 12-Восток"),
            "Подписка 2 из 3 · Север 12-Восток"
        );
        assert_eq!(
            label("North region service 2026"),
            "Подписка 2 из 3 · North region service 20…"
        );
    }

    #[test]
    fn home_targets_are_independent_and_revision_bound() {
        let other = "0123456789abcdef";
        let mut cards = Cards {
            has_sources: true,
            revision: "7".into(),
            ..Default::default()
        };
        let mut pages = json!({"plan":{"card":ID},"problem_card":other});
        assert_eq!(home_targets(&cards, Some(&pages)), (ID, other));
        pages["plan"]["card"] = json!("invalid");
        assert_eq!(home_targets(&cards, Some(&pages)), ("", other));
        pages["problem_card"] = json!(ID);
        pages["plan"]["card"] = json!(ID);
        assert_eq!(home_targets(&cards, Some(&pages)), (ID, ID));
        cards.revision = "07".into();
        assert_eq!(home_targets(&cards, Some(&pages)), ("", ""));
        cards.revision = "8".into();
        cards.has_sources = false;
        assert_eq!(home_targets(&cards, Some(&pages)), ("", ""));
        assert_eq!(home_targets(&cards, None), ("", ""));
    }

    #[test]
    fn only_opaque_handles_and_scoped_actions_are_accepted() {
        for action in [
            "show", "refresh", "account", "support", "ping", "prepare", "connect", "remove", "undo",
        ] {
            let cmd = request(action, ID, "16", "").unwrap();
            assert!(crate::client::request(&cmd).is_some());
        }
        for id in [
            "",
            "http://example.test",
            "Abcdef1234567890",
            "12345678901234567",
        ] {
            assert!(request("show", id, "1", "").is_none());
        }
        for rev in ["", "0", "03", "-1", "99999999999999999999"] {
            assert!(request("ping", ID, rev, "").is_none());
        }
        assert!(request("delete", ID, "1", "").is_none());
        assert!(!valid_card(
            &json!({"action":"ping","id":ID,"revision":"1","name":"x"})
        ));
        assert!(!valid_card(
            &json!({"action":"account","id":ID,"revision":"1","url":"https://example.test"})
        ));
    }

    #[test]
    fn local_alias_is_bounded_and_round_trips_as_one_field() {
        let cmd = request("rename", ID, "7", " Запад \"A\" ").unwrap();
        let card: Value = serde_json::from_str(cmd.strip_prefix("pages:").unwrap()).unwrap();
        assert_eq!(card["card"]["name"], "Запад \"A\"");
        for bad in [
            "",
            "  ",
            "a\nb",
            "x\u{202e}y",
            "ss://secret",
            "https://example.test",
            "token=x",
            &"Я".repeat(49),
        ] {
            assert!(request("rename", ID, "7", bad).is_none());
        }
    }
}
