#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]
//! CrownUI: окно и Трей Crown. Состояние приходит от Go через stdin, команды уходят в stdout.
//! Сеть, учётные данные и хранилище здесь не используются.
mod link;
mod protocol;
mod tray_host;
mod ui;
mod view;

use link::{End, Link, Request};
use protocol::{Action, State};
use slint::{ComponentHandle, Model, Rgba8Pixel, SharedPixelBuffer, SharedString, VecModel};
use std::cell::RefCell;
use std::rc::Rc;
use std::sync::atomic::{AtomicI32, Ordering};
use tray_host::HostEvent;
use ui::{CrownTray, CrownWindow};
use view::{Cta, Lang};

/// Код выхода: 0 при EOF, 2 при нарушении протокола, 3 если Go перестал читать.
static EXIT: AtomicI32 = AtomicI32::new(0);

enum Event {
    State(Box<State>),
    End(End),
    Host(HostEvent),
    #[cfg_attr(not(target_os = "macos"), allow(dead_code))]
    Reopen,
}

struct App {
    window: CrownWindow,
    tray: CrownTray,
    link: Link,
    lang: Lang,
    state: Option<State>,
    servers: Rc<VecModel<ui::ServerRow>>,
    facts: Rc<VecModel<ui::Fact>>,
    tray_ok: bool,
    shown: bool,
    ended: bool,
}

thread_local! { static APP: RefCell<Option<App>> = const { RefCell::new(None) }; }

fn post(event: Event) {
    // Ошибка значит, что цикл событий уже завершён.
    let _ = slint::invoke_from_event_loop(move || handle(event));
}

fn with_app(f: impl FnOnce(&mut App)) {
    APP.with_borrow_mut(|app| {
        if let Some(app) = app.as_mut() {
            f(app)
        }
    })
}

fn handle(event: Event) {
    with_app(|app| match event {
        Event::State(state) => {
            app.state = Some(*state);
            app.render();
        }
        Event::End(end) => app.end(end),
        Event::Host(HostEvent::Lost) => {
            app.tray_ok = false;
            let _ = app.tray.hide();
            app.render();
        }
        Event::Host(HostEvent::Back) => {
            // Значок регистрируется у нового хоста заново.
            let _ = app.tray.hide();
            app.tray_ok = app.tray.show().is_ok();
            app.render();
        }
        Event::Reopen => app.command("show"),
    })
}

impl App {
    /// Общий вход для окна и Трея.
    fn command(&mut self, name: &str) {
        if self.ended {
            // Go не читает команды: выход остаётся за пользователем.
            if name == "quit" {
                let _ = slint::quit_event_loop();
            }
            return;
        }
        match name {
            "cta" => match self.screen().cta {
                Cta::Send(action) => self.link.send(Request::Action(action)),
                Cta::OpenImport => {
                    self.window.set_page(0);
                    self.window.set_adding(true);
                    self.command("show");
                }
                Cta::None => {}
            },
            other => match Action::parse(other) {
                Some(Action::Hello | Action::Import) | None => {}
                // Без Трея скрытое окно нельзя вернуть: закрытие означает явный выход.
                Some(Action::Hide) if !self.tray_ok => {
                    self.link.send(Request::Action(Action::Quit))
                }
                Some(action) => self.link.send(Request::Action(action)),
            },
        }
    }

    /// Выбор сервера уходит в Go. Доступность проверяет Go, здесь только id из снимка.
    fn select(&mut self, id: &str) {
        let known = self
            .state
            .as_ref()
            .is_some_and(|s| s.servers.iter().any(|v| v.id == id && v.selectable));
        if known && !self.ended {
            self.link.send(Request::Select(id.to_owned()));
        }
    }

    fn submit(&mut self, url: &str) {
        let url = url.trim();
        if url.is_empty() || self.ended {
            return;
        }
        if !protocol::import_fits(url) {
            self.window
                .set_notice(view::labels(self.lang).too_long.into());
            return;
        }
        self.window.set_notice(SharedString::new());
        self.link.send(Request::Import(url.to_owned()));
        self.window.set_adding(false);
        self.window.set_draft(SharedString::new());
    }

    fn screen(&self) -> view::Screen {
        match &self.state {
            Some(s) if !self.ended => view::screen(s, self.lang),
            _ => view::waiting(self.lang),
        }
    }

    fn render(&mut self) {
        let v = self.screen();
        let l = view::labels(self.lang);
        let enabled = v.cta != Cta::None && !self.ended;
        self.window.set_t(ui::Labels {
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
            confirm: l.confirm.into(),
            cancel: l.cancel.into(),
            language: l.language.into(),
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
        });
        let live = self.state.as_ref().filter(|_| !self.ended);
        let list = view::servers(live, self.lang);
        sync(
            &self.servers,
            list.rows
                .into_iter()
                .map(|r| ui::ServerRow {
                    id: r.id.into(),
                    name: r.name.into(),
                    note: r.note.into(),
                    selected: r.selected,
                    selectable: r.selectable && !self.ended,
                })
                .collect(),
        );
        self.window.set_servers_hint(list.hint.into());
        self.window.set_servers_summary(list.summary.into());
        let settings = view::settings(live, self.lang, self.tray_ok, &v.heading);
        self.window.set_settings(ui::Settings {
            method: settings.method.into(),
            address: settings.address.into(),
            scope: settings.scope.into(),
            permissions: settings.permissions.into(),
        });
        sync(
            &self.facts,
            settings
                .facts
                .into_iter()
                .map(|(label, value)| ui::Fact {
                    label: label.into(),
                    value: value.into(),
                })
                .collect(),
        );
        self.window.set_language_index(match self.lang {
            Lang::Ru => 0,
            Lang::En => 1,
        });
        self.window.set_s(ui::Screen {
            heading: v.heading.as_str().into(),
            detail: v.detail.as_str().into(),
            error: v.error.as_str().into(),
            cta_label: v.cta_label.as_str().into(),
            cta_enabled: enabled,
            server: v.server.as_str().into(),
            group: v.group.as_str().into(),
            stats: v.stats,
            elapsed: v.elapsed.as_str().into(),
            down: v.down.as_str().into(),
            up: v.up.as_str().into(),
            proxy: v.proxy.as_str().into(),
            can_add: v.can_add && !self.ended,
            pending: if self.ended {
                SharedString::new()
            } else {
                v.pending.as_str().into()
            },
        });
        if !v.can_add {
            self.window.set_adding(false);
        }
        self.window.set_tray_ok(self.tray_ok);
        self.tray.set_tip(v.tooltip.as_str().into());
        self.tray.set_window_label(v.window_label.as_str().into());
        self.tray.set_window_action(v.window_action.as_str().into());
        self.tray.set_cta_label(v.cta_label.as_str().into());
        self.tray.set_cta_enabled(enabled);
        self.tray.set_quit_label(l.quit.into());
        self.sync_window();
    }

    /// Окно видно, если так решил Go, и всегда, если Трея нет.
    fn sync_window(&mut self) {
        let want = match &self.state {
            Some(s) => s.visible || !self.tray_ok,
            None => !self.tray_ok,
        };
        if want && !self.shown {
            if self.window.show().is_ok() {
                self.shown = true;
            }
            // Go считает окно скрытым, но вернуть его без Трея нечем: сообщить о показе.
            if self.state.as_ref().is_some_and(|s| !s.visible) {
                self.link.send(Request::Action(Action::Show));
            }
        } else if !want && self.shown {
            let _ = self.window.hide();
            self.shown = false;
        }
    }

    fn end(&mut self, end: End) {
        self.ended = true;
        match end {
            End::Eof => slint::quit_event_loop().ok(),
            End::Protocol(e) => {
                eprintln!("CrownUI: protocol mismatch: {e}");
                EXIT.store(2, Ordering::Relaxed);
                slint::quit_event_loop().ok()
            }
            End::Broken(e) => {
                eprintln!("CrownUI: Go stopped reading commands: {e}");
                EXIT.store(3, Ordering::Relaxed);
                // Показать неопределённое состояние вместо последнего снимка до EOF.
                self.window.set_notice(view::labels(self.lang).lost.into());
                self.render();
                if !self.shown && self.window.show().is_ok() {
                    self.shown = true;
                }
                None
            }
        };
    }
}

/// Меняет только изменившиеся строки: список не теряет прокрутку и фокус при каждом снимке.
fn sync<T: Clone + PartialEq + 'static>(model: &VecModel<T>, rows: Vec<T>) {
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

/// Значок Трея из маски макета. Заменить файлом из res/crown при упаковке.
fn icon() -> slint::Image {
    let pixels: Vec<u8> = (0i32..32 * 32)
        .flat_map(|i| {
            let (x, y) = (i % 32, i / 32);
            let inside = (5..=26).contains(&x)
                && (6..=24).contains(&y)
                && (y >= 20
                    || (y < 19
                        && (y >= 6 + (x - 5) || y >= 6 + (26 - x) || y >= 4 + 2 * (x - 16).abs())));
            [191, 28, 83, if inside { 255 } else { 0 }]
        })
        .collect();
    slint::Image::from_rgba8(SharedPixelBuffer::<Rgba8Pixel>::clone_from_slice(
        &pixels, 32, 32,
    ))
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    if args.iter().any(|a| a == "--version") {
        println!(
            "CrownUI {} protocol {}",
            env!("CARGO_PKG_VERSION"),
            protocol::PROTOCOL_VERSION
        );
        return;
    }
    let lang = Lang::detect(&args, |k| std::env::var(k).ok());
    if let Err(e) = run(lang) {
        eprintln!("CrownUI: {e}");
        std::process::exit(1);
    }
    std::process::exit(EXIT.load(Ordering::Relaxed));
}

fn run(lang: Lang) -> Result<(), slint::PlatformError> {
    let window = CrownWindow::new()?;
    let tray = CrownTray::new()?;
    let picture = icon();
    window.set_picture(picture.clone());
    tray.set_picture(picture);

    window.on_command(|name| with_app(|app| app.command(&name)));
    tray.on_command(|name| with_app(|app| app.command(&name)));
    window.on_submit(|url| with_app(|app| app.submit(&url)));
    window.on_select_server(|id| with_app(|app| app.select(&id)));
    window.on_set_language(|index| {
        with_app(|app| {
            app.lang = if index == 1 { Lang::En } else { Lang::Ru };
            app.render();
        })
    });
    let servers = Rc::new(VecModel::<ui::ServerRow>::default());
    let facts = Rc::new(VecModel::<ui::Fact>::default());
    window.set_servers(servers.clone().into());
    window.set_facts(facts.clone().into());
    window.on_toggle_language(|| {
        with_app(|app| {
            app.lang = app.lang.toggled();
            app.render();
        })
    });
    window.window().on_close_requested(|| {
        with_app(|app| app.command("hide"));
        slint::CloseRequestResponse::KeepWindowShown
    });

    let host = tray_host::watch(|event| post(Event::Host(event)));
    let tray_ok = host && tray.show().is_ok();
    let link = Link::start(
        |state| post(Event::State(Box::new(state))),
        |end| post(Event::End(end)),
    );
    APP.with_borrow_mut(|app| {
        *app = Some(App {
            window,
            tray,
            link,
            lang,
            state: None,
            servers,
            facts,
            tray_ok,
            shown: false,
            ended: false,
        })
    });
    with_app(App::render);

    #[cfg(target_os = "macos")]
    {
        extern "C" fn reopen() {
            post(Event::Reopen);
        }
        macos::install(reopen);
    }

    slint::run_event_loop_until_quit()?;
    APP.with_borrow_mut(|app| app.take());
    Ok(())
}

#[cfg(target_os = "macos")]
mod macos {
    unsafe extern "C" {
        fn crown_register_reopen(show: extern "C" fn());
    }
    /// Повторное открытие из Dock или Launch Services возвращает окно.
    pub fn install(show: extern "C" fn()) {
        // SAFETY: обработчик статический, с тем же C ABI с обеих сторон.
        unsafe { crown_register_reopen(show) }
    }
}
