#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]
use crown_model::{Action as A, BRAND, COUNT, Page, Snapshot, flag, script, trace};
use crown_tray::{Tray, events, send};
use gpui::{
    App, Bounds, Context, ElementInputHandler, EntityInputHandler, FocusHandle, KeyDownEvent,
    Pixels, Point, Role, UTF16Selection, Window, WindowBounds, WindowHandle, WindowOptions, canvas,
    div, prelude::*, px, rgb, size, uniform_list,
};
use std::{cell::RefCell, ops::Range, rc::Rc};
struct Ui {
    data: Rc<RefCell<Snapshot>>,
    focus: FocusHandle,
    input: FocusHandle,
    marked: Option<Range<usize>>,
}

// Minimal single-line IME probe. Selections use UTF-16 offsets supplied by the platform.
impl Ui {
    fn units(&self) -> Vec<u16> {
        self.data.borrow().draft.encode_utf16().collect()
    }
    fn replace(
        &mut self,
        range: Option<Range<usize>>,
        text: &str,
        mark: bool,
        cx: &mut Context<Self>,
    ) {
        let mut u = self.units();
        let r = range.or(self.marked.take()).unwrap_or(u.len()..u.len());
        if r.start > r.end || r.end > u.len() {
            return;
        }
        let start = r.start;
        u.splice(r, text.encode_utf16());
        if let Ok(value) = String::from_utf16(&u) {
            self.data.borrow_mut().draft = value;
            self.marked = mark.then_some(start..start + text.encode_utf16().count());
            cx.notify();
        }
    }
}
impl EntityInputHandler for Ui {
    fn text_for_range(
        &mut self,
        r: Range<usize>,
        _: &mut Option<Range<usize>>,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<String> {
        String::from_utf16(self.units().get(r)?).ok()
    }
    fn selected_text_range(
        &mut self,
        _: bool,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<UTF16Selection> {
        let end = self.units().len();
        Some(UTF16Selection {
            range: end..end,
            reversed: false,
        })
    }
    fn marked_text_range(&self, _: &mut Window, _: &mut Context<Self>) -> Option<Range<usize>> {
        self.marked.clone()
    }
    fn unmark_text(&mut self, _: &mut Window, cx: &mut Context<Self>) {
        self.marked = None;
        cx.notify()
    }
    fn replace_text_in_range(
        &mut self,
        r: Option<Range<usize>>,
        s: &str,
        _: &mut Window,
        cx: &mut Context<Self>,
    ) {
        self.replace(r, s, false, cx)
    }
    fn replace_and_mark_text_in_range(
        &mut self,
        r: Option<Range<usize>>,
        s: &str,
        _: Option<Range<usize>>,
        _: &mut Window,
        cx: &mut Context<Self>,
    ) {
        self.replace(r, s, true, cx)
    }
    fn bounds_for_range(
        &mut self,
        _: Range<usize>,
        b: Bounds<Pixels>,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<Bounds<Pixels>> {
        Some(b)
    }
    fn character_index_for_point(
        &mut self,
        _: Point<Pixels>,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<usize> {
        Some(self.units().len())
    }
}

impl Render for Ui {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let s = self.data.borrow();
        let [base, card, fg, sub, pink] = s.colors();
        let btn = |id: &'static str, label: &'static str, a: A| {
            let active = matches!(
                (s.page, a),
                (Page::Home, A::Home) | (Page::Servers, A::List) | (Page::Add, A::Add)
            );
            div()
                .id(id)
                .role(Role::Button)
                .aria_label(label)
                .focusable()
                .tab_stop(true)
                .cursor_pointer()
                .rounded_lg()
                .px(px(14.))
                .py(px(10.))
                .text_size(px(15.))
                .bg(rgb(if a == A::Toggle {
                    BRAND
                } else if active {
                    pink
                } else {
                    card
                }))
                .text_color(rgb(if a == A::Toggle { 0xffffff } else { fg }))
                .hover(move |d| d.bg(rgb(pink)).text_color(rgb(fg)))
                .focus(|d| d.border_1().border_color(rgb(BRAND)))
                .on_click(move |_, _, _| send(a))
                .child(label)
        };
        let tile = |id: &'static str, label: &'static str, value: String, a: A| {
            div()
                .id(id)
                .role(Role::Button)
                .aria_label(format!("{label} {value}"))
                .focusable()
                .tab_stop(true)
                .flex()
                .flex_col()
                .gap_1()
                .cursor_pointer()
                .rounded_lg()
                .p_4()
                .bg(rgb(card))
                .hover(move |d| d.bg(rgb(pink)))
                .focus(|d| d.border_1().border_color(rgb(BRAND)))
                .child(div().text_size(px(14.)).text_color(rgb(sub)).child(label))
                .child(div().text_size(px(17.)).child(value))
                .on_click(move |_, _, _| send(a))
        };
        let rail = div()
            .flex()
            .flex_col()
            .flex_shrink_0()
            .bg(rgb(card))
            .w(px(if flag("--narrow") { 152. } else { 195. }))
            .p(px(14.))
            .gap(px(10.))
            .child(div().text_size(px(23.)).child("Crown"))
            .child(btn("home", s.home(), A::Home))
            .child(btn("list", s.servers(), A::List))
            .child(btn("add", s.add(), A::Add))
            .child(div().flex_1())
            .child(btn("lang", "RU / EN", A::Language))
            .child(btn("theme", s.tr("Тема", "Theme"), A::Theme))
            .child(btn("quit", s.tr("Выход", "Quit"), A::Quit));
        let body = div().flex().flex_1().min_w_0().flex_col().gap_3().p_6();
        let body = match s.page {
            Page::Home => body
                .child(
                    div()
                        .flex()
                        .items_center()
                        .justify_between()
                        .child(
                            div()
                                .id("status")
                                .role(Role::Heading)
                                .aria_label(s.heading())
                                .text_size(px(26.))
                                .child(s.heading()),
                        )
                        .child(btn("cta", s.cta(), A::Toggle)),
                )
                .child(
                    div()
                        .text_size(px(15.))
                        .text_color(rgb(sub))
                        .w_full()
                        .child(s.info()),
                )
                .child(
                    div()
                        .mt_2()
                        .child(s.tr("Настройки подключения", "Connection settings")),
                )
                .child(tile(
                    "servers",
                    s.tr("Сервер", "Server"),
                    s.selected(),
                    A::List,
                ))
                .child(tile(
                    "tun",
                    s.tr("Способ подключения", "Connection method"),
                    s.method().into(),
                    A::Method,
                ))
                .child(tile(
                    "mode",
                    s.tr("Что идёт через VPN", "Traffic through VPN"),
                    s.mode_name().into(),
                    A::Mode,
                ))
                .child(div().mt_2().child(s.tr("Быстрый доступ", "Quick access")))
                .child(
                    div()
                        .flex()
                        .gap_2()
                        .child(btn("error", s.tr("Ошибка", "Error"), A::Error))
                        .child(btn("lost", s.tr("Потеря связи", "Lose service"), A::Lost))
                        .child(btn("restore", s.tr("Восстановить", "Restore"), A::Restore)),
                ),
            Page::Servers => body
                .child(
                    div()
                        .text_size(px(24.))
                        .child(format!("{}  ·  {}", s.servers(), COUNT)),
                )
                .child(
                    uniform_list(
                        "servers",
                        COUNT,
                        cx.processor(|this, range: Range<usize>, _, _| {
                            range
                                .map(|i| {
                                    div()
                                        .id(i)
                                        .role(Role::Button)
                                        .tab_stop(true)
                                        .focusable()
                                        .cursor_pointer()
                                        .h(px(42.))
                                        .p_2()
                                        .child(this.data.borrow().name(i))
                                        .on_click(move |_, _, _| send(A::Server(i)))
                                })
                                .collect()
                        }),
                    )
                    .flex_1(),
                ),
            Page::Add => {
                let entity = cx.entity();
                let focus = self.input.clone();
                body.max_w(px(560.))
                    .child(div().text_size(px(24.)).child(s.add()))
                    .child(s.tr("Имя тестового сервера", "Test server name"))
                    .child(
                        div()
                            .id("edit")
                            .track_focus(&self.input)
                            .tab_stop(true)
                            .role(Role::TextInput)
                            .aria_label(s.tr("Сервер", "Server"))
                            .aria_value(s.draft.clone())
                            .bg(rgb(card))
                            .p_3()
                            .relative()
                            .focus(|d| d.border_1().border_color(rgb(BRAND)))
                            .child(format!("{}│", s.draft))
                            .child(
                                canvas(
                                    |_, _, _| (),
                                    move |bounds, _, w, cx| {
                                        w.handle_input(
                                            &focus,
                                            ElementInputHandler::new(bounds, entity),
                                            cx,
                                        )
                                    },
                                )
                                .absolute()
                                .size_full(),
                            ),
                    )
                    .child(
                        div()
                            .flex()
                            .gap_2()
                            .child(btn("cancel", s.tr("Отменить", "Cancel"), A::Home))
                            .child(btn("save", s.tr("Сохранить", "Save"), A::Confirm)),
                    )
            }
        };
        div()
            .id("root")
            .track_focus(&self.focus)
            .role(if s.page == Page::Add {
                Role::Dialog
            } else {
                Role::Application
            })
            .when(s.page == Page::Add, |root| root.aria_label(s.add()))
            .size_full()
            .flex()
            .bg(rgb(base))
            .text_color(rgb(fg))
            .on_key_down(cx.listener(
                |this, k: &KeyDownEvent, w, cx| match k.keystroke.key.as_str() {
                    "tab" if k.keystroke.modifiers.shift => w.focus_prev(cx),
                    "tab" => w.focus_next(cx),
                    "escape" => send(A::Home),
                    "backspace" if this.input.is_focused(w) => {
                        this.data.borrow_mut().draft.pop();
                        cx.notify()
                    }
                    "enter" if this.input.is_focused(w) => send(A::Confirm),
                    _ => {}
                },
            ))
            .when(s.page != Page::Add, |root| root.child(rail))
            .when(s.page == Page::Add, |root| root.justify_center())
            .child(body)
    }
}
fn main() {
    let app = gpui_platform::application().with_quit_mode(gpui::QuitMode::Explicit);
    #[cfg(target_os = "macos")]
    app.on_reopen(|_| send(A::Show));
    app.run(|cx: &mut App| {
        cx.spawn(async move |cx| {
            let mut s = Snapshot::launch(send);
            let mut tray = if s.tray {
                Tray::new(&s)
                    .map_err(|e| trace(&format!("tray unavailable {e}")))
                    .ok()
            } else {
                None
            };
            if tray.is_none() {
                s.hidden = false;
                s.tray = false;
            }
            let data = Rc::new(RefCell::new(s));
            let mut win: Option<WindowHandle<Ui>> = None;
            let events = events();
            send(A::Init);
            script(send);
            while let Ok(a) = events.recv().await {
                if a == A::Quit || a == A::Hide && !data.borrow().tray {
                    cx.update(|c| c.quit());
                    break;
                }
                data.borrow_mut().apply(a, send);
                if a == A::TrayLost {
                    tray = None;
                }
                if let Some(t) = &tray {
                    t.sync(&data.borrow())
                }
                if data.borrow().hidden {
                    if let Some(w) = win.take() {
                        let _ = w.update(cx, |_, w, _| w.remove_window());
                    }
                } else if let Some(w) = win {
                    let _ = w.update(cx, |ui, w, cx| {
                        if a == A::Show {
                            w.activate_window()
                        }
                        if a == A::Add {
                            ui.marked = None;
                            w.focus(&ui.input, cx)
                        }
                        if (a == A::Home || a == A::Confirm) && ui.data.borrow().page != Page::Add {
                            w.focus(&ui.focus, cx)
                        }
                        cx.notify();
                    });
                } else {
                    let state = data.clone();
                    let bounds = cx.update(|cx| {
                        Bounds::centered(
                            None,
                            size(px(if flag("--narrow") { 630. } else { 980. }), px(650.)),
                            cx,
                        )
                    });
                    let opening = cx
                        .open_window(
                            WindowOptions {
                                window_bounds: Some(WindowBounds::Windowed(bounds)),
                                ..Default::default()
                            },
                            move |w, cx| {
                                w.set_window_title("Crown · GPUI");
                                w.on_window_should_close(cx, |_, _| {
                                    send(A::Hide);
                                    false
                                });
                                let focus = cx.focus_handle();
                                w.focus(&focus, cx);
                                cx.new(|cx| Ui {
                                    data: state,
                                    focus,
                                    input: cx.focus_handle(),
                                    marked: None,
                                })
                            },
                        )
                        .await;
                    match opening {
                        Ok(handle) => {
                            win = Some(handle);
                            cx.update(|c| c.activate(true));
                            trace("window-open")
                        }
                        Err(e) => {
                            trace(&format!("open failed {e:#}"));
                            cx.update(|c| c.quit());
                            break;
                        }
                    }
                }
            }
        })
        .detach()
    })
}
