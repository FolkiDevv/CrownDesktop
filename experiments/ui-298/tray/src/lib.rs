//! Native tray bridge shared by Iced and GPUI. Slint has its own tray element.
use crown_model::{Action, Snapshot, icon};
use std::sync::LazyLock;
use tray_icon::{
    Icon, MouseButton, MouseButtonState, TrayIcon, TrayIconBuilder, TrayIconEvent,
    menu::{Menu, MenuEvent, MenuItem, Submenu},
};
static CHANNEL: LazyLock<(
    async_channel::Sender<Action>,
    async_channel::Receiver<Action>,
)> = LazyLock::new(async_channel::unbounded);
pub fn send(action: Action) {
    let _ = CHANNEL.0.try_send(action);
}
pub fn events() -> async_channel::Receiver<Action> {
    CHANNEL.1.clone()
}

pub struct Tray {
    _icon: TrayIcon,
    toggle: MenuItem,
    server: MenuItem,
    choices: Submenu,
    mode: MenuItem,
    show: MenuItem,
    quit: MenuItem,
}
impl Tray {
    pub fn new(s: &Snapshot) -> Result<Self, Box<dyn std::error::Error>> {
        let menu = Menu::new();
        let item = |id: &str| MenuItem::with_id(id, id, true, None);
        let (show, toggle, server, mode, quit) = (
            item("show"),
            item("toggle"),
            item("server"),
            item("mode"),
            item("quit"),
        );
        let choices = Submenu::new(s.servers(), true);
        choices.append_items(&[&server, &mode])?;
        menu.append_items(&[&show, &toggle, &choices, &quit])?;
        MenuEvent::set_event_handler(Some(std::sync::Arc::new(|ev: MenuEvent| {
            if let Some(action) = Action::parse(ev.id.as_ref()) {
                send(action)
            }
        })));
        TrayIconEvent::set_event_handler(Some(|ev| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = ev
            {
                send(Action::Show)
            }
        }));
        let handle = TrayIconBuilder::new()
            .with_tooltip("Crown · UI lab")
            .with_menu(Box::new(menu))
            .with_menu_on_left_click(cfg!(target_os = "macos"))
            .with_icon(Icon::from_rgba(icon(), 32, 32)?)
            .build()?;
        let t = Self {
            _icon: handle,
            choices,
            toggle,
            server,
            mode,
            show,
            quit,
        };
        t.sync(s);
        Ok(t)
    }
    pub fn sync(&self, s: &Snapshot) {
        self.choices.set_text(s.tr("Подключение", "Connection"));
        self.show.set_text(s.tr("Открыть Crown", "Show Crown"));
        self.toggle.set_text(s.cta());
        self.mode
            .set_text(format!("{} · {}", s.tr("Режим", "Mode"), s.mode_name()));
        self.server
            .set_text(format!("{} · {}", s.tr("Следующий", "Next"), s.selected()));
        self.quit.set_text(s.tr("Выйти", "Quit"));
    }
}
