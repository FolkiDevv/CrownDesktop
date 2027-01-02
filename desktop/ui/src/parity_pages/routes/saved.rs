//! Read-only projection of the owner's saved profiles. Only validated
//! categories are translated. No route body or user-supplied label is shown.
use super::super::cards::{handle, valid_revision};
use super::{Routes, RoutingBridge};
use crate::ui::{CrownWindow, SavedRouteRow};
use crate::view::Lang;
use serde::Deserialize;
use serde_json::{Value, json};
use slint::{ComponentHandle, Model, VecModel};
use std::collections::HashSet;
use std::rc::Rc;

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Saved {
    reason: String,
    items: Vec<Item>,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Item {
    #[serde(default)]
    key: String,
    group: bool,
    active: bool,
    available: bool,
    dns: bool,
    #[serde(rename = "final")]
    fallback: String,
    rules: Vec<Rule>,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Rule {
    kind: String,
    action: String,
    disabled: bool,
    #[serde(default)]
    invert: bool,
}

fn direction(code: &str, l: Lang) -> Option<&'static str> {
    Some(match code {
        "proxy" => l.tr("через VPN", "through VPN"),
        "direct" => l.tr("напрямую", "direct"),
        "block" => l.tr("блокировать", "block"),
        _ => return None,
    })
}

impl Rule {
    fn label(&self, l: Lang) -> Option<String> {
        let kind = match self.kind.as_str() {
            "domain" => l.tr("Домен", "Domain"),
            "domain_suffix" => l.tr("Суффикс домена", "Domain suffix"),
            "domain_keyword" => l.tr("Слово в домене", "Domain keyword"),
            "domain_regex" => l.tr(
                "Регулярное выражение для домена",
                "Domain regular expression",
            ),
            "ip_cidr" => l.tr("IP назначения", "Destination IP"),
            "source_ip_cidr" => l.tr("IP источника", "Source IP"),
            "port" => l.tr("Порт назначения", "Destination port"),
            "source_port" => l.tr("Порт источника", "Source port"),
            "process_name" => l.tr("Имя программы", "Program name"),
            "process_path" => l.tr("Путь к программе", "Program path"),
            "combined" => l.tr("Несколько условий", "Combined conditions"),
            _ => return None,
        };
        let mut label = kind.to_owned();
        if self.invert {
            label.push_str(l.tr(" (исключая совпадения)", " (inverted)"));
        }
        label.push_str(" → ");
        label.push_str(direction(&self.action, l)?);
        if self.disabled {
            label.push_str(l.tr(" · отключено", " · disabled"));
        }
        Some(label)
    }
}

fn revision(s: &str) -> bool {
    let Some((generation, epoch)) = s.split_once('-') else {
        return false;
    };
    valid_revision(generation) && epoch.parse::<u64>().is_ok_and(|n| n.to_string() == epoch)
}

// Only the owner's opaque route handle and generation-epoch pair may
// cross the existing routing action boundary. Saved routes never reconnect.
pub(crate) fn valid_selection(v: &Value) -> bool {
    v.as_object().is_some_and(|o| o.len() == 3)
        && v["reconnect"] == false
        && v["saved"].as_str().is_some_and(handle)
        && v["revision"].as_str().is_some_and(revision)
}

fn refusal(reason: &str, l: Lang) -> &'static str {
    match reason {
        "absent" => l.tr(
            "Сведения о сохранённых маршрутах недоступны.",
            "Saved route details are unavailable.",
        ),
        "incomplete" => l.tr(
            "Данные маршрутов неполны. Выбор недоступен.",
            "Route data is incomplete. Selection is unavailable.",
        ),
        "unsafe" => l.tr(
            "Безопасность маршрутов не подтверждена. Выбор недоступен.",
            "Route safety could not be verified. Selection is unavailable.",
        ),
        "changed" => l.tr(
            "Активный маршрут не подтверждён. Сначала проверьте предупреждения о подключении. Если выбор останется заблокирован, перезапустите Crown и проверьте маршрут.",
            "The active route is unverified. Check connection warnings first. If selection stays locked, restart Crown and check the route.",
        ),
        _ => l.tr(
            "Эти маршруты не поддерживаются в этой сборке.",
            "This build does not support these routes.",
        ),
    }
}

struct Panel {
    notice: &'static str,
    rows: Vec<SavedRouteRow>,
}

impl Panel {
    fn blocked(reason: &str, l: Lang) -> Self {
        Self {
            notice: refusal(reason, l),
            rows: vec![],
        }
    }

    fn project(data: Option<&Value>, r: &mut Routes, l: Lang, ready: bool) -> Option<Self> {
        if r.mode != "custom"
            && !data.is_some_and(|v| v.get("saved").is_some() || v["mode"] == "custom")
        {
            return None;
        }
        let panel = match data {
            Some(v) if v.get("saved").is_some() => {
                Self::from_owner(v, r, l, ready).unwrap_or_else(|| Self::blocked("incomplete", l))
            }
            _ => Self::blocked("absent", l),
        };
        // Never allow a mixed frame to enter the managed rule editor.
        r.mode = "custom".into();
        r.editable = false;
        r.overrides = false;
        r.modes.clear();
        r.rules.clear();
        r.services.clear();
        r.total = 0;
        r.offset = 0;
        Some(panel)
    }

    fn from_owner(data: &Value, r: &Routes, l: Lang, ready: bool) -> Option<Self> {
        let saved = Saved::deserialize(data.get("saved")?).ok()?;
        // Never reinterpret managed services or rules as saved routes.
        if r.mode != "custom"
            || data["editable"] != false
            || data["overrides"] != false
            || data["group"].as_bool() != Some(r.group)
            || data["reconnect"].as_bool() != Some(r.reconnect)
            || r.offset != 0
            || r.total != 0
            || !r.services.is_empty()
            || !r.rules.is_empty()
            || !r.modes.is_empty()
            || !revision(&r.revision)
        {
            return None;
        }
        let mut ids = HashSet::new();
        if saved.items.is_empty() {
            return Some(Self::blocked(
                if saved.reason.is_empty() {
                    "incomplete"
                } else {
                    &saved.reason
                },
                l,
            ));
        }
        if saved.items.iter().filter(|item| item.active).count() != 1
            || saved
                .items
                .iter()
                .any(|item| !item.key.is_empty() && (!handle(&item.key) || !ids.insert(&item.key)))
        {
            return None;
        }
        // An unrelated group can reference the current global profile.
        // Only routing.group says who owns the current server's choice.
        let group = r.group;
        let allow = ready
            && !group
            && !r.reconnect
            && saved.reason.is_empty()
            // An error describes the previous request. A changed roster
            // requires review of the new offer and a new confirmation.
            && matches!(r.error.as_str(), "" | "save" | "changed");
        let mut rows = Vec::new();
        for (i, item) in saved.items.iter().enumerate() {
            let name = if item.group {
                l.tr("Маршрут группы", "Group route")
            } else {
                l.tr("Локальный маршрут", "Local route")
            };
            let dns = if item.dns {
                l.tr("Свой DNS", "Custom DNS")
            } else {
                l.tr("Общий DNS", "Global DNS")
            };
            let summary = format!(
                "{} · {} {}",
                dns,
                l.tr("По умолчанию", "Default"),
                direction(&item.fallback, l)?
            );
            let mut rules = Vec::new();
            for (index, rule) in item.rules.iter().enumerate() {
                rules.push(format!("{}. {}", index + 1, rule.label(l)?));
            }
            rows.push(SavedRouteRow {
                key: item.key.as_str().into(),
                title: format!("{} {}", name, i + 1).into(),
                summary: summary.into(),
                rules: if rules.is_empty() {
                    l.tr("Нет правил", "No rules").into()
                } else {
                    rules.join("\n").into()
                },
                active: item.active,
                available: allow
                    && item.available
                    && !item.active
                    && !item.group
                    && !item.key.is_empty(),
            });
        }
        let notice = if !saved.reason.is_empty() {
            refusal(&saved.reason, l)
        } else if group {
            l.tr(
                "Маршрут задаёт группа. Выбрать локальный маршрут нельзя.",
                "The group controls routing. Local selection is locked.",
            )
        } else if r.reconnect {
            l.tr(
                "Выбрать другой маршрут можно после отключения.",
                "Disconnect before choosing a different route.",
            )
        } else if matches!(r.error.as_str(), "save" | "changed")
            && !rows.iter().any(|row| row.available)
        {
            refusal("changed", l)
        } else if r.error == "save" {
            l.tr(
                "Выбор не сохранён. Чтобы повторить, выберите маршрут ещё раз.",
                "Selection was not saved. Choose the route again to retry.",
            )
        } else {
            ""
        };
        Some(Self { notice, rows })
    }
}

fn ready(w: &CrownWindow) -> bool {
    let b = w.global::<RoutingBridge>();
    b.get_saved_ready()
        && !b.get_picking()
        && w.get_has_stream()
        && !w.get_s().stats
        && !w.get_busy()
        && !w.get_failed()
        && w.get_step() == 0
        && w.get_s().pending.is_empty()
        && !w.get_invalid_import()
}

fn selection(
    shown: &SavedRouteRow,
    revision: &str,
    current: &SavedRouteRow,
    now: &str,
) -> Option<String> {
    if !shown.available || shown.active || shown != current || revision != now {
        return None;
    }
    let value = json!({"revision":revision,"reconnect":false,"saved":shown.key.as_str()});
    valid_selection(&value).then(|| format!("routing:{value}"))
}

fn ask(w: &CrownWindow, key: &str) {
    let b = w.global::<RoutingBridge>();
    if !b.get_saved_page()
        || !w.get_window_shown()
        || !ready(w)
        || w.get_page() != 4
        || b.get_confirm()
    {
        return;
    }
    let Some((index, row)) = b
        .get_saved_rows()
        .iter()
        .enumerate()
        .find(|(_, row)| row.available && row.key == key)
    else {
        return;
    };
    let revision = b.get_revision();
    b.set_saved_title(row.title.clone());
    b.set_confirm(true);
    let weak = w.as_weak();
    b.on_decide(move |yes| {
        let Some(w) = weak.upgrade() else { return };
        let b = w.global::<RoutingBridge>();
        let apply = yes
            && b.get_confirm()
            && b.get_saved_page()
            && w.get_page() == 4
            && w.get_window_shown()
            && ready(&w);
        b.set_confirm(false);
        if apply
            && let Some(current) = b.get_saved_rows().row_data(index)
            && let Some(message) = selection(&row, &revision, &current, &b.get_revision())
        {
            w.invoke_command(message.into());
        }
    });
}

pub(super) fn update(w: &CrownWindow, data: Option<&Value>, r: &mut Routes) {
    let b = w.global::<RoutingBridge>();
    let lang = if w.get_language_index() == 0 {
        Lang::Ru
    } else {
        Lang::En
    };
    let projected = Panel::project(data, r, lang, ready(w));
    let saved = projected.is_some();
    if !saved && !b.get_saved_page() {
        return;
    }
    let panel = projected.unwrap_or(Panel {
        notice: "",
        rows: vec![],
    });
    let changed = !b.get_saved_rows().iter().eq(panel.rows.iter().cloned());
    if changed
        || b.get_saved_page() != saved
        || b.get_saved_notice() != panel.notice
        || b.get_error() != r.error.as_str()
        || !ready(w)
        || w.get_page() != 4
    {
        b.set_confirm(false);
        b.on_decide(|_| {});
    }
    b.set_saved_page(saved);
    b.set_saved_notice(panel.notice.into());
    if changed {
        b.set_saved_rows(Rc::new(VecModel::from(panel.rows)).into());
    }
    let weak = w.as_weak();
    b.on_choose_saved(move |key| {
        if let Some(window) = weak.upgrade() {
            ask(&window, &key)
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{client, link::Request, protocol::Action};
    const LOCAL: &str = "aabbccddeeff0011";
    const ACTIVE: &str = "2233445566778899";
    const REV: &str = "73-2";

    fn snapshot() -> Value {
        json!({"revision":REV,"mode":"custom","reconnect":false,"group":false,"editable":false,"overrides":false,
        "modes":[],"rules":[],"services":[],"error":"","saved":{"reason":"","items":[
            {"key":LOCAL,"active":false,"group":false,"available":true,"dns":true,"final":"block",
                "rules":[{"kind":"process_name","action":"proxy","disabled":false},
                {"kind":"domain_suffix","action":"direct","disabled":true},
                {"kind":"combined","action":"block","disabled":false,"invert":true}]},
            {"key":ACTIVE,"active":true,"group":false,"available":false,"dns":false,"final":"proxy","rules":[]}
        ]}})
    }

    fn panel(v: &Value, l: Lang, ready: bool) -> Panel {
        let mut routes = Routes::deserialize(v).unwrap_or_default();
        let panel = Panel::project(Some(v), &mut routes, l, ready).unwrap();
        assert!(
            !routes.editable
                && !routes.overrides
                && routes.rules.is_empty()
                && routes.services.is_empty()
        );
        assert!(routes.command("offset", "8", "").is_none());
        assert!(routes.command("mode", "smart", "").is_none());
        panel
    }

    #[test]
    fn ordered_labels_show_dns_fallback_and_read_only_empty_rules() {
        let v = snapshot();
        let p = panel(&v, Lang::En, true);
        assert!(p.notice.is_empty());
        assert_eq!(p.rows.len(), 2);
        let first = &p.rows[0];
        assert_eq!(first.title, "Local route 1");
        assert_eq!(first.summary, "Custom DNS · Default block");
        assert_eq!(
            first.rules,
            "1. Program name → through VPN\n2. Domain suffix → direct · disabled\n3. Combined conditions (inverted) → block"
        );
        assert!(!first.active && first.available);
        let second = &p.rows[1];
        assert!(second.active && !second.available);
        assert_eq!(second.summary, "Global DNS · Default through VPN");
        assert_eq!(second.rules, "No rules");
        let p = panel(&v, Lang::Ru, true);
        assert_eq!(p.rows[0].title, "Локальный маршрут 1");
        assert_eq!(p.rows[0].summary, "Свой DNS · По умолчанию блокировать");
        assert!(
            p.rows[0]
                .rules
                .contains("2. Суффикс домена → напрямую · отключено")
        );
        assert_eq!(p.rows[1].rules, "Нет правил");
        for row in p.rows {
            for label in [row.title, row.summary, row.rules] {
                assert!(!label.contains(LOCAL) && !label.contains(ACTIVE) && !label.contains(REV));
            }
        }
    }

    #[test]
    fn active_group_connected_busy_and_missing_offers_never_select() {
        let mut v = snapshot();
        assert!(!panel(&v, Lang::En, false).rows[0].available);
        for key in ["reconnect", "group"] {
            v[key] = json!(true);
            let p = panel(&v, Lang::En, true);
            assert!(!p.notice.is_empty() && p.rows.iter().all(|row| !row.available));
            v[key] = json!(false);
        }
        v["saved"]["items"][1]["group"] = json!(true);
        let p = panel(&v, Lang::Ru, true);
        assert_eq!(p.rows[1].title, "Маршрут группы 2");
        assert!(p.rows[0].available && !p.rows[1].available);
        v["group"] = json!(true);
        assert!(
            panel(&v, Lang::Ru, true)
                .rows
                .iter()
                .all(|row| !row.available)
        );
        for (k, val) in [
            ("available", json!(false)),
            ("key", json!("")),
            ("group", json!(true)),
        ] {
            let mut v = snapshot();
            v["saved"]["items"][0][k] = val;
            assert!(!panel(&v, Lang::En, true).rows[0].available);
        }
        let mut v = snapshot();
        v["saved"]["items"][0]
            .as_object_mut()
            .unwrap()
            .remove("key");
        v["saved"]["items"][1]["available"] = json!(true);
        assert!(
            panel(&v, Lang::En, true)
                .rows
                .iter()
                .all(|row| !row.available)
        );
    }

    #[test]
    fn refusal_and_malformed_inputs_are_localized_without_private_values() {
        let mut v = snapshot();
        for reason in [
            "incomplete",
            "unsafe",
            "unsupported",
            "changed",
            "https://private.invalid",
        ] {
            v["saved"]["reason"] = json!(reason);
            for l in [Lang::En, Lang::Ru] {
                let p = panel(&v, l, true);
                assert!(!p.notice.is_empty() && !p.notice.contains("private"));
                assert_eq!(p.notice, refusal(reason, l));
                assert!(p.rows.iter().all(|row| !row.available));
            }
        }
        v["saved"] = json!({"reason":"unsafe","items":[]});
        assert_eq!(
            panel(&v, Lang::En, true).notice,
            refusal("unsafe", Lang::En)
        );
        for (path, val) in [
            ("/saved", Value::Null),
            ("/saved/items", json!({})),
            ("/saved/items/0/final", json!("private.example")),
            ("/saved/items/0/rules/0/kind", json!("private.example")),
            ("/saved/items/0/rules/0/action", json!("unknown")),
            ("/saved/items/0/key", json!(ACTIVE)),
            ("/saved/items/0/key", json!("123")),
            ("/saved/items/0/active", json!(true)),
            ("/saved/items/1/active", json!(false)),
            ("/saved/items/0/available", json!("true")),
            ("/revision", json!("bad")),
            ("/editable", json!(true)),
            ("/overrides", json!(true)),
            ("/mode", json!("smart")),
            ("/reconnect", Value::Null),
        ] {
            let mut v = snapshot();
            *v.pointer_mut(path).unwrap() = val;
            let p = panel(&v, Lang::En, true);
            assert!(p.rows.is_empty() && !p.notice.contains("private"), "{path}");
        }
        let mut v = snapshot();
        v["saved"]["items"][0]["rules"][0]["value"] = json!("private.example");
        assert!(panel(&v, Lang::En, true).rows.is_empty());
    }

    #[test]
    fn changed_offers_discard_stale_selection_and_save_needs_explicit_retry() {
        let mut v = snapshot();
        let row = panel(&v, Lang::En, true).rows.remove(0);
        assert!(selection(&row, REV, &row, "74-2").is_none());
        for (k, val) in [
            ("key", json!("0123456789abcdef")),
            ("available", json!(false)),
            ("dns", json!(false)),
            ("final", json!("direct")),
            ("rules", json!([])),
        ] {
            let mut changed = snapshot();
            changed["saved"]["items"][0][k] = val;
            assert!(selection(&row, REV, &panel(&changed, Lang::En, true).rows[0], REV).is_none());
        }
        v["error"] = json!("save");
        let retry = panel(&v, Lang::En, true);
        assert!(retry.notice.contains("retry") && retry.rows[0].available && retry.rows[1].active);
        let message = selection(&row, REV, &retry.rows[0], REV).unwrap();
        assert_eq!(
            client::request(&message),
            Some(Request::Value(
                Action::Routing,
                json!({"revision":REV,"reconnect":false,"saved":LOCAL})
            ))
        );
        v["error"] = json!("changed");
        v["revision"] = json!("74-2");
        v["saved"]["items"].as_array_mut().unwrap().reverse();
        let fresh = panel(&v, Lang::En, true);
        assert!(fresh.rows[0].active && fresh.rows[1].available);
        assert!(selection(&row, REV, &fresh.rows[1], "74-2").is_none());
        v["saved"]["reason"] = json!("changed");
        assert!(panel(&v, Lang::En, true).rows.iter().all(|r| !r.available));
    }

    #[test]
    fn retry_notice_follows_the_projected_choice_in_both_languages() {
        for lang in [Lang::En, Lang::Ru] {
            let mut v = snapshot();
            v["error"] = json!("save");
            v["saved"]["items"].as_array_mut().unwrap().reverse();
            let offered = panel(&v, lang, true);
            assert!(offered.rows[1].available);
            assert!(offered.notice.contains(lang.tr("повторить", "retry")));
            let locked = panel(&v, lang, false);
            assert!(locked.rows.iter().all(|row| !row.available));
            assert!(locked.notice.contains(lang.tr("заблокирован", "locked")));
            assert!(!locked.notice.contains(lang.tr("повторить", "retry")));
            for (key, value) in [
                ("available", json!(false)),
                ("group", json!(true)),
                ("key", json!("")),
            ] {
                let mut blocked = v.clone();
                blocked["saved"]["items"][1][key] = value;
                assert_eq!(panel(&blocked, lang, true).notice, locked.notice);
            }
            for key in ["reconnect", "group"] {
                let mut blocked = v.clone();
                blocked[key] = json!(true);
                let notice = panel(&blocked, lang, false).notice;
                blocked["error"] = json!("");
                assert_eq!(notice, panel(&blocked, lang, false).notice);
            }
        }
    }

    #[test]
    fn unverified_selection_does_not_claim_rollback_or_offer_an_empty_list() {
        for lang in [Lang::En, Lang::Ru] {
            let mut v = snapshot();
            v["saved"] = json!({"reason":"changed","items":[]});
            for error in ["save", "changed"] {
                v["error"] = json!(error);
                for ready in [true, false] {
                    let p = panel(&v, lang, ready);
                    assert!(p.rows.is_empty());
                    assert!(p.notice.contains(lang.tr("не подтверждён", "unverified")));
                    assert!(
                        p.notice
                            .contains(lang.tr("перезапустите Crown", "restart Crown"))
                    );
                    assert!(!p.notice.contains(lang.tr("не сохранён", "not saved")));
                }
            }
        }
    }

    #[test]
    fn only_a_disconnected_three_field_envelope_can_cross_the_adapter() {
        let good = json!({"revision":REV,"reconnect":false,"saved":LOCAL});
        assert!(valid_selection(&good));
        for (key, value) in [
            ("saved", json!("")),
            ("saved", json!("ABCDEF1234567890")),
            ("saved", json!(123)),
            ("saved", json!("https://private.invalid")),
            ("reconnect", json!(true)),
            ("reconnect", json!(0)),
            ("mode", json!("proxy")),
            ("body", json!({})),
            ("revision", json!("0-1")),
            ("revision", json!("01-3")),
            ("revision", json!("1-00")),
            ("revision", json!("7")),
        ] {
            let mut v = good.clone();
            v[key] = value;
            assert!(client::request(&format!("routing:{v}")).is_none());
        }
    }

    #[test]
    fn home_summary_ignores_legacy_proxy_fallback_for_saved_routes() {
        let pages = json!({"route":"proxy","routing":snapshot()});
        let controls = client::ConnectionControls::from_pages(Some(&pages));
        assert_eq!(controls.route, "custom");
        assert_eq!(
            controls.route_card(None, false, Lang::En).title,
            "Saved routes"
        );
        assert_eq!(
            controls.route_card(None, false, Lang::Ru).title,
            "Сохранённые маршруты"
        );
    }

    #[test]
    fn managed_routes_stay_editable_and_custom_without_saved_stays_read_only() {
        let managed = json!({"revision":"23-0","editable":true,"mode":"smart","modes":["smart","proxy"],"overrides":true});
        let mut routes = Routes::deserialize(&managed).unwrap();
        assert!(Panel::project(Some(&managed), &mut routes, Lang::En, true).is_none());
        assert!(routes.command("mode", "proxy", "").is_some());
        assert!(routes.command("domain", "example.org", "direct").is_some());
        assert!(Panel::project(None, &mut Routes::default(), Lang::Ru, false).is_none());
        let custom = json!({"revision":REV,"mode":"custom","editable":true,"overrides":true});
        assert_eq!(
            panel(&custom, Lang::En, true).notice,
            refusal("absent", Lang::En)
        );
        let mut mixed = managed;
        mixed["saved"] = snapshot()["saved"].clone();
        assert!(panel(&mixed, Lang::Ru, true).rows.is_empty());
    }
}
