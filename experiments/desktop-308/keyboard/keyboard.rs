//! Guest-only regression using the same Slint platform as the screenshot tests.
use super::*;
use crate::ui::SourcePanel;
use slint::platform::{Key, WindowEvent};

#[test]
#[ignore = "run in an isolated desktop VM, one process per test"]
fn page_shortcuts() {
    let screen = MinimalSoftwareWindow::new(RepaintBufferType::NewBuffer);
    slint::platform::set_platform(Box::new(Offscreen(screen.clone()))).unwrap();
    let panel = Panel::new(CrownWindow::new().unwrap());
    let ui = &panel.window;
    let (send, commands) = std::sync::mpsc::channel();
    ui.on_command(move |s| send.send(s.to_string()).unwrap());
    ui.set_has_stream(true);
    ui.set_sources_label("Subscriptions".into());
    ui.show().unwrap();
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
    let activate = |tabs: usize, action: &str| {
        for _ in 0..tabs {
            press(Key::Tab.into());
        }
        press(Key::Return.into());
        check(action);
    };

    let mut state = state(Phase::Ready, 1);
    state.scope = Scope::Manual;
    paint(&state);
    render();
    ctrl("2");
    render();
    assert_eq!(ui.get_page(), 1);
    activate(5, "sources");
    let source = SourcePanel {
        title: "Subscriptions".into(),
        button: "Refresh".into(),
        can_refresh: true,
        next: "Next".into(),
        ..Default::default()
    };
    ui.set_source(source.clone());
    render();
    ctrl("2");
    check("closesources");
    ui.set_source(Default::default());
    render();
    activate(5, "sources");
    ui.set_source(source.clone());
    render();
    // Keep repeated Enter on the same action until reaching an endpoint.
    activate(6, "nextsource");
    let middle = SourcePanel {
        prev: "Previous".into(),
        prev_to_first: true,
        next_to_last: true,
        ..source.clone()
    };
    ui.set_source(middle.clone());
    render();
    activate(0, "nextsource");
    ui.set_source(SourcePanel {
        prev: "Previous".into(),
        next: Default::default(),
        ..source.clone()
    });
    render();
    ctrl("q");
    check("quit");
    activate(6, "prevsource");
    ui.set_source(middle);
    render();
    activate(0, "prevsource");
    ui.set_source(source);
    render();
    ctrl("q");
    check("quit");
    activate(7, "refreshsource");
    ctrl("2");
    check("closesources");
    ui.set_source(Default::default());
    render();
    ctrl("q");
    check("quit");

    // A provider confirmation owns the keyboard even if a page is constructed beneath it.
    state.pending = "provider.example".into();
    paint(&state);
    render();
    ui.set_page(2);
    render();
    ctrl("1");
    assert_eq!(ui.get_page(), 2);
    press(Key::Return.into());
    check("cancel");
    state.pending.clear();
    paint(&state);
    ui.set_page(0);
    ui.set_adding(true);
    render();
    press("a".into());
    assert_eq!(ui.get_draft().as_str(), "a");
    press(Key::Escape.into());
    render();
    assert!(!ui.get_adding());
    ctrl("q");
    check("quit");
}
