use crate::ui::{CrownWindow, PagesBridge};
use serde::Deserialize;
use serde_json::{Value, json};
use slint::ComponentHandle;

#[derive(Default, Deserialize)]
struct Experience {
    revision: String,
    available: bool,
    enabled: bool,
    editable: bool,
    saved: bool,
}

fn revision(s: &str) -> bool {
    s.parse::<i64>().is_ok_and(|n| n > 0 && n.to_string() == s)
}

pub(crate) fn valid_experience(v: &Value) -> bool {
    v.as_object().is_some_and(|obj| obj.len() == 2)
        && matches!(v["action"].as_str(), Some("on" | "off" | "reset"))
        && v["revision"].as_str().is_some_and(revision)
}

pub(super) fn update(bridge: &PagesBridge<'_>, value: Option<&Value>) {
    let v = value
        .and_then(|v| serde_json::from_value::<Experience>(v.clone()).ok())
        .filter(|v| revision(&v.revision))
        .unwrap_or_default();
    bridge.set_experience_revision(v.revision.into());
    bridge.set_experience_available(v.available);
    bridge.set_experience_enabled(v.available && v.enabled);
    bridge.set_experience_editable(v.available && v.editable);
    bridge.set_experience_saved(v.available && v.saved);
}

pub(super) fn install(window: &CrownWindow) {
    let weak = window.as_weak();
    window
        .global::<PagesBridge>()
        .on_experience(move |action, rev| {
            let Some(window) = weak.upgrade() else { return };
            let bridge = window.global::<PagesBridge>();
            let value = json!({"action":action.as_str(), "revision":rev.as_str()});
            if bridge.get_experience_editable()
                && rev == bridge.get_experience_revision()
                && valid_experience(&value)
                && (action != "reset" || bridge.get_experience_saved())
            {
                window.invoke_command(format!("pages:{}", json!({"experience":value})).into());
            }
        });
}

#[test]
fn experience_accepts_only_bounded_actions_and_committed_revisions() {
    for action in ["on", "off", "reset"] {
        assert!(valid_experience(&json!({"action":action,"revision":"12"})));
    }
    for bad in ["0", "-1", "+1", "01", "9223372036854775808", ""] {
        assert!(!valid_experience(&json!({"action":"on","revision":bad})));
    }
    assert!(!valid_experience(&json!({"action":"query","revision":"1"})));
    assert!(!valid_experience(
        &json!({"action":"reset","revision":"1","network":"x"})
    ));
}
