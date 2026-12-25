#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]
//! CrownUI: окно и Трей Crown. Состояние приходит от Go через stdin, команды уходят в stdout.
//! Сеть, учётные данные и хранилище здесь не используются.
mod link;
mod panel;
mod protocol;
#[cfg(test)]
mod shots;
mod tray_host;
mod ui;
mod view;

use link::{End, Link, Request};
use panel::{Paint, Panel, sync};
use protocol::{Action, State};
use slint::{ComponentHandle, Rgba8Pixel, SharedPixelBuffer, SharedString, VecModel};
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
    panel: Panel,
    tray: CrownTray,
    link: Link,
    lang: Lang,
    state: Option<State>,
    tray_servers: Rc<VecModel<ui::TrayServer>>,
    onboarding: view::Onboarding,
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
            app.onboarding.observe(&state);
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
    fn window(&self) -> &CrownWindow {
        &self.panel.window
    }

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
            "cta" => match Panel::screen(&self.paint()).cta {
                Cta::Send(action) => self.link.send(Request::Action(action)),
                Cta::OpenImport => {
                    // Без подписки поле ссылки уже на «Главной», в экране «Добро пожаловать».
                    self.onboarding.close();
                    self.window().set_page(0);
                    self.window().set_adding(true);
                    self.render();
                    self.command("show");
                }
                Cta::None => {}
            },
            // «Все серверы…» из Трея.
            "servers" => {
                self.onboarding.close();
                self.window().set_page(1);
                self.render();
                self.command("show");
            }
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
            self.window()
                .set_notice(view::labels(self.lang).too_long.into());
            return;
        }
        self.window().set_notice(SharedString::new());
        self.link.send(Request::Import(url.to_owned()));
        self.window().set_adding(false);
        self.window().set_draft(SharedString::new());
    }

    fn onboarding(&mut self, action: &str) {
        match action {
            "next" => self.onboarding.next(),
            "back" => self.onboarding.back(),
            _ => self.onboarding.close(),
        }
        if self.onboarding.step() == view::Step::None {
            self.window().set_page(0);
        }
        self.render();
    }

    fn paint(&self) -> Paint<'_> {
        Paint {
            live: self.state.as_ref().filter(|_| !self.ended),
            lang: self.lang,
            tray_ok: self.tray_ok,
            ended: self.ended,
            onboarding: &self.onboarding,
        }
    }

    fn render(&mut self) {
        let p = self.paint();
        self.panel.paint(&p);
        let v = Panel::screen(&p);
        let l = view::labels(self.lang);
        let menu = view::tray_servers(p.live, self.lang);
        sync(
            &self.tray_servers,
            menu.rows
                .into_iter()
                .map(|r| ui::TrayServer {
                    id: r.id.into(),
                    title: r.title.into(),
                    enabled: r.enabled && !self.ended,
                })
                .collect(),
        );
        let t = &self.tray;
        t.set_server_title(menu.title.into());
        t.set_server_enabled(menu.enabled && !self.ended);
        t.set_server_hint(menu.hint.into());
        t.set_all_servers(l.all_servers.into());
        t.set_status(v.status.as_str().into());
        t.set_tip(v.tooltip.as_str().into());
        t.set_window_label(v.window_label.as_str().into());
        t.set_window_action(v.window_action.as_str().into());
        t.set_cta_label(v.cta_label.as_str().into());
        t.set_cta_enabled(v.cta != Cta::None && !self.ended);
        t.set_quit_label(l.quit.into());
        self.sync_window();
    }

    /// Окно видно, если так решил Go, и всегда, если Трея нет.
    fn sync_window(&mut self) {
        let want = match &self.state {
            Some(s) => s.visible || !self.tray_ok,
            None => !self.tray_ok,
        };
        if want && !self.shown {
            if self.window().show().is_ok() {
                self.shown = true;
            }
            // Go считает окно скрытым, но вернуть его без Трея нечем: сообщить о показе.
            if self.state.as_ref().is_some_and(|s| !s.visible) {
                self.link.send(Request::Action(Action::Show));
            }
        } else if !want && self.shown {
            let _ = self.window().hide();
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
                self.window()
                    .set_notice(view::labels(self.lang).lost.into());
                self.render();
                if !self.shown && self.window().show().is_ok() {
                    self.shown = true;
                }
                None
            }
        };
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
    tray.on_select_server(|id| with_app(|app| app.select(&id)));
    window.on_onboarding(|action| with_app(|app| app.onboarding(&action)));
    window.on_set_language(|index| {
        with_app(|app| {
            app.lang = if index == 1 { Lang::En } else { Lang::Ru };
            app.render();
        })
    });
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
    let tray_servers = Rc::new(VecModel::<ui::TrayServer>::default());
    tray.set_servers(tray_servers.clone().into());

    let host = tray_host::watch(|event| post(Event::Host(event)));
    let tray_ok = host && tray.show().is_ok();
    let link = Link::start(
        |state| post(Event::State(Box::new(state))),
        |end| post(Event::End(end)),
    );
    APP.with_borrow_mut(|app| {
        *app = Some(App {
            panel: Panel::new(window),
            tray,
            link,
            lang,
            state: None,
            tray_servers,
            onboarding: view::Onboarding::default(),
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
