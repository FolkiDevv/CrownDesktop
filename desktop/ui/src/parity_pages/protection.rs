//! Protection settings are proposals only. The owner controls effective
//! settings, supported DNS presets, privilege checks and OS recovery.
use crate::ui::{CrownWindow, PagesBridge, ProtectionBridge};
use serde::Deserialize;
use serde_json::{Value, json};
use slint::ComponentHandle;

#[derive(Default, Deserialize)]
#[serde(default)]
struct Protection {
    revision: String,
    editable: bool,
    tun: bool,
    tun_available: bool,
    grant: String,
    can_request: bool,
    kill_switch: bool,
    kill_available: bool,
    mtu: i32,
    ipv6: bool,
    strict_route: bool,
    dns_available: bool,
    dns_source: String,
    remote_dns: String,
    direct_dns: String,
    dns_cache: bool,
    error: String,
}

impl Protection {
    fn request(&self, name: &str, input: &str) -> Option<(Value, &'static str)> {
        if self.revision.is_empty() || !self.editable {
            return None;
        }
        let boolean = || input.parse::<bool>().ok();
        let (value, prompt) = match name {
            "tun" if self.tun_available && !self.kill_switch && boolean()? != self.tun => {
                (json!(!self.tun), if self.tun { "manual" } else { "tun" })
            }
            "grant" if self.can_request && input == "true" => (json!(true), "grant"),
            "kill_switch" if self.tun && self.kill_available && boolean()? != self.kill_switch => (
                json!(!self.kill_switch),
                if self.kill_switch { "unblock" } else { "block" },
            ),
            "mtu" if self.tun_available && self.tun => (
                json!(
                    input
                        .parse::<u16>()
                        .ok()
                        .filter(|n| (1280..=9000).contains(n))?
                ),
                "",
            ),
            "ipv6" | "strict_route" if self.tun_available && self.tun => (json!(boolean()?), ""),
            "remote_dns"
                if self.dns_available
                    && matches!(
                        input,
                        "https://8.8.8.8/dns-query"
                            | "https://1.1.1.1/dns-query"
                            | "https://9.9.9.9/dns-query"
                    ) =>
            {
                (json!(input), "")
            }
            "direct_dns"
                if self.dns_available
                    && matches!(input, "localhost" | "8.8.8.8" | "1.1.1.1" | "9.9.9.9") =>
            {
                (json!(input), "")
            }
            "dns_cache" if self.dns_available => (json!(boolean()?), ""),
            "reset_dns" if self.dns_available && input == "true" => (json!(true), "reset"),
            _ => return None,
        };
        Some((json!({"revision":self.revision,(name):value}), prompt))
    }
}

fn current(w: &CrownWindow, revision: &str) -> bool {
    let b = w.global::<ProtectionBridge>();
    w.get_page() == 2
        && w.global::<PagesBridge>().get_settings_tab() == 0
        && w.get_step() == 0
        && w.get_s().pending.is_empty()
        && !w.get_s().stats
        && b.get_editable()
        && b.get_revision() == revision
}

pub(super) fn update(w: &CrownWindow, data: Option<&Value>) {
    let p: Protection = data
        .and_then(|v| serde_json::from_value(v.clone()).ok())
        .unwrap_or_default();
    let b = w.global::<ProtectionBridge>();
    if !current(w, &p.revision)
        || !p.editable
        || p.tun_available != b.get_tun_available()
        || p.kill_available != b.get_kill_available()
        || p.can_request != b.get_can_request()
        || p.dns_available != b.get_dns_available()
    {
        b.set_confirm(Default::default());
        b.on_decide(|_| {});
    }
    b.set_revision(p.revision.as_str().into());
    b.set_editable(p.editable && !p.revision.is_empty());
    b.set_tun(p.tun);
    b.set_tun_available(p.tun_available);
    b.set_grant(p.grant.as_str().into());
    b.set_can_request(p.can_request);
    b.set_kill(p.kill_switch);
    b.set_kill_available(p.kill_available);
    b.set_mtu(p.mtu);
    b.set_ipv6(p.ipv6);
    b.set_strict(p.strict_route);
    b.set_dns_available(p.dns_available);
    b.set_dns_source(p.dns_source.as_str().into());
    b.set_remote(p.remote_dns.as_str().into());
    b.set_direct(p.direct_dns.as_str().into());
    b.set_cache(p.dns_cache);
    b.set_error(p.error.as_str().into());
    let weak = w.as_weak();
    b.on_change(move |key, value| {
        let Some(w) = weak.upgrade() else {
            return;
        };
        let b = w.global::<ProtectionBridge>();
        if !current(&w, &p.revision) || !b.get_confirm().is_empty() {
            return;
        }
        let Some((request, prompt)) = p.request(&key, &value) else {
            b.set_error("invalid".into());
            return;
        };
        let message = format!("protection:{request}");
        if prompt.is_empty() {
            w.invoke_command(message.into());
            return;
        }
        let weak = w.as_weak();
        let revision = p.revision.clone();
        b.set_confirm(prompt.into());
        b.on_decide(move |yes| {
            let Some(w) = weak.upgrade() else {
                return;
            };
            let b = w.global::<ProtectionBridge>();
            let send = yes && b.get_confirm() == prompt && current(&w, &revision);
            b.set_confirm(Default::default());
            if send {
                w.invoke_command(message.as_str().into());
            }
        });
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn protection_is_opt_in_and_explicit_for_both_directions() {
        let mut p = Protection {
            editable: true,
            revision: "rev".into(),
            ..Default::default()
        };
        assert!(p.request("grant", "true").is_none());
        assert!(p.request("tun", "true").is_none());
        assert!(p.request("kill_switch", "true").is_none());
        p.can_request = true;
        assert_eq!(p.request("grant", "true").unwrap().1, "grant");
        p.tun_available = true;
        assert_eq!(
            p.request("tun", "true").unwrap(),
            (json!({"revision":"rev","tun":true}), "tun")
        );
        p.tun = true;
        p.kill_available = true;
        assert_eq!(p.request("kill_switch", "true").unwrap().1, "block");
        p.kill_switch = true;
        assert!(p.request("tun", "false").is_none());
        assert_eq!(p.request("kill_switch", "false").unwrap().1, "unblock");
        p.kill_switch = false;
        assert_eq!(p.request("tun", "false").unwrap().1, "manual");
        assert!(p.request("mtu", "1279").is_none());
        assert!(p.request("mtu", "9001").is_none());
        assert!(p.request("mtu", "1500").is_some());
        p.editable = false;
        assert!(p.request("mtu", "1500").is_none());
    }
    #[test]
    fn only_listed_dns_choices_are_sent() {
        let mut p = Protection {
            editable: true,
            revision: "rev".into(),
            ..Default::default()
        };
        assert!(p.request("direct_dns", "localhost").is_none());
        p.dns_available = true;
        assert!(p.request("direct_dns", "localhost").is_some());
        assert!(
            p.request("remote_dns", "https://1.1.1.1/dns-query")
                .is_some()
        );
        assert!(
            p.request("remote_dns", "https://example.org/dns-query")
                .is_none()
        );
        assert!(p.request("remote_dns", "localhost").is_none());
        assert!(p.request("dns_cache", "maybe").is_none());
        assert_eq!(p.request("reset_dns", "true").unwrap().1, "reset");
    }
}
