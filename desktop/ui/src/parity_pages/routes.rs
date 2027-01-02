//! Every edit is scoped to the displayed revision, the current connection
//! state, and the capabilities of the route selected by the coordinator.
mod saved;
use crate::ui::{CrownWindow, PagesBridge, RouteItem, RoutingBridge};
pub(crate) use saved::valid_selection;
use serde::Deserialize;
use serde_json::{Value, json};
#[cfg(not(target_os = "linux"))]
use slint::winit_030::WinitWindowAccessor;
use slint::{ComponentHandle, Model, ModelRc, VecModel};
use std::rc::Rc;

#[derive(Default, Deserialize)]
#[serde(default)]
struct Routes {
    revision: String,
    mode: String,
    finding: String,
    modes: Vec<String>,
    editable: bool,
    reconnect: bool,
    overrides: bool,
    group: bool,
    dns: bool,
    services: Vec<Service>,
    rules: Vec<Rule>,
    offset: i32,
    total: i32,
    vpn_count: Option<i32>,
    error: String,
}
#[derive(Deserialize)]
struct Service {
    id: String,
    title: String,
    direction: String,
    #[serde(default)]
    available: bool,
}
#[derive(Deserialize)]
struct Rule {
    id: i32,
    kind: String,
    title: String,
    direction: String,
}

impl Routes {
    fn supports(&self, mode: &str) -> bool {
        matches!(mode, "smart" | "proxy" | "whitelist" | "auto")
            && self.modes.iter().any(|m| m == mode)
    }

    fn command(&self, kind: &str, key: &str, direction: &str) -> Option<Value> {
        if self.revision.is_empty() {
            return None;
        }
        let mut v = json!({"revision":self.revision,"reconnect":self.reconnect});
        if kind == "offset" {
            let next = key.parse::<i32>().ok()?;
            if next >= 0 && next < self.total && next.abs_diff(self.offset) == 8 {
                v["offset"] = json!(next);
                return Some(v);
            }
            return None;
        }
        if !self.editable {
            return None;
        }
        if kind == "mode" && self.supports(key) {
            v["mode"] = json!(key);
            return Some(v);
        }
        if !self.overrides || (kind != "remove" && !matches!(direction, "direct" | "vpn")) {
            return None;
        }
        match kind {
            "service" if self.services.iter().any(|s| s.available && s.id == key) => {
                v[kind] = json!({"id":key,"direction":direction});
            }
            "change" | "remove" => {
                let id = key.parse::<i32>().ok()?;
                if id <= 0 || !self.rules.iter().any(|r| r.id == id) {
                    return None;
                }
                v[kind] = if kind == "remove" {
                    json!(id)
                } else {
                    json!({"id":id,"direction":direction})
                };
            }
            "domain" | "program" => {
                if key.is_empty() || key.chars().any(char::is_control) {
                    return None;
                }
                if kind == "domain" {
                    let host = key
                        .strip_prefix("*.")
                        .or_else(|| key.strip_prefix('.'))
                        .unwrap_or(key);
                    let host = host.strip_suffix('.').unwrap_or(host);
                    if host.chars().count() > 253
                        || host.rsplit('.').next()?.bytes().all(|c| c.is_ascii_digit())
                        || host.split('.').any(|label| {
                            label.is_empty()
                                || label.starts_with('-')
                                || label.ends_with('-')
                                || label.chars().any(|c| {
                                    c.is_whitespace()
                                        || c.is_ascii() && !c.is_ascii_alphanumeric() && c != '-'
                                })
                        })
                    {
                        return None;
                    }
                } else if key.len() > 4096 || !std::path::Path::new(key).is_absolute() {
                    return None;
                }
                v["add"] = json!({"kind":kind,"value":key,"direction":direction});
            }
            _ => return None,
        }
        Some(v)
    }

    fn current(&self, window: &CrownWindow, tab: i32) -> bool {
        let b = window.global::<RoutingBridge>();
        window.get_page() == 4
            && window.get_step() == 0
            && window.get_s().pending.is_empty()
            && window.global::<PagesBridge>().get_routing_tab() == tab
            && b.get_revision() == self.revision.as_str()
            && b.get_editable() == self.editable
            && b.get_overrides() == self.overrides
            && b.get_reconnect() == self.reconnect
            && b.get_offset() == self.offset
    }

    fn request(self: &Rc<Self>, window: &CrownWindow, kind: &str, key: &str, direction: &str) {
        let b = window.global::<RoutingBridge>();
        let tab = match kind {
            "mode" => 0,
            "service" => 1,
            _ => 2,
        };
        if !self.current(window, tab) || b.get_confirm() || b.get_picking() {
            return;
        }
        let Some(value) = self.command(kind, key, direction) else {
            b.set_error("invalid".into());
            return;
        };
        let message = format!("routing:{value}");
        let detection = kind == "mode" && key == "auto";
        if detection || self.reconnect && kind != "offset" {
            b.set_confirm_detection(detection);
            b.set_confirm_live(
                self.reconnect
                    && kind == "mode"
                    && matches!(
                        (self.mode.as_str(), key),
                        ("auto", "smart") | ("smart", "auto")
                    ),
            );
            let weak = window.as_weak();
            let state = self.clone();
            b.set_confirm(true);
            b.on_decide(move |yes| {
                let Some(w) = weak.upgrade() else {
                    return;
                };
                let bridge = w.global::<RoutingBridge>();
                let apply = yes && bridge.get_confirm() && state.current(&w, tab);
                bridge.set_confirm(false);
                if apply {
                    w.invoke_command(message.as_str().into());
                }
            });
        } else {
            window.invoke_command(message.into());
        }
    }

    fn pick(self: &Rc<Self>, w: &CrownWindow, direction: String) {
        let b = w.global::<RoutingBridge>();
        if !self.editable
            || !self.overrides
            || !self.current(w, 2)
            || b.get_picking()
            || b.get_confirm()
        {
            return;
        }
        let title = if w.get_language_index() == 0 {
            "Выбрать программу"
        } else {
            "Choose a program"
        };
        #[cfg(not(target_os = "linux"))]
        let Some(pending) = w.window().with_winit_window(|native| {
            let picker = rfd::AsyncFileDialog::new()
                .set_title(title)
                .set_parent(native);
            #[cfg(windows)]
            let picker = picker.add_filter("Programs", &["exe"]);
            picker.pick_file()
        }) else {
            b.set_error("picker".into());
            return;
        };
        let weak = w.as_weak();
        let routes = self.clone();
        b.set_picking(true);
        if slint::spawn_local(async move {
            #[cfg(not(target_os = "linux"))]
            let file = pending.await.map(|file| file.path().to_owned());
            let Some(w) = weak.upgrade() else {
                return;
            };
            #[cfg(target_os = "linux")]
            let file = match crate::import_input::program_path(&w, title).await {
                Ok(file) => file,
                Err(()) => {
                    let bridge = w.global::<RoutingBridge>();
                    bridge.set_picking(false);
                    if routes.current(&w, 2) {
                        bridge.set_error("picker".into());
                    }
                    return;
                }
            };
            let bridge = w.global::<RoutingBridge>();
            bridge.set_picking(false);
            if let Some(file) = file
                && routes.current(&w, 2)
            {
                if let Some(path) = file.to_str() {
                    routes.request(&w, "program", path, &direction);
                } else {
                    bridge.set_error("invalid".into());
                }
            }
        })
        .is_err()
        {
            b.set_picking(false);
            b.set_error("picker".into());
        }
    }

    fn summary(&self, direction: &str, ru: bool) -> String {
        let names: Vec<_> = self
            .services
            .iter()
            .filter(|s| s.direction == direction && s.available)
            .map(|s| s.title.as_str())
            .collect();
        if names.is_empty() {
            return if ru {
                "Нет сервисов"
            } else {
                "No services"
            }
            .into();
        }
        let mut description = names[..names.len().min(3)].join(" · ");
        if names.len() > 3 {
            let n = names.len() - 3;
            description.push_str(&if ru {
                format!(" и ещё {n}")
            } else {
                format!(" and {n} more")
            });
        }
        description
    }
}

fn model(old: ModelRc<RouteItem>, rows: Vec<RouteItem>) -> ModelRc<RouteItem> {
    if old.iter().eq(rows.iter().cloned()) {
        old
    } else {
        Rc::new(VecModel::from(rows)).into()
    }
}

pub(super) fn update(w: &CrownWindow, data: Option<&Value>) {
    let mut routes: Routes = data
        .and_then(|v| serde_json::from_value(v.clone()).ok())
        .unwrap_or_default();
    saved::update(w, data, &mut routes);
    let r = Rc::new(routes);
    let b = w.global::<RoutingBridge>();
    if b.get_revision() != r.revision.as_str()
        || b.get_reconnect() != r.reconnect
        || b.get_editable() != r.editable
        || b.get_overrides() != r.overrides
        || b.get_offset() != r.offset
        || w.get_page() != 4
    {
        b.set_confirm(false);
        b.on_decide(|_| {});
    }
    b.set_revision(r.revision.as_str().into());
    b.set_mode(r.mode.as_str().into());
    b.set_finding(r.finding.as_str().into());
    b.set_proxy(r.supports("proxy"));
    b.set_auto(r.supports("auto"));
    b.set_smart(r.supports("smart"));
    b.set_whitelist(r.supports("whitelist"));
    b.set_editable(r.editable && !r.revision.is_empty());
    b.set_reconnect(r.reconnect);
    b.set_overrides(r.overrides);
    b.set_group(r.group);
    b.set_dns(r.dns);
    b.set_offset(r.offset);
    b.set_total(r.total.max(r.rules.len() as i32));
    b.set_error(r.error.as_str().into());
    let ru = w.get_language_index() == 0;
    b.set_direct(r.summary("direct", ru).into());
    b.set_vpn(r.summary("vpn", ru).into());
    b.set_vpn_count(r.vpn_count.unwrap_or_else(|| {
        if r.total > r.rules.len() as i32 {
            -1
        } else {
            r.rules.iter().filter(|r| r.direction == "vpn").count() as i32
        }
    }));
    b.set_services(model(
        b.get_services(),
        r.services
            .iter()
            .map(|s| RouteItem {
                key: s.id.as_str().into(),
                title: s.title.as_str().into(),
                kind: "service".into(),
                direction: s.direction.as_str().into(),
                available: s.available,
            })
            .collect(),
    ));
    b.set_rules(model(
        b.get_rules(),
        r.rules
            .iter()
            .map(|s| RouteItem {
                key: s.id.to_string().into(),
                title: s.title.as_str().into(),
                kind: s.kind.as_str().into(),
                direction: s.direction.as_str().into(),
                available: true,
            })
            .collect(),
    ));
    let weak = w.as_weak();
    b.on_edit(move |kind, key, direction| {
        let Some(w) = weak.upgrade() else {
            return;
        };
        if kind == "program" {
            r.pick(&w, direction.to_string());
        } else {
            r.request(&w, &kind, key.trim(), &direction);
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    fn snapshot() -> Routes {
        serde_json::from_value(json!({"revision":"r1","mode":"smart","modes":["smart","proxy","whitelist"],
        "overrides":true,"editable":true,"reconnect":true,"total":10,
        "services":[{"id":"a","title":"A","direction":"direct","available":true},{"id":"b","title":"B","direction":"vpn","available":false}],
        "rules":[{"id":7,"kind":"domain","title":"example.org","direction":"direct"}]})).unwrap()
    }
    #[test]
    fn only_displayed_rules_and_available_services_can_be_edited() {
        let mut r = snapshot();
        let change = r.command("change", "7", "vpn").unwrap();
        assert_eq!(
            change,
            json!({"revision":"r1","reconnect":true,"change":{"id":7,"direction":"vpn"}})
        );
        assert!(r.command("remove", "7", "").is_some());
        assert!(r.command("remove", "8", "").is_none());
        assert!(r.command("service", "a", "direct").is_some());
        assert!(r.command("service", "b", "direct").is_none());
        assert!(r.command("service", "a", "unknown").is_none());
        assert!(r.command("mode", "auto", "").is_none());
        r.overrides = false;
        assert!(r.command("change", "7", "vpn").is_none());
        assert!(r.command("mode", "proxy", "").is_some());
        r.editable = false;
        assert!(r.command("mode", "proxy", "").is_none());
        assert!(r.command("offset", "8", "").is_some());
        assert!(r.command("offset", "9", "").is_none());
    }
    #[test]
    fn intelligence_is_an_explicit_capability_even_for_a_live_selector() {
        let mut r = snapshot();
        assert!(r.command("mode", "auto", "").is_none());
        r.modes.push("auto".into());
        assert_eq!(
            r.command("mode", "auto", ""),
            Some(json!({"revision":"r1","reconnect":true,"mode":"auto"}))
        );
        r.mode = "auto".into();
        r.finding = "whitelist".into();
        r.overrides = false;
        assert!(r.command("service", "a", "vpn").is_none());
        assert!(r.command("mode", "smart", "").is_some());
    }

    #[test]
    fn program_picker_and_domain_have_distinct_inputs() {
        let r = snapshot();
        assert!(r.command("domain", "пример.рф", "vpn").is_some());
        assert!(r.command("domain", "*.example.org.", "vpn").is_some());
        assert!(r.command("domain", "127.0.0.1", "vpn").is_none());
        for v in [
            "example.com:42",
            "a..b",
            "https://example.com",
            "a*.invalid",
            "a b",
            "a\nb",
        ] {
            assert!(r.command("domain", v, "direct").is_none());
        }
        assert!(r.command("program", "../example", "direct").is_none());
        #[cfg(unix)]
        assert!(
            r.command("program", "/opt/app/bin/program", "direct")
                .is_some()
        );
    }
}
