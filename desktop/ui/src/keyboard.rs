//! Guest-only regression using the same Slint platform as the screenshot tests.
use super::*;
use crate::catalog::Inbox;
use crate::ui::PagesBridge;
use serde_json::json;
use slint::Model;
use slint::platform::{Key, WindowEvent};
use std::cell::Cell;
use std::time::Duration;

// Advance Slint's timer clock without waiting on the VM scheduler.
struct TimedWindow(Offscreen, Rc<Cell<u64>>);

impl Platform for TimedWindow {
    fn create_window_adapter(&self) -> Result<Rc<dyn WindowAdapter>, slint::PlatformError> {
        self.0.create_window_adapter()
    }

    fn duration_since_start(&self) -> Duration {
        Duration::from_millis(self.1.get())
    }
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn page_shortcuts() {
    exercise_shortcuts(true);
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn no_subscription_shortcut_without_sources() {
    exercise_shortcuts(false);
}

fn exercise_shortcuts(has_sources: bool) {
    let screen = MinimalSoftwareWindow::new(RepaintBufferType::NewBuffer);
    let clock = Rc::new(Cell::new(1));
    let platform = TimedWindow(Offscreen(screen.clone()), clock.clone());
    slint::platform::set_platform(Box::new(platform)).unwrap();
    let panel = Panel::new(CrownWindow::new().unwrap());
    let ui = &panel.window;
    let (send, commands) = std::sync::mpsc::channel();
    ui.on_command(move |s| send.send(s.to_string()).unwrap());
    ui.set_has_stream(true);
    ui.set_sources_label("Subscriptions".into());
    ui.show().unwrap();
    ui.set_window_shown(true);
    screen.set_size(PhysicalSize::new(W, H));

    let mut buffer = vec![Rgb8Pixel::new(0, 0, 0); (W * H) as usize];
    let mut render = || {
        slint::platform::update_timers_and_animations();
        screen.request_redraw();
        screen.draw_if_needed(|r| {
            r.render(&mut buffer, W as usize);
        });
    };
    let paint = |s: &State| {
        panel.paint(&Paint {
            live: Some(s),
            lang: Lang::En,
            tray_ok: true,
            own_group: false,
            ended: false,
            onboarding: &Onboarding::default(),
        })
    };
    let press = |text: slint::SharedString| {
        ui.window()
            .dispatch_event(WindowEvent::KeyPressed { text: text.clone() });
        ui.window()
            .dispatch_event(WindowEvent::KeyReleased { text });
    };
    let ctrl = |k: &str| {
        ui.window().dispatch_event(WindowEvent::KeyPressed {
            text: Key::Control.into(),
        });
        press(k.into());
        ui.window().dispatch_event(WindowEvent::KeyReleased {
            text: Key::Control.into(),
        });
    };
    let check = |action: &str| {
        assert_eq!(
            commands.try_recv().as_deref(),
            Ok(action),
            "expected {action}"
        );
        assert!(commands.try_recv().is_err(), "unexpected extra command");
    };
    let enter = |tabs: usize| {
        for _ in 0..tabs {
            press(Key::Tab.into());
        }
        press(Key::Return.into());
    };
    let activate = |tabs: usize, action: &str| {
        enter(tabs);
        check(action);
    };

    let mut state = state(Phase::Ready, 1);
    state.scope = Scope::Manual;
    // A selected personal server keeps the rail free of a subscription plan.
    // The browser may still have saved subscriptions, independently of selection.
    let id = "0000000000000001";
    state.servers[0].id = id.into();
    paint(&state);
    let batch = if has_sources {
        json!({"state":"ready","total":3,"skipped":0,"updated":0,"failed":0,"start":"0000000000000002"})
    } else {
        json!({"state":"empty","total":0,"skipped":0,"updated":0,"failed":0})
    };
    let pages = json!({
        "cards":{"revision":"1","has_sources":has_sources,"browse":true,"refresh":true,
                 "edit":true,"prepare":true,"batch":batch},
        "sections":[{"kind":"own","members":[id]}]
    });
    crate::parity_pages::update(ui, Some(&pages), Some(&state), false);
    let bridge = ui.global::<PagesBridge>();
    assert_eq!(bridge.get_card_revision().as_str(), "1");
    assert_eq!(bridge.get_card_sources(), has_sources);
    assert_eq!(
        bridge.get_batch_total().as_str(),
        if has_sources { "3" } else { "0" }
    );
    assert!(!bridge.get_batch_running());
    assert_eq!(bridge.get_rows().row_count(), 2);
    assert!(ui.get_has_stream() && !ui.get_switch_method().is_empty());
    assert!(ui.get_plan_name().is_empty() && ui.get_s().can_add);
    render();
    ctrl("2");
    render();
    assert_eq!(ui.get_page(), 1);
    // Six rail controls precede the first enabled action in the browser.
    if !has_sources {
        enter(7);
        render();
        assert_eq!(ui.get_page(), 3, "Add must take the missing button's place");
        assert!(
            commands.try_recv().is_err(),
            "unexpected command without subscriptions"
        );
        return;
    }
    activate(7, "sources");
    let source = |position: u64| {
        let mut inbox = Inbox::default();
        inbox.source = Some(serde_json::from_value(json!({
            "id":position,"position":position,"count":3,"action":"refresh","host":"provider.example"
        })).unwrap());
        inbox.source_panel(Lang::En)
    };
    ui.set_source(source(1));
    render();
    ctrl("2");
    check("closesources");
    ui.set_source(Default::default());
    render();
    activate(7, "sources");
    ui.set_source(source(1));
    render();
    // Keep repeated Enter on the same action until reaching an endpoint.
    activate(8, "nextsource");
    ui.set_source(source(2));
    render();
    activate(0, "nextsource");
    ui.set_source(source(3));
    render();
    ctrl("q");
    check("quit");
    activate(8, "prevsource");
    ui.set_source(source(2));
    render();
    activate(0, "prevsource");
    ui.set_source(source(1));
    render();
    ctrl("q");
    check("quit");
    activate(9, "refreshsource");
    ctrl("2");
    check("closesources");
    ui.set_source(Default::default());
    render();
    ctrl("q");
    check("quit");

    // A provider confirmation owns the keyboard even if a page is constructed beneath it.
    state.pending = "provider.example".into();
    ui.set_question("1".into());
    paint(&state);
    render();
    ui.set_page(2);
    render();
    ctrl("1");
    assert_eq!(ui.get_page(), 2);
    press(Key::Return.into());
    check("cancel");
    state.pending.clear();
    ui.set_question("0".into());
    paint(&state);
    ctrl("5");
    assert_eq!(ui.get_page(), 3);
    ui.set_adding(true);
    render();
    press("a".into());
    assert_eq!(ui.get_draft().as_str(), "a");
    press(Key::Escape.into());
    render();
    assert!(!ui.get_adding());

    // A direct history request must skip the overview refresh. Losing the
    // entry while reading returns focus to Support instead of a hidden tile.
    crate::telemetry_page::install(ui);
    let telemetry = ui.global::<crate::ui::TelemetryBridge>();
    let update = |mode: &str, count: i32| {
        crate::telemetry_page::update(ui, Some(&json!({"mode":mode,"count":count})));
    };
    update("unavailable", 0);
    assert!(!telemetry.get_history_available());
    update("farewell", 0);
    assert!(telemetry.get_history_available());
    update("off", 1);
    assert!(telemetry.get_history_available());
    ctrl("3");
    render();
    assert_eq!(ui.get_page(), 2);
    // Six rail controls, the settings tab strip, then Connection.
    for _ in 0..8 {
        press(Key::Tab.into());
    }
    press(Key::DownArrow.into());
    press(Key::DownArrow.into());
    render();
    assert_eq!(bridge.get_settings_tab(), 2);
    // Advanced, Repair, Telemetry, Administrator changes.
    activate(4, "telemetryhistory");
    render();
    assert_eq!(ui.get_page(), 6);
    assert!(telemetry.get_reading());
    // Enter closes direct history through Back and returns to the original tile.
    press(Key::Return.into());
    render();
    assert_eq!(ui.get_page(), 2);
    assert!(!telemetry.get_reading());
    assert!(commands.try_recv().is_err());
    clock.set(clock.get() + 451);
    render();
    activate(0, "telemetryhistory");
    render();
    assert_eq!(ui.get_page(), 6);
    assert!(telemetry.get_reading());
    update("off", 0);
    render();
    assert!(!telemetry.get_history_available());
    press(Key::Escape.into());
    render();
    assert_eq!(ui.get_page(), 2);
    assert!(!telemetry.get_reading());
    press(Key::UpArrow.into());
    assert_eq!(bridge.get_settings_tab(), 1);
    ctrl("q");
    check("quit");
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn tun_sources() {
    let cards = json!({"batch":{"state":"ready","start":"1111111111111111","total":1,"skipped":0,"updated":0,"failed":0},"prepare":true,"has_sources":true,"revision":"3","browse":true,"refresh":true,"edit":true});
    exercise_tun_header(Phase::Ready, cards, HeaderAction::Sources);
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn tun_no_sources() {
    let cards = json!({"batch":{"state":"empty","total":0,"skipped":0,"updated":0,"failed":0},"prepare":true,"has_sources":false,"revision":"3","browse":true,"refresh":true,"edit":true});
    exercise_tun_header(Phase::Ready, cards, HeaderAction::Add);
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn tun_batch_cancel_only() {
    let cards = json!({"batch":{"state":"running","cancel":"2222222222222222","total":1,"skipped":0,"updated":0,"failed":0},"has_sources":true,"revision":"3","browse":false,"refresh":false,"edit":false});
    exercise_tun_header(Phase::Importing, cards, HeaderAction::Cancel);
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn tun_unavailable_read_only() {
    let cards = json!({"batch":{"state":"unavailable","total":0,"skipped":0,"updated":0,"failed":0},"prepare":true,"has_sources":true,"revision":"3","browse":false,"refresh":false,"edit":true});
    exercise_tun_header(Phase::Ready, cards, HeaderAction::Inspect);
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn tun_import_read_only() {
    let cards = json!({"batch":{"state":"busy","total":1,"skipped":0,"updated":0,"failed":0},"has_sources":true,"revision":"3","browse":false,"refresh":false,"edit":false});
    exercise_tun_header(Phase::Importing, cards, HeaderAction::Inspect);
}

#[derive(PartialEq)]
enum HeaderAction {
    Sources,
    Add,
    Cancel,
    Inspect,
}

// Reuse synthetic owner card projections. A selected personal server has no
// plan on the rail, even when the owner authorizes subscription inspection.
fn exercise_tun_header(phase: Phase, cards: serde_json::Value, expected: HeaderAction) {
    let screen = MinimalSoftwareWindow::new(RepaintBufferType::NewBuffer);
    slint::platform::set_platform(Box::new(Offscreen(screen.clone()))).unwrap();
    let panel = Panel::new(CrownWindow::new().unwrap());
    let ui = &panel.window;
    let (send, commands) = std::sync::mpsc::channel();
    ui.on_command(move |s| send.send(s.to_string()).unwrap());
    ui.set_has_stream(true);
    ui.set_sources_label("Subscriptions".into());
    ui.show().unwrap();
    ui.set_window_shown(true);
    screen.set_size(PhysicalSize::new(W, H));

    let mut buffer = vec![Rgb8Pixel::new(0, 0, 0); (W * H) as usize];
    let mut render = || {
        slint::platform::update_timers_and_animations();
        screen.request_redraw();
        screen.draw_if_needed(|r| {
            r.render(&mut buffer, W as usize);
        });
    };
    let paint = |s: &State| {
        panel.paint(&Paint {
            live: Some(s),
            lang: Lang::En,
            tray_ok: true,
            own_group: false,
            ended: false,
            onboarding: &Onboarding::default(),
        })
    };
    let press = |text: slint::SharedString| {
        ui.window()
            .dispatch_event(WindowEvent::KeyPressed { text: text.clone() });
        ui.window()
            .dispatch_event(WindowEvent::KeyReleased { text });
    };
    let ctrl = |k: &str| {
        ui.window().dispatch_event(WindowEvent::KeyPressed {
            text: Key::Control.into(),
        });
        press(k.into());
        ui.window().dispatch_event(WindowEvent::KeyReleased {
            text: Key::Control.into(),
        });
    };

    crate::parity_pages::install(ui);
    let id = "0000000000000001";
    let mut snapshot = state(phase, 1);
    snapshot.scope = Scope::Tun;
    snapshot.port = 2080;
    snapshot.revision = 3;
    snapshot.server = "Local".into();
    snapshot.servers[0].name = snapshot.server.clone();
    snapshot.servers[0].id = id.into();
    paint(&snapshot);
    let pages = json!({
        "cards":cards,
        "protection":{"tun":true},
        "sections":[{"kind":"own","members":[id]}]
    });
    let controls = crate::client::ConnectionControls::from_pages(Some(&pages));
    ui.set_method_locked(ui.get_tun() || controls.locked);
    let details = crate::client::HomeDetails::from_pages(Some(&pages), Lang::En);
    ui.set_plan_name(details.name.into());
    crate::parity_pages::update(ui, Some(&pages), Some(&snapshot), false);
    let bridge = ui.global::<PagesBridge>();
    let busy = phase == Phase::Importing;
    let allowed = matches!(expected, HeaderAction::Sources | HeaderAction::Add);
    assert!(controls.locked && ui.get_method_locked() && ui.get_tun());
    assert!(ui.get_has_stream() && ui.get_plan_name().is_empty());
    assert!(ui.get_switch_method().is_empty() && ui.get_switch_action().is_empty());
    assert_eq!(ui.get_sources_label().as_str(), "Subscriptions");
    assert_eq!(ui.get_busy(), busy);
    assert_eq!(ui.get_s().can_add, !busy);
    assert_eq!(bridge.get_rows().row_count(), 2);
    assert_eq!(bridge.get_card_revision().as_str(), "3");
    assert_eq!(bridge.get_card_sources(), expected != HeaderAction::Add);
    assert_eq!(bridge.get_card_browse(), allowed);
    assert_eq!(bridge.get_card_refresh(), allowed);
    assert_eq!(bridge.get_batch_running(), expected == HeaderAction::Cancel);
    assert_eq!(
        bridge.get_batch_total().as_str(),
        cards["batch"]["total"].to_string()
    );
    assert_eq!(
        bridge.get_batch_start().as_str(),
        cards["batch"]["start"].as_str().unwrap_or_default()
    );
    assert_eq!(
        bridge.get_batch_cancel().as_str(),
        cards["batch"]["cancel"].as_str().unwrap_or_default()
    );
    render();
    ctrl("2");
    render();
    assert_eq!(ui.get_page(), 1);
    assert!(ui.get_source().title.is_empty());
    let empty = std::sync::mpsc::TryRecvError::Empty;
    assert_eq!(commands.try_recv(), Err(empty));
    // Six rail controls precede the first enabled action on Servers.
    for _ in 0..7 {
        press(Key::Tab.into());
    }
    press(Key::Return.into());
    render();
    let result = commands.try_recv();
    match expected {
        HeaderAction::Sources | HeaderAction::Inspect => {
            assert_eq!(
                result.as_deref(),
                Ok("sources"),
                "TUN header after Return, page {}",
                ui.get_page()
            );
        }
        HeaderAction::Add => {
            assert_eq!(result, Err(empty));
            assert_eq!(ui.get_page(), 3);
        }
        HeaderAction::Cancel => {
            // Both header actions are disabled. The only permitted command
            // here is the owner's exact cancel ticket, captured locally.
            let request = result.unwrap();
            let ticket: serde_json::Value =
                serde_json::from_str(request.strip_prefix("pages:").unwrap()).unwrap();
            assert_eq!(
                ticket,
                json!({"card":{"action":"cancel_all","id":"2222222222222222","revision":"3"}})
            );
        }
    }
    if expected != HeaderAction::Add {
        assert_eq!(ui.get_page(), 1);
    }
    assert_eq!(commands.try_recv(), Err(empty));
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn subscription_confirmation_foreground() {
    let screen = MinimalSoftwareWindow::new(RepaintBufferType::NewBuffer);
    let clock = Rc::new(Cell::new(1));
    let platform = TimedWindow(Offscreen(screen.clone()), clock.clone());
    slint::platform::set_platform(Box::new(platform)).unwrap();
    let panel = Panel::new(CrownWindow::new().unwrap());
    let ui = &panel.window;
    let (send, commands) = std::sync::mpsc::channel();
    ui.on_command(move |s| send.send(s.to_string()).unwrap());
    ui.set_has_stream(true);
    ui.show().unwrap();
    ui.set_window_shown(true);
    ui.set_window_focused(true);
    screen.set_size(PhysicalSize::new(W, H));

    let mut buffer = vec![Rgb8Pixel::new(0, 0, 0); (W * H) as usize];
    let mut advance = |millis: u64| {
        clock.set(clock.get() + millis);
        slint::platform::update_timers_and_animations();
        screen.request_redraw();
        screen.draw_if_needed(|r| {
            r.render(&mut buffer, W as usize);
        });
    };
    let press = |text: slint::SharedString| {
        ui.window()
            .dispatch_event(WindowEvent::KeyPressed { text: text.clone() });
        ui.window()
            .dispatch_event(WindowEvent::KeyReleased { text });
    };
    let answer = |expected: &str| {
        press(Key::Return.into());
        assert_eq!(commands.try_recv().as_deref(), Ok(expected));
        assert_eq!(commands.try_recv(), Err(std::sync::mpsc::TryRecvError::Empty));
    };

    let mut pending = state(Phase::Empty, 0);
    pending.pending = "provider.example".into();
    ui.set_question("1".into());
    panel.paint(&Paint {
        live: Some(&pending),
        lang: Lang::En,
        tray_ok: true,
        own_group: false,
        ended: false,
        onboarding: &Onboarding::default(),
    });
    advance(1);
    advance(850);
    press(Key::Tab.into());
    advance(1);
    answer("confirm");

    // Keep the synthetic question in place, as when reopening the same
    // pending link. No owner consumes the answers collected above.
    for lose_focus in [false, true] {
        if lose_focus {
            ui.set_window_focused(false);
        } else {
            ui.set_window_shown(false);
        }
        advance(1);
        advance(1000);
        if lose_focus {
            ui.set_window_focused(true);
        } else {
            ui.set_window_shown(true);
        }
        advance(1);
        answer("cancel");
        advance(790);
        press(Key::Tab.into());
        advance(1);
        answer("cancel");
        advance(60);
        press(Key::Tab.into());
        advance(1);
        answer("confirm");
    }

    // Native focus loss and return may occur before Slint repaints.
    ui.set_window_focused(false);
    ui.invoke_reset_answer();
    ui.set_window_focused(true);
    ui.invoke_reset_answer();
    advance(1);
    answer("cancel");
    advance(850);
    press(Key::Tab.into());
    advance(1);
    answer("confirm");

    // A new question can have exactly the same public host as the last one.
    ui.set_question("2".into());
    advance(1);
    advance(790);
    press(Key::Tab.into());
    advance(1);
    answer("cancel");
    advance(60);
    press(Key::Tab.into());
    advance(1);
    answer("confirm");

    // The owner can remove the prompt while the 450 ms answer guard
    // is still active. The newly exposed Paste tile must not receive a
    // stray second click. Only the command recorder is connected here.
    ui.set_answer_ready(false);
    ui.set_question("0".into());
    pending.pending.clear();
    panel.paint(&Paint {
        live: Some(&pending),
        lang: Lang::En,
        tray_ok: true,
        own_group: false,
        ended: false,
        onboarding: &Onboarding::default(),
    });
    let click_paste = || {
        let position = slint::LogicalPosition::new(360., 135.);
        let button = slint::platform::PointerEventButton::Left;
        ui.window()
            .dispatch_event(WindowEvent::PointerMoved { position });
        ui.window()
            .dispatch_event(WindowEvent::PointerPressed { position, button });
        ui.window()
            .dispatch_event(WindowEvent::PointerReleased { position, button });
    };
    advance(100);
    assert!(ui.get_s().welcome && ui.get_s().can_add);
    click_paste();
    advance(349);
    assert_eq!(commands.try_recv(), Err(std::sync::mpsc::TryRecvError::Empty));

    ui.set_answer_ready(true);
    advance(1);
    click_paste();
    assert_eq!(commands.try_recv().as_deref(), Ok("paste"));
    assert_eq!(commands.try_recv(), Err(std::sync::mpsc::TryRecvError::Empty));

    // A provider link can interrupt either full-window onboarding step.
    // Cancel must answer only the link. Restore the primary action once
    // the same guard used by the owner callback has expired.
    let empty = std::sync::mpsc::TryRecvError::Empty;
    let (finish, actions) = std::sync::mpsc::channel();
    ui.on_onboarding(move |action| finish.send(action.to_string()).unwrap());
    let ready = state(Phase::Ready, 4);
    let mut incoming = state(Phase::Ready, 4);
    incoming.pending = "provider.example".into();
    let mut setup = Onboarding::default();
    setup.observe(&state(Phase::Importing, 0));
    setup.observe(&ready);
    setup.next();
    let paint = |live: &State, setup: &Onboarding| {
        panel.paint(&Paint {
            live: Some(live),
            lang: Lang::En,
            tray_ok: true,
            own_group: false,
            ended: false,
            onboarding: setup,
        });
    };
    for (step, question) in [(2, "3"), (3, "4")] {
        paint(&ready, &setup);
        advance(1);
        assert_eq!(ui.get_step(), step);
        ui.set_question(question.into());
        paint(&incoming, &setup);
        advance(1);
        advance(850);
        answer("cancel");
        assert_eq!(actions.try_recv(), Err(empty));

        ui.set_answer_ready(false);
        ui.set_question("0".into());
        paint(&ready, &setup);
        advance(1);
        press(Key::Tab.into());
        press(Key::Return.into());
        press(" ".into());
        press(Key::Escape.into());
        advance(448);
        assert_eq!(commands.try_recv(), Err(empty));
        assert_eq!(actions.try_recv(), Err(empty));

        ui.set_answer_ready(true);
        advance(1);
        press(Key::Return.into());
        advance(1);
        let action = actions.try_recv().unwrap();
        assert_eq!(action, "next");
        assert_eq!(actions.try_recv(), Err(empty));
        assert_eq!(commands.try_recv(), Err(empty));
        assert_eq!(setup.handle_action(&action), step == 3);
    }
    assert_eq!(setup.step(), crate::view::Step::None);
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn wizard_focus_cycle() {
    let screen = MinimalSoftwareWindow::new(RepaintBufferType::NewBuffer);
    slint::platform::set_platform(Box::new(Offscreen(screen.clone()))).unwrap();
    let ui = crate::ui::QtWizardWindow::new().unwrap();
    let (send, choices) = std::sync::mpsc::channel();
    ui.on_choose(move |choice| send.send(choice.to_string()).unwrap());
    ui.set_busy(true);
    ui.show().unwrap();
    screen.set_size(PhysicalSize::new(680, 680));

    let mut buffer = vec![Rgb8Pixel::new(0, 0, 0); 680 * 680];
    let mut render = || {
        slint::platform::update_timers_and_animations();
        screen.request_redraw();
        screen.draw_if_needed(|r| {
            r.render(&mut buffer, 680);
        });
    };
    let press = |text: slint::SharedString| {
        ui.window()
            .dispatch_event(WindowEvent::KeyPressed { text: text.clone() });
        ui.window()
            .dispatch_event(WindowEvent::KeyReleased { text });
    };
    let tab = |reverse: bool| {
        if reverse {
            ui.window().dispatch_event(WindowEvent::KeyPressed {
                text: Key::Shift.into(),
            });
        }
        press(Key::Tab.into());
        if reverse {
            ui.window().dispatch_event(WindowEvent::KeyReleased {
                text: Key::Shift.into(),
            });
        }
    };

    // Keep the offer installed after each action so the next stop can be
    // observed without a Go owner or any profile writes.
    let picker = &["exit", "select", "prev", "next", "return"][..];
    let naming = &["exit", "name", "edit"][..];
    for (phase, count, order) in [
        ("copy-profile", 0, &["exit", "copy"][..]),
        ("intro", 0, &["exit", "begin"]),
        ("resume", 0, &["exit", "begin", "return"]),
        ("pick", 2, picker),
        ("changed", 2, picker),
        ("pick", 1, &["exit", "select", "return"]),
        ("single", 0, &["exit", "return"]),
        ("limited", 0, &["exit", "return"]),
        ("archive", 0, naming),
        ("invalid", 0, naming),
        ("taken", 0, naming),
        ("busy", 0, &["exit"]),
        ("failed", 0, &["exit"]),
        ("unsupported-method", 0, &["exit"]),
        ("unsupported-route", 0, &["exit"]),
        ("unsupported", 0, &["exit"]),
    ] {
        ui.set_busy(true);
        render();
        press(Key::Escape.into());
        tab(false);
        press(Key::Return.into());
        assert!(choices.try_recv().is_err(), "input while waiting for {phase}");

        ui.set_count(count);
        ui.set_phase(phase.into());
        ui.set_busy(false);
        render();
        for reverse in [false, true] {
            for step in 0..order.len() {
                let index = if reverse && step > 0 {
                    order.len() - step
                } else {
                    step
                };
                let expected = order[index];
                if expected == "edit" {
                    ui.set_stem("".into());
                    press("z".into());
                    assert_eq!(ui.get_stem().as_str(), "z", "{phase} edit field");
                }
                press(Key::Return.into());
                let action = if expected == "edit" { "name" } else { expected };
                assert_eq!(
                    choices.try_recv().as_deref(),
                    Ok(action),
                    "{phase} step {step}, reverse={reverse}"
                );
                assert!(choices.try_recv().is_err());
                tab(reverse);
                render();
            }
        }
        press(Key::Escape.into());
        assert_eq!(choices.try_recv().as_deref(), Ok("exit"), "{phase}");
        assert!(choices.try_recv().is_err());
    }
    ui.hide().unwrap();
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn album_keyboard() {
    let screen = MinimalSoftwareWindow::new(RepaintBufferType::NewBuffer);
    slint::platform::set_platform(Box::new(Offscreen(screen.clone()))).unwrap();
    let ui = CrownWindow::new().unwrap();
    ui.global::<crate::ui::Simple>().set_theme("light".into());
    let game = ui.global::<crate::ui::GameBridge>();
    let (send, actions) = std::sync::mpsc::channel();
    // Never install the browser handler in the test window.
    game.on_input(move |action, index| {
        if action == "article" || action == "open" {
            send.send((action.to_string(), index)).unwrap();
        }
    });
    let (send, commands) = std::sync::mpsc::channel();
    ui.on_command(move |s| send.send(s.to_string()).unwrap());
    ui.set_game_enabled(true);
    ui.show().unwrap();
    ui.set_window_shown(true);
    let render = |w: u32, name: &str| {
        slint::platform::update_timers_and_animations();
        screen.request_redraw();
        let mut buffer = vec![Rgb8Pixel::new(0, 0, 0); (w * H) as usize];
        screen.draw_if_needed(|r| {
            r.render(&mut buffer, w as usize);
        });
        if ["first-", "last-", "restored-"]
            .iter()
            .any(|p| name.starts_with(p))
        {
            // The empty synthetic tiles have no artwork. Both long horizontal
            // strokes of the focus ring must be visible, even after relayout.
            let edges: Vec<_> = buffer
                .chunks_exact(w as usize)
                .enumerate()
                .filter(|(_, row)| {
                    row.iter()
                        .filter(|p| p.r > 150 && p.g < 70 && p.b < 115)
                        .count()
                        > 100
                })
                .map(|(y, _)| y)
                .collect();
            assert!(edges.len() >= 2, "missing outline {name} {edges:?}");
            assert!(edges.last().unwrap() - edges[0] >= 86, "clipped {name}");
        }
        if !name.is_empty()
            && let Some(dir) = std::env::var_os("CROWN_UI_SHOTS")
        {
            let rgb: Vec<u8> = buffer.iter().flat_map(|p| [p.r, p.g, p.b]).collect();
            let dest = std::path::PathBuf::from(dir).join(format!("{name}.png"));
            std::fs::write(dest, png(w, H, &rgb)).unwrap();
        }
    };
    let press = |text: slint::SharedString| {
        ui.window()
            .dispatch_event(WindowEvent::KeyPressed { text: text.clone() });
        ui.window()
            .dispatch_event(WindowEvent::KeyReleased { text });
        slint::platform::update_timers_and_animations();
    };
    let reverse = || {
        ui.window().dispatch_event(WindowEvent::KeyPressed {
            text: Key::Shift.into(),
        });
        press(Key::Tab.into());
        ui.window().dispatch_event(WindowEvent::KeyReleased {
            text: Key::Shift.into(),
        });
    };
    let article = |index| {
        press(Key::Return.into());
        assert_eq!(actions.try_recv(), Ok(("article".to_string(), index)));
        assert!(actions.try_recv().is_err());
        game.set_article(format!("Place {} · Test\nhttps://example.invalid/", index + 1).into());
    };
    let titles = (1..=122)
        .map(|i| format!("Place {i}").into())
        .collect::<Vec<_>>();
    game.set_countries(Rc::new(slint::VecModel::from(vec!["Test".into(); 122])).into());
    game.set_titles(Rc::new(slint::VecModel::from(titles)).into());
    for (w, lang) in [(680, "ru"), (980, "en")] {
        screen.set_size(PhysicalSize::new(w, H));
        game.set_album_russian(lang == "ru");
        game.set_visited(0);
        game.set_panel(1);
        render(w, "");
        press(Key::Tab.into());
        reverse();
        press(Key::Return.into());
        assert_eq!(game.get_panel(), 0, "empty album");
        render(w, "");

        game.set_visited(122);
        game.set_panel(1);
        render(w, "");
        reverse();
        render(w, &format!("last-{lang}"));
        article(121);
        render(w, &format!("cancel-{lang}"));
        press(Key::Return.into());
        render(w, &format!("restored-{lang}"));
        assert_eq!(game.get_panel(), 1);
        assert!(game.get_article().is_empty());
        article(121);
        render(w, "");
        reverse();
        press(Key::Escape.into());
        render(w, "");
        assert_eq!(game.get_panel(), 1);
        assert!(game.get_article().is_empty());

        article(121);
        render(w, "");
        let position = slint::LogicalPosition::new(6., 6.);
        let button = slint::platform::PointerEventButton::Left;
        ui.window()
            .dispatch_event(WindowEvent::PointerMoved { position });
        ui.window()
            .dispatch_event(WindowEvent::PointerPressed { position, button });
        ui.window()
            .dispatch_event(WindowEvent::PointerReleased { position, button });
        render(w, "");
        assert_eq!(game.get_panel(), 1);
        assert!(game.get_article().is_empty());

        press(Key::Tab.into()); // Back to game
        press(Key::Tab.into()); // First place
        render(w, &format!("first-{lang}"));
        article(0);
        render(w, "");
        press(Key::Tab.into());
        render(w, &format!("open-{lang}"));
        press(Key::Return.into());
        assert_eq!(actions.try_recv(), Ok(("open".to_string(), 0)));
        assert_eq!(game.get_panel(), 0);
        assert!(actions.try_recv().is_err());
        assert!(commands.try_recv().is_err());
        game.set_article(Default::default());
        render(w, "");
    }
    ui.hide().unwrap();
}

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn manual_link_keyboard() {
    let screen = MinimalSoftwareWindow::new(RepaintBufferType::NewBuffer);
    slint::platform::set_platform(Box::new(Offscreen(screen.clone()))).unwrap();
    let panel = Panel::new(CrownWindow::new().unwrap());
    let ui = &panel.window;
    let (send, commands) = std::sync::mpsc::channel();
    ui.on_command(move |s| send.send(s.to_string()).unwrap());
    let (send, imports) = std::sync::mpsc::channel();
    ui.on_submit(move |s| send.send(s.to_string()).unwrap());
    let weak = ui.as_weak();
    ui.on_dismiss_invalid_import(move || weak.unwrap().set_invalid_import(false));
    ui.on_cancel_input(crate::import_input::cancel);
    ui.set_has_stream(true);
    ui.show().unwrap();
    ui.set_window_shown(true);
    let mut buffer = vec![Rgb8Pixel::new(0, 0, 0); (W * H) as usize];
    let mut render = |width: u32, shot: &str| {
        slint::platform::update_timers_and_animations();
        screen.request_redraw();
        screen.draw_if_needed(|r| {
            r.render(&mut buffer, width as usize);
        });
        if !shot.is_empty()
            && let Some(dir) = std::env::var_os("CROWN_UI_SHOTS")
        {
            let rgb: Vec<u8> = buffer[..(width * H) as usize]
                .iter()
                .flat_map(|p| [p.r, p.g, p.b])
                .collect();
            let dest = std::path::PathBuf::from(dir).join(format!("{shot}.png"));
            std::fs::write(dest, png(width, H, &rgb)).unwrap();
        }
    };
    let press = |text: slint::SharedString| {
        ui.window()
            .dispatch_event(WindowEvent::KeyPressed { text: text.clone() });
        ui.window()
            .dispatch_event(WindowEvent::KeyReleased { text });
        slint::platform::update_timers_and_animations();
    };
    let modified = |key: slint::SharedString, text: slint::SharedString| {
        ui.window()
            .dispatch_event(WindowEvent::KeyPressed { text: key.clone() });
        press(text);
        ui.window()
            .dispatch_event(WindowEvent::KeyReleased { text: key });
    };
    let outside = |drag: bool| {
        let position = slint::LogicalPosition::new(30., 32.);
        let button = slint::platform::PointerEventButton::Left;
        ui.window()
            .dispatch_event(WindowEvent::PointerMoved { position });
        ui.window()
            .dispatch_event(WindowEvent::PointerPressed { position, button });
        if drag {
            ui.window().dispatch_event(WindowEvent::PointerMoved {
                position: slint::LogicalPosition::new(46., 32.),
            });
            ui.window()
                .dispatch_event(WindowEvent::PointerMoved { position });
        }
        ui.window()
            .dispatch_event(WindowEvent::PointerReleased { position, button });
    };

    for (width, lang) in [(680, Lang::Ru), (681, Lang::En), (980, Lang::En)] {
        screen.set_size(PhysicalSize::new(width, H));
        panel.paint(&Paint {
            live: Some(&state(Phase::Ready, 1)),
            lang,
            tray_ok: true,
            own_group: false,
            ended: false,
            onboarding: &Onboarding::default(),
        });
        ui.set_page(3);
        ui.set_adding(true);
        render(width, "");
        // Neither whitespace nor an oversized command can be sent by Return
        // or reached through the reverse Tab cycle. Keep the draft editable.
        for draft in [
            " \u{2003} ".to_owned(),
            "x".repeat(crate::protocol::MAX_LINE_BYTES),
        ] {
            ui.set_draft(draft.as_str().into());
            let shot = match (draft.len(), width) {
                (crate::protocol::MAX_LINE_BYTES, 680) => "limit-ru",
                (crate::protocol::MAX_LINE_BYTES, 980) => "limit-en",
                _ => "",
            };
            render(width, shot);
            press(Key::Return.into());
            assert!(imports.try_recv().is_err());
            assert_eq!(ui.get_draft().as_str(), draft);
            modified(Key::Shift.into(), Key::Tab.into());
            press(Key::Return.into());
            render(width, "");
            assert!(!ui.get_adding());
            assert!(imports.try_recv().is_err());
            press(Key::Return.into());
            render(width, "");
            assert!(ui.get_adding());
        }
        // Empty field skips Add. A full cycle in either direction returns to typing.
        for _ in 0..2 {
            press(Key::Tab.into());
        }
        press("a".into());
        for _ in 0..3 {
            modified(Key::Shift.into(), Key::Tab.into());
        }
        press("b".into());
        for n in ["1", "2", "3", "4", "5"] {
            modified(Key::Control.into(), n.into());
            assert_eq!(ui.get_page(), 3);
            assert!(ui.get_adding());
            assert_eq!(ui.get_draft().as_str(), "ab");
        }
        modified(Key::Shift.into(), Key::Tab.into());
        press(Key::Return.into());
        assert_eq!(imports.try_recv().as_deref(), Ok("ab"));
        press(Key::Escape.into());
        render(width, "");
        assert!(!ui.get_adding());
        assert!(ui.get_draft().is_empty());
        ui.set_invalid_import(true);
        render(width, "");
        press(Key::Tab.into());
        ui.set_invalid_import(false);
        render(width, "");
        press(Key::Return.into()); // retry from the same tile after an error
        render(width, "");
        assert!(ui.get_adding());
        press("c".into());
        press(Key::Return.into());
        assert_eq!(imports.try_recv().as_deref(), Ok("c"));
        press(Key::Tab.into());
        press(Key::Return.into());
        render(width, "");
        assert!(!ui.get_adding());
        assert!(ui.get_draft().is_empty());
        assert!(imports.try_recv().is_err());
        assert!(commands.try_recv().is_err());

        // A pending file read consumes one Escape. Once idle, Escape goes back.
        crate::import_input::drop_file(ui, std::path::Path::new("unused"));
        assert!(!ui.get_notice().is_empty());
        press(Key::Escape.into());
        assert_eq!(ui.get_page(), 3);
        assert!(ui.get_notice().is_empty());
        assert!(imports.try_recv().is_err());

        // From the manual tile visit File, then move back past the
        // manual tile to QR and Paste. Retry each source after a failure.
        for (command, back_tabs) in [("openfile", 0), ("scanqr", 2), ("paste", 1)] {
            if back_tabs == 0 {
                press(Key::Tab.into());
            } else {
                for _ in 0..back_tabs {
                    modified(Key::Shift.into(), Key::Tab.into());
                }
            }
            for dismiss in [Key::Return, Key::Escape] {
                press(Key::Return.into());
                assert_eq!(commands.try_recv().as_deref(), Ok(command));
                ui.set_invalid_import(true);
                render(width, "");
                press(Key::Tab.into());
                press(dismiss.into());
                render(width, "");
                assert!(!ui.get_invalid_import());
                assert!(!ui.get_adding());
                assert!(commands.try_recv().is_err());
                assert!(imports.try_recv().is_err());
            }
        }
        press(Key::Escape.into());
        render(width, "");
        assert_eq!(ui.get_page(), 0);
        ui.set_page(3);
        render(width, "");
    }
    // A drag that returns to the press point is not a click. A second
    // click on the same spot must not navigate to the underlying page.
    std::thread::sleep(std::time::Duration::from_millis(500));
    render(W, "");
    ui.set_adding(true);
    render(W, "");
    press("d".into());
    outside(true);
    render(W, "");
    assert!(ui.get_adding());
    assert_eq!(ui.get_draft().as_str(), "d");
    outside(false);
    render(W, "");
    assert!(!ui.get_adding());
    outside(false);
    render(W, "");
    assert_eq!(ui.get_page(), 3);
    assert!(ui.get_draft().is_empty());
    assert!(commands.try_recv().is_err());
    assert!(imports.try_recv().is_err());
    std::thread::sleep(std::time::Duration::from_millis(500));
    render(W, "");
    outside(false);
    render(W, "");
    assert_eq!(ui.get_page(), 0);
    ui.hide().unwrap();
}
