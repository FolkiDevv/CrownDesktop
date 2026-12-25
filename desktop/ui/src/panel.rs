//! Окно и его модели. Отделено от канала Go и Трея, чтобы разметку можно было отрисовать в тесте.
use crate::protocol::State;
use crate::ui::{self, CrownWindow};
use crate::view::{self, Cta, Lang};
use slint::{Model, SharedString, VecModel};
use std::rc::Rc;

/// Что показать в окне: снимок Go и временное состояние UI.
pub struct Paint<'a> {
    /// Снимок Go, если связь жива.
    pub live: Option<&'a State>,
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
}

impl Panel {
    pub fn new(window: CrownWindow) -> Self {
        let servers = Rc::new(VecModel::<ui::ServerRow>::default());
        let facts = Rc::new(VecModel::<ui::Fact>::default());
        let summary = Rc::new(VecModel::<ui::Fact>::default());
        window.set_servers(servers.clone().into());
        window.set_facts(facts.clone().into());
        window.set_summary(summary.clone().into());
        Self {
            window,
            servers,
            facts,
            summary,
        }
    }

    /// Представление снимка для окна и Трея.
    pub fn screen(p: &Paint) -> view::Screen {
        match p.live {
            Some(s) => view::screen(s, p.lang),
            None => view::waiting(p.lang),
        }
    }

    pub fn paint(&self, p: &Paint) {
        let w = &self.window;
        let v = Self::screen(p);
        w.set_t(labels(&view::labels(p.lang)));
        let list = view::servers(p.live, p.lang);
        sync(
            &self.servers,
            list.rows
                .into_iter()
                .map(|r| ui::ServerRow {
                    id: r.id.into(),
                    name: r.name.into(),
                    note: r.note.into(),
                    selected: r.selected,
                    selectable: r.selectable && !p.ended,
                })
                .collect(),
        );
        w.set_servers_hint(list.hint.into());
        w.set_servers_summary(list.summary.into());
        let settings = view::settings(p.live, p.lang, p.tray_ok, &v.heading);
        w.set_settings(ui::Settings {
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
        w.set_s(ui::Screen {
            heading: v.heading.as_str().into(),
            detail: v.detail.as_str().into(),
            error: v.error.as_str().into(),
            cta_label: v.cta_label.as_str().into(),
            cta_enabled: v.cta != Cta::None && !p.ended,
            server: v.server.as_str().into(),
            group: v.group.as_str().into(),
            stats: v.stats,
            elapsed: v.elapsed.as_str().into(),
            down: v.down.as_str().into(),
            up: v.up.as_str().into(),
            proxy: v.proxy.as_str().into(),
            can_add: v.can_add && !p.ended,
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
        self.paint_onboarding(p);
    }

    /// Сводка подписки и два шага знакомства. Без связи с Go знакомство не показывается.
    fn paint_onboarding(&self, p: &Paint) {
        let step = match (p.live, p.onboarding.step()) {
            (None, _) | (_, view::Step::None) => 0,
            (_, view::Step::Summary) => 1,
            (_, view::Step::Method) => 2,
            (_, view::Step::Traffic) => 3,
        };
        self.window.set_step(step);
        self.window.set_first_import(p.onboarding.first());
        let Some(s) = p.live.filter(|_| step > 0) else {
            return;
        };
        sync(&self.summary, facts(view::summary(s, p.lang)));
        let m = view::method(s.scope, p.lang);
        let strings = |v: Vec<String>| -> slint::ModelRc<SharedString> {
            Rc::new(VecModel::from(
                v.into_iter().map(SharedString::from).collect::<Vec<_>>(),
            ))
            .into()
        };
        self.window.set_method(ui::Method {
            title: m.title.into(),
            summary: m.summary.into(),
            pros: strings(m.pros),
            cons: strings(m.cons),
        });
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
