//! The native tray is a second entry point to the existing window actions.
//! Keep the owner's route revision across a reveal, never clipboard contents.
use crate::{
    App,
    protocol::{Phase, State},
    ui::{CrownTray, PagesBridge, ProtectionBridge, RoutingBridge, TrayMode},
    view::Lang,
    with_app,
};
use slint::{ComponentHandle, VecModel};
use std::{
    rc::Rc,
    time::{Duration, Instant},
};

pub(super) struct Choice {
    row: TrayMode,
    clicked: Instant,
    opening: bool,
}

struct Modes {
    revision: String,
    current: String,
    finding: String,
    offered: [bool; 3],
    editable: bool,
    reconnect: bool,
}

impl Modes {
    fn title(&self, lang: Lang, phase: Option<Phase>) -> String {
        let name = lang.tr("Режим трафика", "Traffic mode");
        let value = match self.current.as_str() {
            "auto" if matches!(phase, Some(Phase::Connecting | Phase::Connected)) => {
                match self.finding.as_str() {
                    "whitelist" => lang.tr(
                        "Интеллектуальный · Белые списки",
                        "Intelligence · Whitelists",
                    ),
                    "normal" | "no_internet" => {
                        lang.tr("Интеллектуальный · Стандартный", "Intelligence · Standard")
                    }
                    _ => lang.tr(
                        "Интеллектуальный · проверяем сеть",
                        "Intelligence · checking the network",
                    ),
                }
            }
            "custom" => lang.tr("Свои правила", "Own rules"),
            "proxy" => lang.tr("Прокси без исключений", "Proxy without exceptions"),
            mode => match options(lang).into_iter().find(|(key, _)| *key == mode) {
                Some((_, title)) => title,
                None => return name.into(),
            },
        };
        format!("{name} · {value}")
    }

    fn rows(&self, lang: Lang, state: Option<(Phase, bool)>) -> Vec<TrayMode> {
        let Some((phase, visible)) = state else {
            return vec![];
        };
        if self.revision.is_empty()
            || self
                .revision
                .chars()
                .any(|c| c.is_whitespace() || c.is_control())
            || !matches!(
                self.current.as_str(),
                "auto" | "smart" | "whitelist" | "proxy" | "custom"
            )
        {
            return vec![];
        }
        // The owner sets editable=false when hidden. The click may request
        // Show, but can never perform an edit until a visible, editable frame.
        let ready = (!visible || self.editable)
            && self.current != "custom"
            && matches!(
                phase,
                Phase::Empty | Phase::Ready | Phase::Failed | Phase::Connected
            )
            && self.reconnect == (phase == Phase::Connected);
        options(lang)
            .into_iter()
            .zip(self.offered)
            .map(|((key, title), offered)| TrayMode {
                key: key.into(),
                title: title.into(),
                current: self.current.as_str().into(),
                revision: self.revision.as_str().into(),
                live: self.reconnect,
                enabled: ready && offered,
            })
            .collect()
    }
}

fn options(lang: Lang) -> [(&'static str, &'static str); 3] {
    [
        ("auto", lang.tr("Интеллектуальный", "Intelligence")),
        ("smart", lang.tr("Стандартный", "Standard")),
        ("whitelist", lang.tr("Белые списки", "Whitelists")),
    ]
}

// Do not offer tray imports to old renderers. Only the private library
// binds each import to a question and requires an explicit answer.
fn available(tray: bool, private: bool, state: Option<&State>) -> bool {
    tray && private && state.is_some_and(|s| s.pending.is_empty() && s.error != "restore_required")
}

fn valid(row: &TrayMode, rows: &[TrayMode], age: Duration) -> bool {
    age <= Duration::from_secs(5) && row.enabled && row.key != row.current && rows.contains(row)
}

impl App {
    fn tray_available(&self) -> bool {
        available(
            self.tray_ok,
            self.window().get_has_stream() && self.inbox.home.is_some(),
            self.paint().live,
        ) && !self.window().get_repair().running
            && self.window().get_step() == 0
    }

    // Local dialogs and file pickers can change after the menu was opened.
    fn tray_blocked(&self) -> bool {
        let w = self.window();
        let routes = w.global::<RoutingBridge>();
        self.pending_import
            || w.get_invalid_import()
            || w.get_adding()
            || routes.get_confirm()
            || routes.get_picking()
            || !w.global::<ProtectionBridge>().get_confirm().is_empty()
            || w.global::<PagesBridge>().get_saving()
    }

    fn tray_modes(&self) -> (String, Vec<TrayMode>) {
        let b = self.window().global::<RoutingBridge>();
        let modes = Modes {
            revision: b.get_revision().into(),
            current: b.get_mode().into(),
            finding: b.get_finding().into(),
            offered: [b.get_auto(), b.get_smart(), b.get_whitelist()],
            editable: b.get_editable(),
            reconnect: b.get_reconnect(),
        };
        let state =
            self.state.as_ref().filter(|_| {
                self.tray_available()
                    && self.inbox.home.as_ref().is_some_and(|h| !h.vm)
                    && self.inbox.pages.as_ref().is_some_and(|p| {
                        p["routing"]["reconnect"].as_bool() == Some(modes.reconnect)
                    })
            });
        (
            modes.title(self.lang, self.state.as_ref().map(|s| s.phase)),
            modes.rows(self.lang, state.map(|s| (s.phase, s.visible))),
        )
    }

    pub(super) fn update_tray_actions(&self) {
        let (title, rows) = self.tray_modes();
        self.tray.set_mode_title(title.into());
        self.tray.set_modes(Rc::new(VecModel::from(rows)).into());
        self.tray.set_paste_title(
            self.lang
                .tr("Добавить из буфера обмена", "Add from the clipboard")
                .into(),
        );
        self.tray
            .set_paste_enabled(self.tray_available() && self.window().get_s().can_add);
    }

    fn tray_paste(&mut self) {
        if !self.tray_available() || !self.window().get_s().can_add || self.tray_blocked() {
            return;
        }
        self.tray_choice = None;
        // Read once, synchronously on this explicit click. No delayed read
        // after another app could have replaced the clipboard on reveal.
        if !self.shown {
            self.show_if_hidden();
            if !self.shown {
                return;
            }
            self.window().set_window_shown(true);
            self.command("show");
        }
        self.window().window().set_minimized(false);
        self.window().set_page(3);
        self.command("paste");
    }

    fn accepts(&self, choice: &Choice) -> bool {
        !self.tray_blocked() && valid(&choice.row, &self.tray_modes().1, choice.clicked.elapsed())
    }

    pub(super) fn resume_tray_choice(&mut self) {
        let Some(mut choice) = self.tray_choice.take() else {
            return;
        };
        if !self.accepts(&choice) {
            return;
        }
        if !self.state.as_ref().is_some_and(|s| s.visible) {
            if !choice.opening {
                self.tray_choice = Some(choice);
            }
            return;
        }
        if !self.shown || !self.window().get_window_shown() {
            return;
        }
        if !choice.opening {
            let w = self.window();
            w.window().set_minimized(false);
            w.global::<PagesBridge>().set_routing_tab(0);
            w.set_page(4);
            choice.opening = true;
            // Leave APP's borrow and let RoutingPage cancel the previous
            // tab's confirmation before raising the new question.
            if slint::invoke_from_event_loop(apply).is_err() {
                return;
            }
        }
        self.tray_choice = Some(choice);
    }
}

fn apply() {
    let mut edit = None;
    with_app(|app| {
        if !app.tray_choice.as_ref().is_some_and(|c| c.opening) {
            return;
        }
        let Some(choice) = app.tray_choice.take() else {
            return;
        };
        let w = app.window();
        if app.accepts(&choice)
            && app.shown
            && w.get_window_shown()
            && app.state.as_ref().is_some_and(|s| s.visible)
            && w.get_page() == 4
            && w.global::<PagesBridge>().get_routing_tab() == 0
        {
            edit = Some((w.clone_strong(), choice.row.key));
        }
    });
    // The existing bridge validates again and owns auto / reconnect consent.
    // It may synchronously invoke App::command, so release APP first.
    if let Some((w, key)) = edit {
        w.global::<RoutingBridge>()
            .invoke_edit("mode".into(), key, "".into());
    }
}

pub(super) fn install(tray: &CrownTray) {
    tray.on_paste(|| with_app(App::tray_paste));
    tray.on_choose_mode(|row| {
        with_app(|app| {
            let choice = Choice {
                row,
                clicked: Instant::now(),
                opening: false,
            };
            if app.tray_choice.as_ref().is_some_and(|c| c.opening) || !app.accepts(&choice) {
                return;
            }
            app.tray_choice = Some(choice);
            if app.state.as_ref().is_some_and(|s| s.visible) {
                app.resume_tray_choice();
            } else {
                app.command("show");
            }
        });
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{protocol::Scope, view};
    fn modes() -> Modes {
        Modes {
            current: "smart".into(),
            revision: "7-2".into(),
            finding: String::new(),
            editable: true,
            reconnect: false,
            offered: [true, true, true],
        }
    }

    #[test]
    fn menu_order_titles_and_owner_checkmark() {
        let mut m = modes();
        for (lang, labels) in [
            (Lang::En, ["Intelligence", "Standard", "Whitelists"]),
            (
                Lang::Ru,
                ["Интеллектуальный", "Стандартный", "Белые списки"],
            ),
        ] {
            let rows = m.rows(lang, Some((Phase::Ready, true)));
            assert_eq!(
                rows.iter().map(|r| r.title.as_str()).collect::<Vec<_>>(),
                labels
            );
            assert_eq!(
                rows.iter().map(|r| r.key == r.current).collect::<Vec<_>>(),
                [false, true, false]
            );
            assert!(!valid(&rows[1], &rows, Duration::ZERO));
        }
        m.current = "auto".into();
        assert_eq!(
            m.title(Lang::Ru, Some(Phase::Connecting)),
            "Режим трафика · Интеллектуальный · проверяем сеть"
        );
        for (finding, value) in [
            ("whitelist", "Whitelists"),
            ("normal", "Standard"),
            ("no_internet", "Standard"),
        ] {
            m.finding = finding.into();
            assert_eq!(
                m.title(Lang::En, Some(Phase::Connected)),
                format!("Traffic mode · Intelligence · {value}")
            );
            assert_eq!(
                m.title(Lang::En, Some(Phase::Stopping)),
                "Traffic mode · Intelligence"
            );
        }
    }

    #[test]
    fn hidden_selection_needs_matching_editable_reveal() {
        let mut m = modes();
        m.editable = false;
        let menu = |m: &Modes, visible| m.rows(Lang::En, Some((Phase::Ready, visible)));
        let clicked = menu(&m, false)[0].clone();
        assert!(clicked.enabled);
        assert!(!valid(&clicked, &menu(&m, true), Duration::ZERO));
        m.editable = true;
        assert!(valid(&clicked, &menu(&m, true), Duration::ZERO));
        assert!(!valid(&clicked, &menu(&m, true), Duration::from_secs(6)));
        m.offered[0] = false;
        assert!(!valid(&clicked, &menu(&m, true), Duration::ZERO));
        m.offered[0] = true;
        m.current = "whitelist".into();
        assert!(!valid(&clicked, &menu(&m, true), Duration::ZERO));
        m.current = "smart".into();
        for revision in ["7-3", "", " 7-2", "7\n-2"] {
            m.revision = revision.into();
            assert!(!valid(&clicked, &menu(&m, true), Duration::ZERO));
        }
    }

    #[test]
    fn active_edits_cannot_use_an_idle_revision_or_drop_reconnect() {
        let mut m = modes();
        let menu = |m: &Modes, p| m.rows(Lang::En, Some((p, true)));
        let idle = menu(&m, Phase::Ready)[2].clone();
        assert!(menu(&m, Phase::Connected).iter().all(|r| !r.enabled));
        m.reconnect = true;
        for phase in [
            Phase::Ready,
            Phase::Connecting,
            Phase::Stopping,
            Phase::Importing,
        ] {
            assert!(menu(&m, phase).iter().all(|r| !r.enabled));
        }
        for current in ["auto", "smart", "whitelist", "proxy"] {
            m.current = current.into();
            let live = menu(&m, Phase::Connected);
            assert!(!valid(&idle, &live, Duration::ZERO));
            for row in &live {
                assert!(row.live);
                assert_eq!(valid(row, &live, Duration::ZERO), row.key != current);
            }
        }
        m.current = "custom".into();
        assert!(menu(&m, Phase::Connected).iter().all(|r| !r.enabled));
        m.current = "invalid".into();
        assert!(menu(&m, Phase::Connected).is_empty());
        assert!(m.rows(Lang::En, None).is_empty());
    }

    #[test]
    fn paste_requires_a_private_tray_and_an_idle_owner() {
        let mut s = State {
            version: 2,
            revision: 1,
            phase: Phase::Ready,
            visible: false,
            scope: Scope::Proxy,
            server: String::new(),
            group: String::new(),
            pending: String::new(),
            error: String::new(),
            seconds: 0,
            rx: 0,
            tx: 0,
            port: 2080,
            listen: "127.0.0.1".into(),
            servers: vec![],
        };
        let paste = |host, private, s: &State| {
            available(host, private, Some(s)) && view::screen(s, Lang::En).can_add
        };
        assert!(!available(true, true, None));
        assert!(!paste(false, true, &s));
        assert!(!paste(true, false, &s));
        assert!(paste(true, true, &s));
        s.visible = true;
        for phase in Phase::ALL {
            s.phase = *phase;
            assert_eq!(
                paste(true, true, &s),
                matches!(phase, Phase::Ready | Phase::Empty | Phase::Failed)
            );
        }
        s.phase = Phase::Failed;
        s.error = "restore_required".into();
        assert!(!paste(true, true, &s));
        s.error.clear();
        s.pending = "test.invalid".into();
        assert!(!paste(true, true, &s));
    }
}
