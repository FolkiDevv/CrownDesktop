#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]
//! CrownUI: окно и Трей Crown. Состояние приходит от Go через stdin, команды уходят в stdout.
//! Сеть, учётные данные и хранилище здесь не используются.
mod activation;
mod catalog;
mod client;
#[cfg(windows)]
mod clipboard_platform;
mod crash_exit;
mod game;
mod import_input;
mod link;
mod locale;
mod motion;
mod panel;
mod parity_pages;
#[cfg(any(windows, test))]
mod private_clipboard;
mod protocol;
mod qt_return;
mod qt_wizard;
#[cfg(test)]
mod shots;
mod startup_settings;
mod telemetry_page;
mod tray_actions;
mod tray_host;
mod ui;
mod view;
#[cfg(target_os = "macos")]
mod visible_area;
mod welcome;
#[cfg(any(test, target_os = "windows"))]
mod work_area;

use link::{End, Link, Request};
use panel::{Paint, Panel, sync};
use protocol::{Action, State};
use slint::{ComponentHandle, SharedString, VecModel};
use std::cell::RefCell;
use std::rc::Rc;
use std::sync::atomic::{AtomicI32, Ordering};
use tray_host::HostEvent;
use ui::{CrownTray, CrownWindow};
use view::{Cta, Lang};

/// Код выхода: 0 при EOF, 2 при нарушении протокола, 3 если Go перестал читать.
static EXIT: AtomicI32 = AtomicI32::new(0);

enum Event {
    State(Box<State>, catalog::Update, Box<catalog::Inbox>),
    Game(serde_json::Value),
    Activate,
    Command(String),
    End(End),
    DismissWelcome,
    PresentAddition,
    Host(HostEvent),
    #[cfg_attr(not(target_os = "macos"), allow(dead_code))]
    Reopen,
}

struct App {
    panel: Panel,
    tray: CrownTray,
    link: Link,
    parameters: Rc<parity_pages::parameters::Parameters>,
    removal: Rc<parity_pages::removal::Removal>,
    lang: Lang,
    system_lang: Lang,
    clipboard: Option<arboard::Clipboard>,
    welcome: welcome::Opportunity,
    state: Option<State>,
    inbox: catalog::Inbox,
    tray_servers: Rc<VecModel<ui::TrayServer>>,
    onboarding: view::Onboarding,
    tray_ok: bool,
    shown: bool,
    #[cfg(target_os = "macos")]
    work_area_timer: slint::Timer,
    notice_timer: slint::Timer,
    show_requested: bool,
    pending_import: bool,
    tray_choice: Option<tray_actions::Choice>,
    ended: bool,
}

thread_local! { static APP: RefCell<Option<App>> = const { RefCell::new(None) }; }

fn post(event: Event) {
    // Ошибка значит, что цикл событий уже завершён.
    let _ = slint::invoke_from_event_loop(move || handle(event));
}

// ManualInput uses Slint's built-in Copy and Cut, including its context
// menu. Keep the selected text on the UI thread, outside the Go protocol.
#[cfg(windows)]
fn protect_manual_copy(text: &str) -> bool {
    use slint::winit_030::WinitWindowAccessor;
    use slint::winit_030::winit::raw_window_handle::{HasWindowHandle, RawWindowHandle};

    let Some(window) = APP.with(|slot| {
        let app = slot.try_borrow().ok()?;
        Some(app.as_ref()?.window().clone_strong())
    }) else {
        return true;
    };
    if !window.get_adding() {
        return false;
    }
    let copied = window.window().with_winit_window(|native| {
        let handle = native.window_handle().ok()?;
        let RawWindowHandle::Win32(handle) = handle.as_raw() else {
            return None;
        };
        Some(private_clipboard::copy_private(
            handle.hwnd.get() as _,
            text,
        ))
    });
    if copied != Some(Some(true)) {
        APP.with(|slot| {
            if let Ok(app) = slot.try_borrow()
                && let Some(app) = app.as_ref()
            {
                app.notice(app.lang.tr(
                    "Не удалось скопировать ссылку. Отменить вырезание можно через Ctrl+Z.",
                    "Could not copy the link. Press Ctrl+Z to undo a cut.",
                ));
            }
        });
    }
    true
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
        Event::Command(name) => app.command(&name),
        Event::Activate => {
            if !app.ended && app.shown && app.state.as_ref().is_some_and(|s| s.visible) {
                crate::activation::raise(app.window().window());
            }
        }
        Event::Game(frame) => {
            if !app.ended && app.window().get_has_stream() {
                game::update(app.window(), &frame);
            }
        }
        Event::State(mut state, update, inbox) => {
            // The reader can outlive a broken writer. Never revive its last snapshot.
            if app.ended {
                return;
            }
            let mut inbox = *inbox;
            let was_importing = app
                .state
                .as_ref()
                .is_some_and(|s| s.phase == protocol::Phase::Importing);
            let new_import_error =
                view::opens_invalid_import(app.state.as_ref(), &state, app.pending_import);
            // Only a reference without flags retains the same rows and selection.
            let previous_lang = app.lang;
            let retained_lang = matches!(update, catalog::Update::Reuse).then_some(previous_lang);
            let mut previous = app.state.take();
            let retained = if !matches!(update, catalog::Update::Full) {
                let Some(old) = &mut previous else {
                    return app.end(End::Protocol(protocol::ProtocolError::Json(
                        "missing catalog".into(),
                    )));
                };
                Some(std::mem::take(&mut old.servers))
            } else {
                None
            };
            // In a reference update both vectors are empty for comparison.
            // Moving the retained vector back does not copy any server strings.
            let tick = inbox == app.inbox
                && !matches!(update, catalog::Update::Flags(_))
                && app.shown == (state.visible || !app.tray_ok)
                && previous.is_some_and(|old| panel::counters_only(old, &state));
            if let Some(mut rows) = retained {
                if let catalog::Update::Flags(flags) = update
                    && let Err(e) = flags.apply(&mut rows)
                {
                    return app.end(End::Protocol(e));
                }
                state.servers = rows;
            }
            if let Some(home) = &inbox.home {
                app.lang = match home.language.as_str() {
                    "en" => Lang::En,
                    "ru" => Lang::Ru,
                    _ => app.system_lang,
                };
            }
            // A local language switch can precede the next owner frame.
            let tick = tick && previous_lang == app.lang;
            if new_import_error {
                app.window().set_invalid_import(true);
            }
            if state.phase != protocol::Phase::Importing {
                app.pending_import = false;
            }
            if was_importing && view::saved_only(&state) && state.pending.is_empty() {
                app.window().set_page(1);
            }
            if app.window().get_has_stream() {
                if !tick {
                    app.onboarding.observe_catalog(&state, &mut inbox);
                }
            } else {
                app.onboarding.observe(&state);
            }
            app.inbox = inbox;
            let current = app.state.insert(*state);
            if tick {
                if app.shown {
                    app.panel.paint_counters(current, app.lang);
                }
            } else {
                app.render_catalog(retained_lang);
                app.resume_tray_choice();
                app.observe_welcome();
                app.present_addition();
            }
        }
        Event::End(end) => app.end(end),
        Event::DismissWelcome => app.dismiss_welcome(),
        Event::PresentAddition => app.present_addition(),
        Event::Host(HostEvent::Lost) => {
            app.tray_choice = None;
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
        Event::Reopen => {
            #[cfg(target_os = "macos")]
            if !app.ended && app.shown && app.state.as_ref().is_some_and(|s| s.visible) {
                crate::activation::raise(app.window().window());
                return;
            }
            app.command("show");
        }
    })
}

impl App {
    fn window(&self) -> &CrownWindow {
        &self.panel.window
    }

    /// Общий вход для окна и Трея.
    fn command(&mut self, name: &str) {
        if self.ended {
            // Go no longer reads commands. Only local show and quit still work.
            match name {
                "quit" => {
                    let _ = slint::quit_event_loop();
                }
                "show" => {
                    self.show_if_hidden();
                    self.window().window().set_minimized(false);
                }
                _ => {}
            }
            return;
        }
        if !matches!(name, "confirm" | "cancel") && !name.starts_with("game:") {
            self.dismiss_welcome();
        }
        if matches!(
            name,
            "hide"
                | "quit"
                | "servers"
                | "cta"
                | "closesources"
                | "prevsource"
                | "nextsource"
                | "refreshsource"
                | "cancelrefresh"
        ) {
            self.parameters.dismiss(self.window());
            self.removal.dismiss(self.window());
        }
        if matches!(name, "hide" | "quit" | "servers" | "cta") {
            self.tray_choice = None;
            parity_pages::dismiss_batch(self.window());
            let routes = self.window().global::<ui::RoutingBridge>();
            if routes.get_saved_page() {
                routes.set_confirm(false);
            }
        }
        if let Some(request) = client::request(name) {
            if self.window().get_has_stream() && self.inbox.home.is_some() {
                self.link.send(request);
            }
            return;
        }
        match name {
            "manual" | "system" if self.window().get_method_locked() => {}
            "openfile" if client::can_import(self.window()) => import_input::choose(self.window()),
            "scanqr" if client::can_import(self.window()) => import_input::scan(self.window()),
            "paste" if client::can_import(self.window()) => {
                import_input::cancel();
                match self.clipboard().and_then(|clip| clip.get_text().ok()) {
                    Some(text) if !text.trim().is_empty() => self.submit(&text),
                    _ => self.notice(
                        self.lang
                            .tr("В буфере обмена нет ссылки.", "No link in the clipboard."),
                    ),
                }
            }
            "copyhttp" | "copysocks" | "copyaddress" => {
                let address = self.window().get_settings().address;
                if address.is_empty() {
                    return;
                }
                let prefix = match name {
                    "copyhttp" => "http://",
                    "copysocks" => "socks5://",
                    _ => "",
                };
                let copied = self
                    .clipboard()
                    .is_some_and(|clip| clip.set_text(format!("{prefix}{address}")).is_ok());
                self.notice(if copied {
                    self.lang.tr("Адрес скопирован.", "Address copied.")
                } else {
                    self.lang
                        .tr("Не удалось скопировать адрес.", "Could not copy address.")
                });
            }
            "cta" => match self.panel.screen(&self.paint()).cta {
                cta if !cta.enabled(self.ended, self.window().get_repair().running) => {}
                Cta::Send(action) => self.link.send(Request::Action(action)),
                Cta::OpenImport => {
                    self.onboarding.close();
                    self.window().set_page(3);
                    self.window().set_adding(true);
                    self.render();
                    self.command("show");
                }
                Cta::None => {}
            },
            // «Все серверы…» из Трея.
            "servers" => {
                self.onboarding.close();
                if self.inbox.source.is_some() {
                    self.command("closesources");
                }
                self.window().set_page(1);
                self.render();
                self.command("show");
            }
            other => match Action::parse(other) {
                Some(
                    Action::Hello
                    | Action::Import
                    | Action::Select
                    | Action::Theme
                    | Action::Language
                    | Action::Gamename
                    | Action::Game
                    | Action::Routing
                    | Action::Protection
                    | Action::Startup
                    | Action::Pages,
                )
                | None => {}
                // Без Трея скрытое окно нельзя вернуть: закрытие означает явный выход.
                Some(Action::Hide) if !self.tray_ok => {
                    self.link.send(Request::Action(Action::Quit))
                }
                Some(
                    action @ (Action::Refreshsource
                    | Action::Prevsource
                    | Action::Nextsource
                    | Action::Cancelrefresh
                    | Action::Closesources),
                ) => {
                    if let Some(page) = &self.inbox.source {
                        self.link.send(Request::Answer(action, page.id));
                    }
                }
                Some(action @ (Action::Report | Action::Fixport | Action::Stoprepair)) => {
                    if let Some(r) = &self.inbox.repair {
                        self.link.send(Request::Answer(action, r.id));
                    }
                }
                Some(action @ (Action::Confirm | Action::Cancel)) if self.inbox.question != 0 => {
                    // Ignore a second click even if a fast local response has
                    // already advanced the modal to a new question.
                    if self.window().get_answer_ready() {
                        self.window().set_answer_ready(false);
                        let weak = self.window().as_weak();
                        slint::Timer::single_shot(
                            std::time::Duration::from_millis(450),
                            move || {
                                if let Some(window) = weak.upgrade() {
                                    window.set_answer_ready(true);
                                }
                            },
                        );
                        if self.inbox.welcome.is_some() {
                            self.answer_welcome(action == Action::Confirm)
                        } else {
                            self.link.send(Request::Answer(action, self.inbox.question));
                        }
                    }
                }
                Some(action) => self.link.send(Request::Action(action)),
            },
        }
    }

    /// Выбор сервера уходит в Go. Доступность проверяет Go, здесь только id из снимка.
    fn select(&mut self, id: &str) {
        self.parameters.dismiss(self.window());
        self.removal.dismiss(self.window());
        let known = self
            .state
            .as_ref()
            .is_some_and(|s| s.servers.iter().any(|v| v.id == id && v.selectable));
        if known && !self.ended {
            self.link.send(Request::Select(id.to_owned()));
        }
    }

    fn clipboard(&mut self) -> Option<&mut arboard::Clipboard> {
        if self.clipboard.is_none() {
            self.clipboard = arboard::Clipboard::new().ok();
        }
        self.clipboard.as_mut()
    }

    fn notice(&self, message: &str) {
        let message = SharedString::from(message);
        self.window().set_notice(message.clone());
        let weak = self.window().as_weak();
        // Consecutive commits may produce identical text. Restart the full lifetime.
        self.notice_timer.start(
            slint::TimerMode::SingleShot,
            std::time::Duration::from_secs(4),
            move || {
                if let Some(window) = weak.upgrade()
                    && window.get_notice() == message
                {
                    window.set_notice(SharedString::new());
                }
            },
        );
    }

    fn submit(&mut self, url: &str) {
        self.dismiss_welcome();
        let url = url.trim();
        if url.is_empty()
            || self.ended
            || !self.window().get_s().can_add
            || self.window().get_step() != 0
        {
            return;
        }
        if !protocol::import_fits(url) {
            self.window()
                .set_notice(view::labels(self.lang).too_long.into());
            return;
        }
        self.window().set_notice(SharedString::new());
        self.pending_import = true;
        self.link.send(Request::Import(url.to_owned()));
        self.window().set_adding(false);
        self.window().set_draft(SharedString::new());
    }

    fn present_addition(&mut self) {
        if self.ended
            || self.pending_import
            || !self.shown
            || self.onboarding.step() != view::Step::None
        {
            return;
        }
        let Some(state) = self.state.as_ref() else {
            return;
        };
        let available = self.window().get_can_present_addition();
        if let Some(notice) = self.onboarding.present(state, available) {
            self.notice(&panel::added_notice(notice, self.lang));
        } else if self.onboarding.step() != view::Step::None {
            self.render();
        }
    }

    fn onboarding(&mut self, action: &str) {
        let completed = self.onboarding.handle_action(action);
        if self.onboarding.step() == view::Step::None {
            if completed {
                self.command("onboarded");
            }
            self.window().set_page(match action {
                "routing" => 4,
                "settings" => 2,
                _ => 0,
            });
        }
        self.render();
    }

    fn paint(&self) -> Paint<'_> {
        Paint {
            live: self.state.as_ref().filter(|_| !self.ended),
            own_group: self
                .inbox
                .pages
                .as_ref()
                .is_some_and(|p| p["own_group"] == true),
            lang: self.lang,
            tray_ok: self.tray_ok,
            ended: self.ended,
            onboarding: &self.onboarding,
        }
    }

    fn render(&mut self) {
        self.render_catalog(None);
    }

    fn render_catalog(&mut self, retained_lang: Option<Lang>) {
        let p = self.paint();
        self.window().set_inbox(if self.ended {
            SharedString::new()
        } else {
            self.inbox.label(self.lang).into()
        });
        let repair = self.inbox.repair_panel(self.lang, p.live);
        let running = repair.running;
        self.window().set_repair(repair);
        self.window()
            .set_sources_label(self.lang.tr("Подписки", "Subscriptions").into());
        self.window().set_source(if p.live.is_some() {
            self.inbox.source_panel(self.lang)
        } else {
            Default::default()
        });
        self.panel.paint_catalog(&p, retained_lang);
        let w = self.window();
        let data = p.live.and(self.inbox.home.as_ref());
        let pages = w.global::<ui::PagesBridge>();
        // Keep the applied palette after a broken writer clears the owner snapshot.
        if !self.ended {
            let theme = data.map_or("", |v| v.theme.as_str());
            w.global::<ui::Simple>().set_theme(theme.into());
            pages.set_theme(theme.into());
        }
        pages.set_language(data.map_or("", |v| v.language.as_str()).into());
        w.set_game_enabled(data.is_some());
        if data.is_some_and(|v| v.save_failed) {
            w.set_inbox(
                self.lang
                    .tr(
                        "Не удалось сохранить настройки.",
                        "Could not save settings.",
                    )
                    .into(),
            );
        }
        let controls =
            client::ConnectionControls::from_pages(p.live.and(self.inbox.pages.as_ref()));
        let route = controls.route_card(p.live.map(|s| s.phase), w.get_tun(), self.lang);
        w.set_route_title(route.title.into());
        w.set_route_detail(route.detail.into());
        w.set_route_warning(route.warning);
        w.set_rule_count(controls.rules);
        w.set_rules_paused(controls.paused);
        w.set_method_locked(w.get_tun() || controls.locked);
        w.set_tun_available(controls.tun_available);
        let protection_error = p
            .live
            .and(self.inbox.pages.as_ref())
            .and_then(|v| v.get("protection"))
            .and_then(|v| v.get("error"))
            .and_then(serde_json::Value::as_str);
        w.set_guard_warning(match protection_error {
            Some("blocked") => self.lang.tr("Трафик заблокирован после сбоя VPN. Нажмите «Отменить», чтобы снять блокировку.", "Traffic is blocked after a VPN failure. Choose Cancel to release the block."),
            Some("guard_lost") => self.lang.tr("Защита от утечек перестала работать. Туннель пока подключён.", "The kill switch stopped working. The tunnel is still connected."),
            _ => "",
        }.into());
        let latency = data.map_or(0, |v| v.latency);
        if let Some(state) = p.live {
            let (name, ping) = view::home_server(state, self.lang, latency);
            let mut display = w.get_s();
            if matches!(
                state.phase,
                protocol::Phase::Ready | protocol::Phase::Failed
            ) && !display.welcome
            {
                if state.server.is_empty() {
                    display.cta_label = self.lang.tr("Добавить", "Add").into();
                    w.set_failed(false);
                } else {
                    display.cta_label = self.lang.tr("Подключить", "Connect").into();
                }
                display.heading = self.lang.tr("Отключено", "Disconnected").into();
                display.detail = if controls.kill_switch {
                    self.lang
                        .tr("Блокировка трафика включена", "Kill switch enabled")
                } else {
                    self.lang
                        .tr("Трафик идёт напрямую", "Traffic goes directly")
                }
                .into();
            } else if state.phase == protocol::Phase::Connected && state.error == "path_unconfirmed"
            {
                display.heading = self.lang.tr("Подключено", "Connected").into();
            } else if state.phase == protocol::Phase::Stopping {
                display.cta_label = self.lang.tr("Отключить", "Disconnect").into();
                display.detail = self
                    .lang
                    .tr("Останавливаем подключение", "Stopping the connection")
                    .into();
            } else if state.phase == protocol::Phase::Connecting && !name.is_empty() {
                display.detail = format!("{}: {name}", view::labels(self.lang).server).into();
            }
            if view::invalid_source(&state.error) {
                display.error = SharedString::new();
                w.set_failed(false);
            }
            display.server = name.into();
            w.set_s(display);
            w.set_ping(ping.into());
        }
        let details =
            client::HomeDetails::from_pages(p.live.and(self.inbox.pages.as_ref()), self.lang);
        w.set_plan_name(details.name.into());
        w.set_plan_usage(details.usage.into());
        w.set_plan_left(details.share.unwrap_or(-1.));
        w.set_plan_notice(details.notice.into());
        w.set_local_import(details.local.into());
        w.set_storage_only(details.storage.into());
        w.set_clipboard_question(
            self.inbox
                .welcome
                .as_ref()
                .is_some_and(welcome::Grant::question),
        );
        w.set_question(self.inbox.question.to_string().into());
        let page_data = p.live.and(self.inbox.pages.as_ref());
        w.global::<ui::RoutingBridge>().set_saved_ready(
            p.live
                .is_some_and(|s| s.visible && s.phase == protocol::Phase::Ready),
        );
        parity_pages::update(w, page_data, p.live, retained_lang == Some(self.lang));
        startup_settings::update(w, page_data, self.tray_ok);
        let telemetry = p.live.and(self.inbox.telemetry.as_ref());
        telemetry_page::update(w, telemetry);
        game::telemetry(w, telemetry);
        let v = self.panel.screen(&p);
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
        t.set_picture(tray_icon(p.live));
        t.set_server_title(menu.title.into());
        t.set_server_enabled(menu.enabled && !self.ended);
        t.set_server_hint(menu.hint.into());
        t.set_all_servers(l.all_servers.into());
        t.set_status(v.status.as_str().into());
        t.set_tip(v.tooltip.as_str().into());
        t.set_window_label(v.window_label.as_str().into());
        t.set_window_action(v.window_action.as_str().into());
        t.set_cta_label(v.cta_label.as_str().into());
        t.set_cta_enabled(v.cta.enabled(self.ended, running));
        t.set_quit_label(l.quit.into());
        self.update_tray_actions();
        self.sync_window();
        self.removal.update(
            self.window(),
            self.paint().live,
            self.inbox.source.as_ref(),
            self.inbox.pages.as_ref(),
        );
        self.parameters.update(
            self.window(),
            self.paint().live,
            self.inbox.source.as_ref(),
            self.inbox.pages.as_ref(),
        );
    }

    fn show_if_hidden(&mut self) {
        if self.shown || self.window().show().is_err() {
            return;
        }
        self.shown = true;
        #[cfg(any(target_os = "macos", target_os = "windows"))]
        motion::refresh(self.window());
        #[cfg(target_os = "macos")]
        {
            visible_area::refresh(self.window());
            // AppKit can update the work area without a window event or redraw.
            let weak = self.window().as_weak();
            self.work_area_timer.start(
                slint::TimerMode::Repeated,
                std::time::Duration::from_secs(1),
                move || {
                    if let Some(window) = weak.upgrade() {
                        visible_area::refresh(&window);
                        motion::refresh(&window);
                    }
                },
            );
        }
        // Check the current monitor once per reveal, never on a move,
        // resize, or coordinator update while the window is already visible.
        #[cfg(target_os = "windows")]
        crate::work_area::place(self.window());
    }

    /// Потерю связи показываем даже при доступном Трее и скрытом окне.
    fn sync_window(&mut self) {
        if self.ended || !self.tray_ok || self.state.as_ref().is_some_and(|s| s.visible) {
            self.show_if_hidden();
        } else if self.shown {
            import_input::cancel();
            parity_pages::dismiss_batch(self.window());
            #[cfg(target_os = "macos")]
            self.work_area_timer.stop();
            let _ = self.window().hide();
            self.shown = false;
        }
        // The first state may arrive after an unhosted window was already shown.
        // Request visibility once until the coordinator acknowledges or the tray returns.
        let needs_show = self.shown
            && !self.tray_ok
            && !self.ended
            && self.state.as_ref().is_some_and(|s| !s.visible);
        if needs_show && !self.show_requested {
            self.link.send(Request::Action(Action::Show));
        }
        self.show_requested = needs_show;
        self.window().set_window_shown(self.shown && !self.ended);
    }

    fn end(&mut self, end: End) {
        self.parameters.dismiss(self.window());
        self.removal.dismiss(self.window());
        self.ended = true;
        self.onboarding.close();
        import_input::cancel();
        self.window().set_invalid_import(false);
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
                // Discard grants and pending actions before rebuilding the window and tray.
                self.state = None;
                self.inbox = Default::default();
                self.pending_import = false;
                self.tray_choice = None;
                self.welcome = welcome::Opportunity::Done;
                self.notice_timer.stop();
                let w = self.window();
                parity_pages::dismiss_batch(w);
                w.set_service_loss(view::labels(self.lang).lost.into());
                w.set_notice(SharedString::new());
                w.set_ping(SharedString::new());
                self.render();
                self.window().window().set_minimized(false);
                None
            }
        };
    }
}

fn icon() -> slint::Image {
    slint::Image::load_from_data(include_bytes!("../../../res/crown/Crown.png"), Some("png"))
        .unwrap_or_default()
}

fn tray_icon(live: Option<&State>) -> slint::Image {
    use protocol::{Phase, Scope};
    let bytes: &[u8] = match live {
        Some(s)
            if matches!(
                s.phase,
                Phase::Connected | Phase::Connecting | Phase::Stopping
            ) =>
        {
            match (s.scope, s.error == "path_unconfirmed") {
                (Scope::Tun, false) => include_bytes!("../../../res/crown/tray/Raspberry-32.png"),
                (Scope::Tun, true) => {
                    include_bytes!("../../../res/crown/tray/RaspberryProblem-32.png")
                }
                (Scope::System, false) => include_bytes!("../../../res/crown/tray/Blue-32.png"),
                (Scope::System, true) => {
                    include_bytes!("../../../res/crown/tray/BlueProblem-32.png")
                }
                (_, false) => include_bytes!("../../../res/crown/tray/Green-32.png"),
                (_, true) => include_bytes!("../../../res/crown/tray/GreenProblem-32.png"),
            }
        }
        _ if cfg!(target_os = "macos") => include_bytes!("../../../res/crown/tray/Dark-32.png"),
        _ => include_bytes!("../../../res/crown/tray/White-32.png"),
    };
    slint::Image::load_from_data(bytes, Some("png")).unwrap_or_default()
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
    let lang = locale::initial(&args);
    let result = if args.iter().any(|arg| arg == "--qt-wizard") {
        if args.len() != 2 {
            std::process::exit(2);
        }
        qt_wizard::run(lang)
    } else if args.iter().any(|arg| arg == "--qt-return") {
        if args.len() != 2 {
            std::process::exit(2);
        }
        qt_return::run(lang)
    } else {
        crash_exit::guard(&args, || run(lang))
    };
    if let Err(e) = result {
        eprintln!("CrownUI: {e}");
        std::process::exit(1);
    }
    std::process::exit(EXIT.load(Ordering::Relaxed));
}

fn run(lang: Lang) -> Result<(), slint::PlatformError> {
    #[cfg(windows)]
    clipboard_platform::install()?;
    let welcome = welcome::Opportunity::launch();
    let window = CrownWindow::new()?;
    let tray = CrownTray::new()?;
    let picture = icon();
    window.set_picture(picture.clone());
    tray.set_picture(picture);

    // Module callbacks can also fire while applying a Go event. Queue those
    // callbacks to avoid recursively borrowing APP inside the projection.
    window.on_cancel_input(import_input::cancel);
    window.on_dismiss_invalid_import(|| {
        with_app(|app| {
            app.window().set_invalid_import(false);
            // Dismissing a local dialog does not produce a new owner frame.
            app.render();
        })
    });
    window.on_command(|name| {
        if name.starts_with("game:")
            || name.starts_with("telemetry")
            || name == "leaderboard"
            || name.starts_with("gamename:")
        {
            post(Event::Command(name.to_string()));
        } else {
            with_app(|app| {
                let step = app.onboarding.step();
                if step.dispatch_window(&name, app.inbox.question != 0, |cmd| app.command(cmd)) {
                    // Local acknowledgement only. Keep the current page and
                    // avoid reapplying owner data or opening the clipboard.
                    app.onboarding.close();
                    app.window().set_step(0);
                    app.update_tray_actions();
                }
            });
        }
    });
    let weak = window.as_weak();
    window.on_pause_game(move || {
        if let Some(window) = weak.upgrade() {
            game::pause(&window);
        }
    });
    client::install(&window);
    game::install(&window);
    #[cfg(target_os = "linux")]
    motion::watch(&window);
    parity_pages::install(&window);
    telemetry_page::install(&window);
    tray_actions::install(&tray);
    tray.on_command(|name| with_app(|app| app.command(&name)));
    window.on_submit(|url| with_app(|app| app.submit(&url)));
    window.on_select_server(|id| with_app(|app| app.select(&id)));
    tray.on_select_server(|id| with_app(|app| app.select(&id)));
    window.on_present_addition(|| post(Event::PresentAddition));
    window.on_onboarding(|action| with_app(|app| app.onboarding(&action)));
    window.on_set_language(|index| {
        with_app(|app| {
            app.lang = if index == 1 { Lang::En } else { Lang::Ru };
            app.command(if index == 1 {
                "language:en"
            } else {
                "language:ru"
            });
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
        import_input::cancel();
        with_app(|app| app.command(if app.ended { "quit" } else { "hide" }));
        slint::CloseRequestResponse::KeepWindowShown
    });
    let tray_servers = Rc::new(VecModel::<ui::TrayServer>::default());
    tray.set_servers(tray_servers.clone().into());

    let host = tray_host::watch(|event| post(Event::Host(event)));
    let tray_ok = host && tray.show().is_ok();
    let stream = std::env::args().any(|arg| arg == "--catalog-stream");
    window.set_has_stream(stream);
    let link = Link::start(
        stream,
        |state, update, inbox| post(Event::State(Box::new(state), update, Box::new(inbox))),
        |frame| match frame {
            catalog::Frame::Game(game) => post(Event::Game(game)),
            catalog::Frame::Activate(_) => post(Event::Activate),
        },
        |end| post(Event::End(end)),
    );
    let output = link.clone();
    let parameters =
        parity_pages::parameters::Parameters::install(&window, move |r| output.send(r));
    let output = link.clone();
    let removal = parity_pages::removal::Removal::install(&window, move |r| output.send(r));
    APP.with_borrow_mut(|app| {
        *app = Some(App {
            parameters,
            removal,
            panel: Panel::new(window),
            tray,
            link,
            lang,
            system_lang: lang,
            clipboard: None,
            welcome,
            state: None,
            inbox: Default::default(),
            tray_servers,
            onboarding: view::Onboarding::default(),
            tray_ok,
            shown: false,
            #[cfg(target_os = "macos")]
            work_area_timer: slint::Timer::default(),
            notice_timer: slint::Timer::default(),
            show_requested: false,
            pending_import: false,
            tray_choice: None,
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
