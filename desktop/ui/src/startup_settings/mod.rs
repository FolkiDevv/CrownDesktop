//! Both switches track the owner's last confirmed state. Only a user
//! action on an enabled row sends the opposite value.
use crate::ui::{CrownWindow, StartupBridge};
use serde::Deserialize;
use serde_json::Value;
use slint::ComponentHandle;

#[derive(Default, Deserialize)]
struct Startup {
    revision: String,
    login: bool,
    connect: bool,
    login_note: String,
    connect_note: String,
    saving: bool,
    error: String,
}

impl Startup {
    fn requests(&self, tray: bool) -> (String, String) {
        let mut login = String::new();
        let mut connect = String::new();
        if self.saving || self.revision.parse::<u64>().is_err() || self.revision.is_empty() {
            return (login, connect);
        }
        let revision = &self.revision;
        if self.login || (tray && self.login_note.is_empty()) {
            login = format!(
                "startup:{}",
                serde_json::json!({"revision":revision, "login":!self.login})
            );
        }
        if self.connect || self.connect_note.is_empty() {
            connect = format!(
                "startup:{}",
                serde_json::json!({"revision":revision, "connect":!self.connect})
            );
        }
        (login, connect)
    }
}

pub fn update(window: &CrownWindow, pages: Option<&Value>, tray: bool) {
    let v = pages
        .and_then(|p| p.get("startup"))
        .and_then(|v| Startup::deserialize(v).ok())
        .unwrap_or_else(|| Startup {
            login_note: "unavailable".into(),
            connect_note: "unavailable".into(),
            ..Default::default()
        });
    let b = window.global::<StartupBridge>();
    let (login, connect) = v.requests(tray);
    b.set_login(v.login);
    b.set_connect(v.connect);
    b.set_login_request(login.into());
    b.set_connect_request(connect.into());
    b.set_login_note(if !tray && v.login_note.is_empty() {
        "tray".into()
    } else {
        v.login_note.into()
    });
    b.set_connect_note(v.connect_note.into());
    b.set_saving(v.saving);
    b.set_error(v.error.into());
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn unavailable_or_pending_never_enables_a_setting() {
        let mut state = Startup::default();
        assert_eq!(state.requests(true), Default::default());
        state.revision = "19".into();
        state.connect_note = "profile".into();
        assert_eq!(state.requests(false), Default::default());
        assert_eq!(
            state.requests(true).0,
            r#"startup:{"login":true,"revision":"19"}"#
        );
        state.login_note = "unsupported".into();
        assert_eq!(state.requests(true), Default::default());
        state.saving = true;
        state.connect = true;
        assert_eq!(state.requests(true), Default::default());
    }

    #[test]
    fn user_can_always_turn_off_when_tray_or_profile_is_lost() {
        let state = Startup {
            revision: "4".into(),
            login: true,
            connect: true,
            connect_note: "profile".into(),
            ..Default::default()
        };
        let (login, connect) = state.requests(false);
        assert_eq!(login, r#"startup:{"login":false,"revision":"4"}"#);
        assert_eq!(connect, r#"startup:{"connect":false,"revision":"4"}"#);
    }
}
