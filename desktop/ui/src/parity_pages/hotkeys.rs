use crate::ui::{CrownWindow, PagesBridge};
use serde::Deserialize;
use serde_json::{Value, json};
use slint::ComponentHandle;

#[derive(Default, Deserialize)]
struct Hotkeys {
    revision: String,
    supported: bool,
    saving: bool,
    error: String,
    show: String,
    toggle: String,
    show_active: bool,
    toggle_active: bool,
    #[serde(default)]
    show_disable_pending: bool,
    #[serde(default)]
    toggle_disable_pending: bool,
}

fn revision(s: &str) -> bool {
    s.parse::<i64>().is_ok_and(|n| n > 0 && n.to_string() == s)
}

// Only the owner interprets Qt PortableText and asks the OS for a chord.
fn bounded(s: &str) -> bool {
    s.len() <= 96 && !s.chars().any(char::is_control)
}

pub(crate) fn valid_hotkey(v: &Value) -> bool {
    v.as_object().is_some_and(|o| o.len() == 3)
        && v["revision"].as_str().is_some_and(revision)
        && matches!(
            v["action"].as_str(),
            Some("show-main-window" | "toggle-connection")
        )
        && v["sequence"].as_str().is_some_and(bounded)
}

pub(super) fn install(window: &CrownWindow) {
    let bridge = window.global::<PagesBridge>();
    bridge.set_hotkey_mac(cfg!(target_os = "macos"));
    bridge.on_hotkey_valid_text(|s| bounded(&s));
    let weak = window.as_weak();
    bridge.on_hotkey(move |action, rev, sequence| {
        let Some(window) = weak.upgrade() else { return };
        let b = window.global::<PagesBridge>();
        let edit =
            json!({"revision":rev.as_str(),"action":action.as_str(),"sequence":sequence.as_str()});
        if !b.get_hotkey_saving()
            && rev == b.get_hotkey_revision()
            && (b.get_hotkey_supported() || sequence.is_empty())
            && valid_hotkey(&edit)
        {
            window.invoke_command(format!("pages:{}", json!({"hotkeys":edit})).into());
        }
    });
}

fn projection(value: Option<&Value>) -> Hotkeys {
    let Some(value) = value else {
        return Hotkeys::default();
    };
    let Ok(mut v) = Hotkeys::deserialize(value) else {
        return Hotkeys {
            error: "read".into(),
            ..Hotkeys::default()
        };
    };
    if !revision(&v.revision)
        || !bounded(&v.show)
        || !bounded(&v.toggle)
        || v.error == "read"
        || (v.show_disable_pending && (v.show_active || v.show.is_empty()))
        || (v.toggle_disable_pending && (v.toggle_active || v.toggle.is_empty()))
    {
        return Hotkeys {
            error: "read".into(),
            show_disable_pending: v.show_disable_pending,
            toggle_disable_pending: v.toggle_disable_pending,
            ..Hotkeys::default()
        };
    }
    // Older owners only have the generic warning. Newer ones also identify
    // the affected action. Do not clear any independent failure.
    if v.error == "disable" && (v.show_disable_pending || v.toggle_disable_pending) {
        v.error.clear();
    }
    v
}

pub(super) fn update(bridge: &PagesBridge<'_>, value: Option<&Value>) {
    let v = projection(value);
    bridge.set_hotkey_show_disable_pending(v.show_disable_pending);
    bridge.set_hotkey_toggle_disable_pending(v.toggle_disable_pending);
    bridge.set_hotkey_supported(v.supported);
    bridge.set_hotkey_saving(v.saving);
    bridge.set_hotkey_error(v.error.into());
    bridge.set_hotkey_show(v.show.into());
    bridge.set_hotkey_toggle(v.toggle.into());
    bridge.set_hotkey_show_active(v.show_active);
    bridge.set_hotkey_toggle_active(v.toggle_active);
    bridge.set_hotkey_revision(v.revision.into());
}

#[test]
fn only_two_bounded_hotkey_edits_reach_the_wire() {
    for action in ["show-main-window", "toggle-connection"] {
        for sequence in ["Ctrl+Shift+F9", "Ctrl+,", ""] {
            let edit = json!({"revision":"2","action":action,"sequence":sequence});
            assert!(
                crate::client::request(&format!("pages:{}", json!({"hotkeys":edit}))).is_some()
            );
        }
    }
    let mut edit = json!({"revision":"2","action":"show-main-window","sequence":"F10"});
    for (field, bad) in [
        ("revision", json!("01")),
        ("action", json!("toggle-tun")),
        ("sequence", json!(null)),
        ("sequence", json!("X".repeat(97))),
        ("sequence", json!("Ctrl+\n")),
        ("extra", json!(false)),
    ] {
        let previous = edit.clone();
        edit[field] = bad;
        assert!(!valid_hotkey(&edit));
        edit = previous;
    }
}

#[cfg(test)]
fn saved_hotkeys() -> Value {
    json!({"revision":"3","supported":true,"saving":false,"error":"disable",
        "show":"F8","toggle":"F9","show_active":false,"toggle_active":false})
}

#[test]
fn legacy_disable_does_not_guess_which_key_failed() {
    let mut raw = saved_hotkeys();
    let v = projection(Some(&raw));
    assert_eq!(v.error, "disable");
    assert!(!v.show_disable_pending && !v.toggle_disable_pending);
    raw["error"] = json!("conflict");
    raw["show_active"] = json!(true);
    let v = projection(Some(&raw));
    assert!(v.show_active && !v.toggle_active);
    assert!(!v.show_disable_pending && !v.toggle_disable_pending);
    assert_eq!(v.error, "conflict");
    assert!(projection(None).revision.is_empty());
}

#[test]
fn pending_disable_preserves_each_independent_error() {
    for (show, toggle) in [(true, false), (false, true), (true, true)] {
        for error in [
            "",
            "disable",
            "invalid",
            "changed",
            "conflict",
            "save",
            "unavailable",
            "read",
        ] {
            let mut raw = saved_hotkeys();
            raw["error"] = json!(error);
            if show {
                raw["show_disable_pending"] = json!(true);
            }
            if toggle {
                raw["toggle_disable_pending"] = json!(true);
            }
            let v = projection(Some(&raw));
            assert_eq!(
                (v.show_disable_pending, v.toggle_disable_pending),
                (show, toggle)
            );
            assert_eq!(v.error, if error == "disable" { "" } else { error });
            assert!(!v.show_active && !v.toggle_active);
            if error == "read" {
                assert!(!v.supported && v.revision.is_empty());
            } else {
                assert_eq!((v.show.as_str(), v.toggle.as_str()), ("F8", "F9"));
            }
        }
    }
}

#[test]
fn warning_follows_owner_acknowledgement_and_rejects_bad_state() {
    let mut raw = saved_hotkeys();
    raw["show_disable_pending"] = json!(true);
    raw["toggle_disable_pending"] = json!(true);
    raw["saving"] = json!(true);
    let v = projection(Some(&raw));
    assert!(v.saving && v.show_disable_pending && v.toggle_disable_pending);
    raw["saving"] = json!(false);
    raw["revision"] = json!("4");
    raw["show"] = json!("");
    raw.as_object_mut().unwrap().remove("show_disable_pending");
    let v = projection(Some(&raw));
    assert!(!v.saving && !v.show_disable_pending && v.toggle_disable_pending);
    raw["toggle_active"] = json!(true);
    let bad = projection(Some(&raw));
    assert!(bad.toggle_disable_pending && !bad.toggle_active && !bad.supported);
    assert_eq!(bad.error, "read");
    raw.as_object_mut()
        .unwrap()
        .remove("toggle_disable_pending");
    raw["error"] = json!("");
    raw["revision"] = json!("5");
    let v = projection(Some(&raw));
    assert!(v.toggle_active && !v.toggle_disable_pending && v.error.is_empty());
    raw["toggle_disable_pending"] = json!("false");
    assert_eq!(projection(Some(&raw)).error, "read");
}

#[test]
fn read_failure_keeps_the_hotkey_section_without_authorizing_edits() {
    // A conflicting write returns only the previous revision and the pending opt-outs.
    let raw = json!({"revision":"3","supported":false,"saving":false,"error":"read",
        "show":"","toggle":"","show_active":false,"toggle_active":false,
        "show_disable_pending":true,"toggle_disable_pending":true});
    let v = projection(Some(&raw));
    assert_eq!(v.error, "read");
    assert!(v.show_disable_pending && v.toggle_disable_pending);
    assert!(v.revision.is_empty() && !v.supported && !v.saving);
    for action in ["show-main-window", "toggle-connection"] {
        for sequence in ["", "F8"] {
            assert!(!valid_hotkey(&json!({
                "revision":v.revision, "action":action, "sequence":sequence
            })));
        }
    }

    // The parent must mount the warning even when the edit revision is empty.
    let absent = projection(None);
    assert!(absent.revision.is_empty() && absent.error.is_empty());
    assert!(include_str!("preferences.slint").lines().any(|line| {
        line.trim() == r#"if PagesBridge.hotkey-revision != "" || PagesBridge.hotkey-error == "read": HotkeySettings {}"#
    }));
}
