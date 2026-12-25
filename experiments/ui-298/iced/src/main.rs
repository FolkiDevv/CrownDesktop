#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]
use crown_model::{Action as A, BRAND, COUNT, Page, Snapshot, flag, script, trace};
use crown_tray::{Tray, events, send};
use iced::{
    Color, Element,
    Length::Fill,
    Subscription, Task, Theme, keyboard,
    widget::{button, column, container, row, scrollable, space, text, text_input},
    window,
};
struct Ui {
    data: Snapshot,
    tray: Option<Tray>,
    window: Option<window::Id>,
}
#[derive(Clone, Debug)]
enum Msg {
    Do(A),
    Opened,
    Edit(String),
    Tab(bool),
}

fn main() -> iced::Result {
    iced::daemon(
        || {
            (
                Ui {
                    data: Snapshot::launch(send),
                    tray: None,
                    window: None,
                },
                Task::done(Msg::Do(A::Init)),
            )
        },
        update,
        view,
    )
    .title("Crown · Iced")
    .theme(|s: &Ui, _| {
        if s.data.dark {
            Theme::Dark
        } else {
            Theme::Light
        }
    })
    .subscription(|_| {
        Subscription::batch([
            Subscription::run(events).map(Msg::Do),
            window::close_requests().map(|_| Msg::Do(A::Hide)),
            keyboard::listen().filter_map(|ev| match ev {
                keyboard::Event::KeyPressed {
                    key: keyboard::Key::Named(keyboard::key::Named::Escape),
                    ..
                } => Some(Msg::Do(A::Home)),
                keyboard::Event::KeyPressed {
                    key: keyboard::Key::Named(keyboard::key::Named::Tab),
                    modifiers,
                    ..
                } => Some(Msg::Tab(modifiers.shift())),
                _ => None,
            }),
        ])
    })
    .run()
}
fn update(ui: &mut Ui, msg: Msg) -> Task<Msg> {
    let s = &mut ui.data;
    let a = match msg {
        Msg::Edit(t) => {
            s.draft = t;
            return Task::none();
        }
        Msg::Tab(back) => {
            return if back {
                iced::widget::operation::focus_previous()
            } else {
                iced::widget::operation::focus_next()
            };
        }
        Msg::Opened => {
            trace("window-open");
            return Task::none();
        }
        Msg::Do(a) => a,
    };
    if a == A::Init {
        if s.tray {
            match Tray::new(s) {
                Ok(t) => ui.tray = Some(t),
                Err(e) => {
                    trace(&format!("tray unavailable {e}"));
                    s.hidden = false;
                    s.tray = false;
                }
            }
        }
        #[cfg(target_os = "macos")]
        {
            extern "C" fn reopen() {
                send(A::Show);
            }
            crown_reopen::install(reopen);
        }
        script(send);
    }
    if a == A::Quit || a == A::Hide && !s.tray {
        return iced::exit();
    }
    s.apply(a, send);
    if a == A::TrayLost {
        ui.tray = None;
    }
    if let Some(t) = &ui.tray {
        t.sync(s)
    }
    match (s.hidden, ui.window) {
        (true, Some(id)) => {
            ui.window = None;
            window::close(id)
        }
        (false, None) => {
            let (id, task) = window::open(window::Settings {
                size: iced::Size::new(if flag("--narrow") { 630. } else { 980. }, 650.),
                position: window::Position::Centered,
                exit_on_close_request: false,
                ..Default::default()
            });
            ui.window = Some(id);
            task.map(|_| Msg::Opened)
        }
        (false, Some(_)) if a == A::Add => iced::widget::operation::focus("draft"),
        (false, Some(id)) if a == A::Show => window::gain_focus(id),
        _ => Task::none(),
    }
}
fn color(v: u32) -> Color {
    Color::from_rgb8((v >> 16) as u8, (v >> 8) as u8, v as u8)
}
fn view(ui: &Ui, _: window::Id) -> Element<'_, Msg> {
    let s = &ui.data;
    let [base, card, fg, sub, pink] = s.colors().map(color);
    let brand = color(BRAND);
    let btn = move |label: &'static str, action: A| {
        button(text(label).size(15))
            .padding([10, 14])
            .style(move |_, status| {
                let active = matches!(
                    (s.page, action),
                    (Page::Home, A::Home) | (Page::Servers, A::List) | (Page::Add, A::Add)
                );
                let bg = if action == A::Toggle {
                    brand
                } else if active || status == button::Status::Hovered {
                    pink
                } else {
                    card
                };
                button::Style {
                    background: Some(bg.into()),
                    text_color: if action == A::Toggle {
                        Color::WHITE
                    } else {
                        fg
                    },
                    border: iced::border::rounded(9),
                    ..Default::default()
                }
            })
            .on_press(Msg::Do(action))
    };
    let side = column![
        text("Crown").size(23),
        btn(s.home(), A::Home).width(Fill),
        btn(s.servers(), A::List).width(Fill),
        btn(s.add(), A::Add).width(Fill),
        space().height(Fill),
        btn("RU / EN", A::Language),
        btn(s.tr("Тема", "Theme"), A::Theme),
        btn(s.tr("Выход", "Quit"), A::Quit)
    ]
    .width(if flag("--narrow") { 152 } else { 195 })
    .padding(14)
    .spacing(10);
    let tile = move |caption: &'static str, value: String, action: A| {
        button(column![text(caption).size(14).color(sub), text(value).size(17)].spacing(6))
            .width(Fill)
            .padding(16)
            .style(move |_, state| button::Style {
                background: Some(
                    if state == button::Status::Hovered {
                        pink
                    } else {
                        card
                    }
                    .into(),
                ),
                text_color: fg,
                border: iced::border::rounded(10),
                ..Default::default()
            })
            .on_press(Msg::Do(action))
    };
    let page: Element<'_, Msg> = match s.page {
        Page::Home => column![
            row![
                text(s.heading()).size(26).width(Fill),
                btn(s.cta(), A::Toggle)
            ]
            .align_y(iced::Center),
            text(s.info()).size(15).color(sub),
            space().height(8),
            text(s.tr("Настройки подключения", "Connection settings")),
            tile(s.tr("Сервер", "Server"), s.selected(), A::List),
            tile(
                s.tr("Способ подключения", "Connection method"),
                s.method().into(),
                A::Method
            ),
            tile(
                s.tr("Что идёт через VPN", "Traffic through VPN"),
                s.mode_name().into(),
                A::Mode
            ),
            space().height(6),
            text(s.tr("Быстрый доступ", "Quick access")),
            row![
                btn(s.tr("Ошибка", "Error"), A::Error),
                btn(s.tr("Потеря связи", "Lose service"), A::Lost),
                btn(s.tr("Восстановить", "Restore"), A::Restore)
            ]
            .spacing(8)
        ]
        .spacing(12)
        .into(),
        Page::Servers => column![
            text(format!("{}  ·  {}", s.servers(), COUNT)).size(24),
            scrollable(column((0..COUNT).map(|i| {
                button(text(s.name(i)))
                    .width(Fill)
                    .padding(10)
                    .style(button::text)
                    .on_press(Msg::Do(A::Server(i)))
                    .into()
            })))
        ]
        .spacing(10)
        .into(),
        Page::Add => column![
            text(s.add()).size(24),
            text(s.tr("Имя тестового сервера", "Test server name")),
            text_input("…", &s.draft)
                .id("draft")
                .on_input(Msg::Edit)
                .on_submit(Msg::Do(A::Confirm))
                .padding(12),
            row![
                btn(s.tr("Отменить", "Cancel"), A::Home),
                btn(s.tr("Сохранить", "Save"), A::Confirm)
            ]
            .spacing(10)
        ]
        .spacing(14)
        .into(),
    };
    let content: Element<'_, Msg> = if s.page == Page::Add {
        container(container(page).padding(24).max_width(560))
            .center_x(Fill)
            .into()
    } else {
        row![
            container(side)
                .height(Fill)
                .style(move |_| container::Style {
                    background: Some(card.into()),
                    ..Default::default()
                }),
            container(page).padding(24).width(Fill).height(Fill)
        ]
        .into()
    };
    container(content)
        .width(Fill)
        .height(Fill)
        .style(move |_| container::Style {
            background: Some(base.into()),
            text_color: Some(fg),
            ..Default::default()
        })
        .into()
}
