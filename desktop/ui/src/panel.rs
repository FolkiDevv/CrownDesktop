//! Окно и его модели. Отделено от канала Go и Трея, чтобы разметку можно было отрисовать в тесте.
use crate::protocol::{Scope, State};
use crate::ui::{self, CrownWindow};
use crate::view::{self, Lang};
use slint::{Model, SharedString, VecModel};
use std::rc::Rc;

#[path = "summary.rs"]
mod summary;
pub(crate) use summary::added_notice;

/// Что показать в окне: снимок Go и временное состояние UI.
pub struct Paint<'a> {
    /// Снимок Go, если связь жива.
    pub live: Option<&'a State>,
    pub own_group: bool,
    pub lang: Lang,
    pub tray_ok: bool,
    /// Go перестал читать команды: действия недоступны.
    pub ended: bool,
    pub onboarding: &'a view::Onboarding,
}

pub struct Panel {
    pub window: CrownWindow,
    servers: Rc<VecModel<ui::ServerRow>>,
    facts: Rc<VecModel<ui::Fact>>,
    summary: Rc<VecModel<ui::Fact>>,
    summary_enabled: Rc<VecModel<SharedString>>,
}

/// Сравниваем все остальные поля, включая видимость, ошибки и весь список серверов.
/// Старый снимок уже заменён, поэтому для сравнения его не нужно клонировать.
pub fn counters_only(mut old: State, current: &State) -> bool {
    if current.phase != crate::protocol::Phase::Connected {
        return false;
    }
    old.revision = current.revision;
    old.seconds = current.seconds;
    old.rx = current.rx;
    old.tx = current.tx;
    old == *current
}

// Routing describes which applications are covered, independently of the traffic mode.
fn routing_scope(scope: Option<Scope>, address: &str, lang: Lang) -> String {
    match scope {
        Some(Scope::Tun) => lang.tr("Все программы", "All apps").into(),
        Some(Scope::System) => lang
            .tr(
                "Программы с системным прокси",
                "Apps using the system proxy",
            )
            .into(),
        Some(Scope::Manual | Scope::Proxy) if address.is_empty() => lang
            .tr("Порт прокси выключен", "Proxy port disabled")
            .into(),
        Some(Scope::Manual | Scope::Proxy) => {
            format!(
                "{} {address}",
                lang.tr("Программы с прокси", "Apps using proxy")
            )
        }
        None => String::new(),
    }
}

// Match App::submit without sending a command or echoing the draft in errors.
fn check_link(text: &str, russian: bool) -> ui::LinkCheck {
    let url = text.trim();
    if url.is_empty() {
        return ui::LinkCheck::default();
    }
    if url.len() > crate::protocol::MAX_LINE_BYTES || !crate::protocol::import_fits(url) {
        let lang = if russian { Lang::Ru } else { Lang::En };
        return ui::LinkCheck {
            ready: false,
            error: view::labels(lang).too_long.into(),
        };
    }
    ui::LinkCheck {
        ready: true,
        error: SharedString::new(),
    }
}

impl Panel {
    pub fn paint_counters(&self, s: &State, lang: Lang) {
        self.window.set_elapsed(view::home_clock(s.seconds).into());
        self.window.set_down(view::speed(s.rx, lang).into());
        self.window.set_up(view::speed(s.tx, lang).into());
    }

    pub fn new(window: CrownWindow) -> Self {
        let servers = Rc::new(VecModel::<ui::ServerRow>::default());
        let facts = Rc::new(VecModel::<ui::Fact>::default());
        let summary = Rc::new(VecModel::<ui::Fact>::default());
        let summary_enabled = Rc::new(VecModel::<SharedString>::default());
        window.on_check_link(|text, russian| check_link(&text, russian));
        window.set_summary_enabled(summary_enabled.clone().into());
        window.set_servers(servers.clone().into());
        window.set_facts(facts.clone().into());
        window.set_summary(summary.clone().into());
        Self {
            window,
            servers,
            facts,
            summary,
            summary_enabled,
        }
    }

    /// Представление снимка для окна и Трея.
    pub fn screen(&self, p: &Paint) -> view::Screen {
        if p.ended {
            return view::lost(p.lang);
        }
        match p.live {
            Some(s) => view::project(s, p.lang, self.window.get_invalid_import()),
            None => view::waiting(p.lang),
        }
    }

    #[cfg(test)]
    pub fn paint(&self, p: &Paint) {
        self.paint_catalog(p, None);
    }

    pub fn paint_catalog(&self, p: &Paint, retained_lang: Option<Lang>) {
        // A retained snapshot must not repopulate settings, counters or onboarding.
        let p = &Paint {
            live: p.live.filter(|_| !p.ended),
            ..*p
        };
        let w = &self.window;
        let v = self.screen(p);
        let group = view::group_label(&v.group, p.lang, p.own_group);
        w.set_t(labels(&view::labels(p.lang)));
        w.set_busy(p.live.is_some_and(|s| {
            matches!(
                s.phase,
                crate::protocol::Phase::Connecting
                    | crate::protocol::Phase::Importing
                    | crate::protocol::Phase::Stopping
            )
        }));
        w.set_failed(
            p.live
                .is_some_and(|s| s.phase == crate::protocol::Phase::Failed),
        );
        w.set_refresh_failed(p.live.is_some_and(view::refresh_failed));
        w.set_warning(v.warning);
        w.set_tun(
            p.live
                .is_some_and(|s| s.scope == crate::protocol::Scope::Tun),
        );
        w.set_system_proxy(
            p.live
                .is_some_and(|s| s.scope == crate::protocol::Scope::System),
        );
        let list = view::server_update(p.live, p.lang, retained_lang.filter(|_| !p.ended));
        if let Some(rows) = list.rows {
            sync(
                &self.servers,
                rows.into_iter()
                    .map(|r| ui::ServerRow {
                        fixed: r.fixed && crate::parity_pages::card_handle(&r.id),
                        id: r.id.into(),
                        name: r.name.into(),
                        note: r.note.into(),
                        selected: r.selected,
                        selectable: r.selectable && !p.ended,
                    })
                    .collect(),
            );
        }
        w.set_servers_hint(list.hint.into());
        w.set_servers_summary(list.summary.into());
        let settings = view::settings(p.live, p.lang, p.tray_ok, &v.heading, group);
        w.set_own_group(p.own_group && !group.is_empty());
        w.set_display_address(view::address_for_card(&settings.address).into());
        let (label, action, note) = match p.live.map(|s| s.scope) {
            Some(crate::protocol::Scope::Manual) => (
                p.lang.tr("Выбрать системный прокси", "Use system proxy"),
                "system",
                p.lang.tr(
                    "Этот режим изменит настройки системы при подключении.",
                    "This mode changes system settings when you connect.",
                ),
            ),
            Some(crate::protocol::Scope::System) => (
                p.lang.tr("Выбрать «Только прокси»", "Use proxy only"),
                "manual",
                "",
            ),
            _ => ("", "", ""),
        };
        w.set_switch_method(label.into());
        w.set_switch_action(action.into());
        w.set_switch_note(note.into());
        w.set_settings(ui::Settings {
            routing_scope: routing_scope(p.live.map(|s| s.scope), &settings.address, p.lang).into(),
            method: settings.method.into(),
            address: settings.address.into(),
            scope: settings.scope.into(),
            permissions: settings.permissions.into(),
        });
        sync(&self.facts, facts(settings.facts));
        w.set_language_index(match p.lang {
            Lang::Ru => 0,
            Lang::En => 1,
        });
        if let Some(s) = p
            .live
            .filter(|s| s.phase == crate::protocol::Phase::Connected)
        {
            w.set_elapsed(view::home_clock(s.seconds).into());
        } else {
            w.set_elapsed(v.elapsed.as_str().into());
        }
        w.set_down(v.down.as_str().into());
        w.set_up(v.up.as_str().into());
        w.set_s(ui::Screen {
            heading: v.heading.as_str().into(),
            detail: v.detail.as_str().into(),
            error: v.error.as_str().into(),
            cta_label: v.cta_label.as_str().into(),
            cta_enabled: v.cta.enabled(p.ended, w.get_repair().running),
            server: v.server.as_str().into(),
            group: group.into(),
            stats: v.stats,
            proxy: v.proxy.as_str().into(),
            can_add: v.can_add && !p.ended && !w.get_repair().running,
            welcome: v.welcome && !p.ended,
            pending: if p.ended {
                SharedString::new()
            } else {
                v.pending.as_str().into()
            },
        });
        if !v.can_add {
            w.set_adding(false);
        }
        w.set_tray_ok(p.tray_ok);
        self.paint_onboarding(p, group);
    }

    /// Сводка подписки и два шага знакомства. Без связи с Go знакомство не показывается.
    fn paint_onboarding(&self, p: &Paint, group: &str) {
        let step = match (p.live, p.onboarding.step()) {
            (None, _) | (_, view::Step::None) => 0,
            (_, view::Step::DownloadFailed) => -1,
            (_, view::Step::Summary) => 1,
            (_, view::Step::Method) => 2,
            (_, view::Step::Traffic) => 3,
        };
        let subscription = p.onboarding.subscription().filter(|_| step == 1);
        let personal = p.onboarding.personal_servers().filter(|_| step == 1);
        let mut rows = summary::Presentation::default();
        if let Some(result) = subscription {
            rows = summary::present(result, p.lang);
        } else if let Some(servers) = personal {
            rows.facts.push((
                p.lang.tr("Добавлено", "Added").to_owned(),
                summary::servers(servers, p.lang),
            ));
        } else if let Some(s) = p.live.filter(|_| step == 1) {
            // The v2 stand has no committed addition event.
            rows.facts = view::summary(s, p.lang, group);
        }
        sync(&self.summary, facts(rows.facts));
        sync(
            &self.summary_enabled,
            rows.enabled.into_iter().map(SharedString::from).collect(),
        );
        self.window.set_personal_import(personal.is_some());
        self.window.set_first_subscription(subscription.is_some());
        self.window.set_first_import(p.onboarding.first());
        self.window
            .set_download_error(p.onboarding.download_error(p.lang).into());
        self.window.set_step(step);
        if step <= 0 {
            return;
        }
        let method = |scope| {
            let m = view::method(scope, p.lang);
            let strings = |v: Vec<String>| -> slint::ModelRc<SharedString> {
                Rc::new(VecModel::from(
                    v.into_iter().map(SharedString::from).collect::<Vec<_>>(),
                ))
                .into()
            };
            ui::Method {
                title: m.title.into(),
                summary: m.summary.into(),
                pros: strings(m.pros),
                cons: strings(m.cons),
            }
        };
        self.window
            .set_tun_method(method(crate::protocol::Scope::Tun));
        self.window
            .set_proxy_method(method(crate::protocol::Scope::Manual));
        self.window
            .set_system_method(method(crate::protocol::Scope::System));
    }
}

fn facts(list: Vec<(String, String)>) -> Vec<ui::Fact> {
    list.into_iter()
        .map(|(label, value)| ui::Fact {
            label: label.into(),
            value: value.into(),
        })
        .collect()
}

fn labels(l: &view::Labels) -> ui::Labels {
    ui::Labels {
        add: l.add.into(),
        add_title: l.add_title.into(),
        url_label: l.url_label.into(),
        import: l.import.into(),
        back: l.back.into(),
        server: l.server.into(),
        group: l.group.into(),
        elapsed: l.elapsed.into(),
        down: l.down.into(),
        up: l.up.into(),
        proxy: l.proxy.into(),
        confirm_title: l.confirm_title.into(),
        confirm_body: l.confirm_body.into(),
        confirm_trust: l.confirm_trust.into(),
        confirm: l.confirm.into(),
        cancel: l.cancel.into(),
        language: l.language.into(),
        language_switch: l.language_switch.into(),
        quit: l.quit.into(),
        no_tray: l.no_tray.into(),
        nav: l.nav.into(),
        home: l.home.into(),
        servers: l.servers.into(),
        settings: l.settings.into(),
        choose: l.choose.into(),
        language_title: l.language_title.into(),
        connection: l.connection.into(),
        method: l.method.into(),
        address: l.address.into(),
        permissions: l.permissions.into(),
        about: l.about.into(),
        current: l.current.into(),
        welcome_title: l.welcome_title.into(),
        welcome_body: l.welcome_body.into(),
        stand_note: l.stand_note.into(),
        where_title: l.where_title.into(),
        where_body: l.where_body.into(),
        change_server: l.change_server.into(),
        added_title: l.added_title.into(),
        updated_title: l.updated_title.into(),
        added_next: l.added_next.into(),
        updated_body: l.updated_body.into(),
        next: l.next.into(),
        done: l.done.into(),
        step_method: l.step_method.into(),
        step_traffic: l.step_traffic.into(),
        method_title: l.method_title.into(),
        method_body: l.method_body.into(),
        plus: l.plus.into(),
        minus: l.minus.into(),
        traffic_title: l.traffic_title.into(),
        traffic_body: l.traffic_body.into(),
    }
}

/// Меняет только изменившиеся строки: список не теряет прокрутку и фокус при каждом снимке.
pub fn sync<T: Clone + PartialEq + 'static>(model: &VecModel<T>, rows: Vec<T>) {
    if model.row_count() != rows.len() {
        model.set_vec(rows);
        return;
    }
    for (i, row) in rows.into_iter().enumerate() {
        if model.row_data(i).as_ref() != Some(&row) {
            model.set_row_data(i, row);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::protocol::{Command, MAX_LINE_BYTES, Phase, decode_state, encode};

    #[test]
    fn manual_link_checks_trimmed_encoded_size() {
        let overhead = encode(&Command::import(u64::MAX, String::new()))
            .unwrap()
            .len();
        let limit = MAX_LINE_BYTES - overhead;
        let exact = "a".repeat(limit);
        for russian in [false, true] {
            for blank in ["", "  ", "\u{a0}\t\u{2003}"] {
                let check = check_link(blank, russian);
                assert!(!check.ready && check.error.is_empty());
            }
            assert!(check_link(&format!("  {exact}\n"), russian).ready);
            let lang = if russian { Lang::Ru } else { Lang::En };
            for too_long in [
                format!("{exact}x"),
                "ю".repeat(limit / 2 + 1),
                "\\".repeat(limit / 2 + 1),
                "a".repeat(MAX_LINE_BYTES + 1),
            ] {
                let check = check_link(&too_long, russian);
                assert!(!check.ready);
                assert_eq!(check.error.as_str(), view::labels(lang).too_long);
            }
            let corrected = check_link(" x ", russian);
            assert!(corrected.ready && corrected.error.is_empty());
        }
    }

    #[test]
    fn routing_scope_tracks_the_effective_method_and_full_endpoint() {
        let mut state = decode_state(
            include_str!("../schema/examples/states.jsonl")
                .lines()
                .next()
                .unwrap()
                .as_bytes(),
        )
        .unwrap();
        let subtitle = |s: &State, lang| {
            let settings = view::settings(Some(s), lang, false, "", &s.group);
            routing_scope(Some(s.scope), &settings.address, lang)
        };
        for scope in [Scope::Manual, Scope::Proxy] {
            state.scope = scope;
            state.listen = "127.0.0.1".into();
            state.port = 2080;
            assert_eq!(
                subtitle(&state, Lang::En),
                "Apps using proxy 127.0.0.1:2080"
            );
            assert_eq!(
                subtitle(&state, Lang::Ru),
                "Программы с прокси 127.0.0.1:2080"
            );
            state.listen = "2001:db8:1234:5678:9abc:def0:1234:5678".into();
            state.port = 65535;
            assert_eq!(
                subtitle(&state, Lang::En),
                "Apps using proxy [2001:db8:1234:5678:9abc:def0:1234:5678]:65535"
            );
            state.port = 0;
            assert_eq!(subtitle(&state, Lang::Ru), "Порт прокси выключен");
            state.listen.clear();
            state.port = 2080;
            assert_eq!(subtitle(&state, Lang::En), "Proxy port disabled");
        }
        state.listen = "127.0.0.1".into();
        state.scope = Scope::Tun;
        assert_eq!(subtitle(&state, Lang::En), "All apps");
        assert_eq!(subtitle(&state, Lang::Ru), "Все программы");
        state.scope = Scope::System;
        assert_eq!(subtitle(&state, Lang::En), "Apps using the system proxy");
        assert_eq!(subtitle(&state, Lang::Ru), "Программы с системным прокси");
        assert_eq!(routing_scope(None, "", Lang::En), "");
    }

    #[test]
    fn fast_path_only_for_counters() {
        let start = include_str!("../schema/examples/states.jsonl")
            .lines()
            .map(|s| decode_state(s.as_bytes()).unwrap())
            .find(|s| s.phase == Phase::Connected)
            .unwrap();
        let mut tick = start.clone();
        tick.revision += 1;
        tick.rx += 5;
        tick.tx += 7;
        tick.seconds += 1;
        assert!(counters_only(start.clone(), &tick));
        let mut change = tick.clone();
        change.visible = !change.visible;
        assert!(!counters_only(start.clone(), &change));
        let mut change = tick.clone();
        change.error = "error".into();
        assert!(!counters_only(start.clone(), &change));
        let mut change = tick.clone();
        change.phase = Phase::Stopping;
        assert!(!counters_only(start.clone(), &change));
        assert!(!tick.servers.is_empty());
        tick.servers[0].name.push('!');
        assert!(!counters_only(start, &tick));
    }
}
