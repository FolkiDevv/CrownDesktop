use crate::ui::PagesBridge;
use serde::Deserialize;
use serde_json::{Value, json};

#[derive(Default, Deserialize)]
struct Updates {
    revision: String,
    current: String,
    supported: bool,
    automatic: bool,
    wifi: bool,
    preview: bool,
    status: String,
    offer: String,
    retry: String,
}

fn revision(s: &str) -> bool {
    s.parse::<i64>().is_ok_and(|n| n > 0 && n.to_string() == s)
}

pub(crate) fn valid_update(v: &Value) -> bool {
    v.as_object().is_some_and(|o| o.len() == 2)
        && v["revision"].as_str().is_some_and(revision)
        && (v["check"] == true
            || ["automatic", "wifi", "preview"]
                .iter()
                .any(|k| v[*k].is_boolean()))
}

impl Updates {
    fn preview_build(&self) -> bool {
        self.current.is_empty() || self.current.contains('-')
    }

    fn request(&self, key: &str) -> String {
        if !revision(&self.revision)
            || matches!(self.status.as_str(), "saving" | "read")
            || (self.status == "save" && self.retry != key)
        {
            return String::new();
        }
        let enabled = match key {
            "automatic" => !self.automatic,
            "wifi" if self.automatic => !self.wifi,
            "preview" => !self.preview,
            "check" if self.status != "checking" && self.status != "save" => true,
            _ => return String::new(),
        };
        format!(
            "pages:{}",
            json!({"updates":{"revision":self.revision,(key):enabled}})
        )
    }
}

pub(super) fn update(bridge: &PagesBridge<'_>, value: Option<&Value>) {
    let u = value
        .and_then(|v| Updates::deserialize(v).ok())
        .unwrap_or_default();
    bridge.set_check_request(u.request("check").into());
    bridge.set_automatic_request(u.request("automatic").into());
    bridge.set_wifi_request(u.request("wifi").into());
    bridge.set_preview_request(u.request("preview").into());
    bridge.set_update_preview_build(u.preview_build());
    bridge.set_update_current(u.current.into());
    bridge.set_update_supported(u.supported);
    bridge.set_update_automatic(u.automatic);
    bridge.set_update_wifi(u.wifi);
    bridge.set_update_preview(u.preview);
    bridge.set_update_offer(u.offer.into());
    bridge.set_update_status(u.status.into());
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{client::request, link::Request, protocol::Action};

    fn sample() -> Updates {
        Updates::deserialize(
            &json!({"revision":"9","current":"","supported":false,"automatic":true,
            "wifi":false,"preview":true,"status":"idle","offer":"","retry":""}),
        )
        .unwrap()
    }

    #[test]
    fn renders_committed_state_and_sends_only_one_typed_change() {
        let mut u = sample();
        assert!(u.preview_build());
        for (key, next) in [
            ("check", true),
            ("automatic", false),
            ("wifi", true),
            ("preview", false),
        ] {
            assert_eq!(
                request(&u.request(key)),
                Some(Request::Value(
                    Action::Pages,
                    json!({"updates":{"revision":"9",(key):next}})
                ))
            );
        }
        u.automatic = false;
        assert!(u.request("wifi").is_empty());
        assert!(!u.request("check").is_empty());
        u.current = "2.3.4".into();
        assert!(!u.preview_build());
        u.preview = false;
        u.current = "2.3.4-pre.1".into();
        assert!(u.preview_build());
        u.status = "checking".into();
        assert!(u.request("check").is_empty());
        assert!(!u.request("preview").is_empty());
        u.status = "save".into();
        u.retry = "automatic".into();
        assert!(u.request("preview").is_empty());
        assert!(!u.request("automatic").is_empty());
        for status in ["saving", "read"] {
            u.status = status.into();
            for key in ["check", "automatic", "wifi", "preview"] {
                assert!(u.request(key).is_empty());
            }
        }
        assert!(Updates::default().request("automatic").is_empty());
    }

    #[test]
    fn check_support_does_not_change_saved_choices_or_retry_permissions() {
        for supported in [false, true] {
            let mut u = sample();
            u.supported = supported;
            u.status = if supported { "current" } else { "unavailable" }.into();
            u.wifi = true;
            u.automatic = false;
            assert!(u.request("wifi").is_empty());
            assert!(!u.request("check").is_empty());
            assert!(!u.request("preview").is_empty());
            u.automatic = true;
            let disable_wifi = u.request("wifi");
            assert_eq!(
                request(&disable_wifi),
                Some(Request::Value(
                    Action::Pages,
                    json!({"updates":{"revision":"9","wifi":false}})
                ))
            );
            u.status = "save".into();
            u.retry = "wifi".into();
            assert!(u.wifi);
            assert_eq!(u.request("wifi"), disable_wifi);
            for key in ["check", "automatic", "preview"] {
                assert!(u.request(key).is_empty());
            }
        }
    }

    #[test]
    fn rejects_invalid_update_commands() {
        for invalid in [
            json!({"check":false}),
            json!({"wifi":null}),
            json!({"preview":1}),
            json!({"automatic":"true"}),
            json!({"url":"untrusted"}),
            json!({"install":true}),
            json!({"check":true,"preview":true}),
        ] {
            let mut value = invalid;
            value["revision"] = json!("1");
            assert!(request(&format!("pages:{}", json!({"updates":value}))).is_none());
        }
        for rev in ["", "0", "01", "-1", "9223372036854775808"] {
            assert!(!valid_update(&json!({"check":true,"revision":rev})));
        }
    }
}
