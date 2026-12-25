//! Synthetic, offline fixture for the three toolkit probes. No Crown data or sockets.
use std::{env, fs::OpenOptions, io::Write, thread, time::Duration};

pub const COUNT: usize = 1000;
pub const BRAND: u32 = 0xb01f50;
#[derive(Clone, Copy, PartialEq, Debug)]
pub enum Page {
    Home,
    Servers,
    Add,
}
#[derive(Clone, Copy, PartialEq, Debug)]
pub enum Status {
    Off,
    Pending,
    Online,
    Error,
    Lost,
}
#[derive(Clone, Copy, PartialEq, Debug)]
pub enum Action {
    Home,
    List,
    Add,
    Confirm,
    Toggle,
    Connected(u64),
    Error,
    Lost,
    Restore,
    Server(usize),
    Next,
    Method,
    Mode,
    Language,
    Theme,
    Hide,
    TrayLost,
    Show,
    Quit,
    Init,
}
impl Action {
    pub fn parse(name: &str) -> Option<Self> {
        use Action::*;
        Some(match name {
            "home" => Home,
            "list" => List,
            "add" => Add,
            "confirm" => Confirm,
            "toggle" => Toggle,
            "error" => Error,
            "lost" => Lost,
            "restore" => Restore,
            "server" => Next,
            "mode" => Mode,
            "method" => Method,
            "lang" => Language,
            "theme" => Theme,
            "hide" => Hide,
            "show" => Show,
            "quit" => Quit,
            _ => return None,
        })
    }
}
pub fn flag(name: &str) -> bool {
    env::args().any(|a| a == name)
}
pub fn trace(msg: &str) {
    if let Some(path) = env::var_os("CROWN_LAB_LOG")
        && let Ok(mut f) = OpenOptions::new().create(true).append(true).open(path)
    {
        let _ = writeln!(f, "{} {msg}", std::process::id());
    }
}
pub fn script(send: impl Fn(Action) + Send + 'static) {
    let Ok(spec) = env::var("CROWN_LAB_SCRIPT") else {
        return;
    };
    thread::spawn(move || {
        for step in spec.split(',') {
            let (ms, name) = step.split_once(':').expect("delay_ms:action");
            thread::sleep(Duration::from_millis(ms.parse().expect("milliseconds")));
            send(Action::parse(name).expect("known action"));
        }
    });
}
pub struct Snapshot {
    pub page: Page,
    return_to: Page,
    pub status: Status,
    pub server: usize,
    pub mode: usize,
    pub proxy: bool,
    pub en: bool,
    pub dark: bool,
    pub hidden: bool,
    pub tray: bool,
    pub draft: String,
    pub added: Option<String>,
    epoch: u64,
}
// Register before querying, so losing a host while starting cannot strand a hidden UI.
#[cfg(target_os = "linux")]
fn tray_available(send: fn(Action)) -> bool {
    use futures_lite::{StreamExt, future};
    use std::sync::mpsc::{SyncSender, sync_channel};
    const WATCHER: &str = "org.kde.StatusNotifierWatcher";

    async fn watch(ready: SyncSender<()>, send: fn(Action)) -> zbus::Result<()> {
        let bus = zbus::Connection::session().await?;
        let proxy = zbus::Proxy::new(&bus, WATCHER, "/StatusNotifierWatcher", WATCHER).await?;
        let mut owners = proxy.receive_owner_changed().await?;
        let mut hosts = proxy
            .receive_signal("StatusNotifierHostUnregistered")
            .await?;
        if proxy
            .get_property::<bool>("IsStatusNotifierHostRegistered")
            .await?
            && ready.send(()).is_ok()
        {
            // A replacement may not know about our icon. Prefer a visible window.
            future::or(
                async {
                    owners.next().await;
                },
                async {
                    hosts.next().await;
                },
            )
            .await;
            send(Action::TrayLost);
        }
        Ok(())
    }

    let (ready, result) = sync_channel(0);
    thread::spawn(move || {
        let _ = future::block_on(watch(ready, send));
    });
    result.recv_timeout(Duration::from_secs(1)).is_ok()
}
#[cfg(not(target_os = "linux"))]
fn tray_available(_: fn(Action)) -> bool {
    true
}

impl Default for Snapshot {
    fn default() -> Self {
        Self {
            page: Page::Home,
            return_to: Page::Home,
            status: Status::Off,
            server: 0,
            mode: 0,
            proxy: false,
            en: flag("--en"),
            dark: flag("--dark"),
            hidden: false,
            tray: false,
            draft: String::new(),
            added: None,
            epoch: 0,
        }
    }
}
impl Snapshot {
    pub fn launch(send: fn(Action)) -> Self {
        let tray = !flag("--no-tray") && tray_available(send);
        Self {
            hidden: tray && flag("--tray"),
            tray,
            ..Self::default()
        }
    }

    pub fn tr(&self, ru: &'static str, en: &'static str) -> &'static str {
        if self.en { en } else { ru }
    }
    pub fn heading(&self) -> &'static str {
        match self.status {
            Status::Off => self.tr("VPN выключен", "VPN off"),
            Status::Pending => self.tr("Подключение…", "Connecting…"),
            Status::Online => self.tr("Подключено", "Connected"),
            Status::Error => self.tr("Нет ответа", "No response"),
            Status::Lost => self.tr("Нет связи с ядром", "Service unavailable"),
        }
    }
    pub fn cta(&self) -> &'static str {
        match self.status {
            Status::Pending => self.tr("Отменить", "Cancel"),
            Status::Online => self.tr("Отключить", "Disconnect"),
            Status::Lost => self.tr("Восстановить", "Restore"),
            _ => self.tr("Подключить", "Connect"),
        }
    }
    pub fn info(&self) -> &'static str {
        match self.status {
            Status::Error=>self.tr("Сервер не ответил вовремя. Выберите другой сервер или повторите попытку. Если ошибка повторится, проверьте настройки подключения и доступность сети.","The server did not respond in time. Choose another server or try again. If the problem persists, check your connection settings and network."),
            Status::Online=>self.tr("Тестовая сессия · трафик не меняется","Simulated session · traffic unchanged"),
            Status::Pending=>self.tr("Ожидаем подтверждения","Waiting for confirmation"),
            Status::Lost=>self.tr("Состояние подключения неизвестно","Connection status unknown"),
            _=>self.tr("Нажмите кнопку, чтобы подключиться","Press Connect to start"),
        }
    }
    pub fn method(&self) -> &'static str {
        if self.proxy {
            self.tr("Системный прокси", "System proxy")
        } else {
            self.tr("Весь компьютер (TUN)", "Entire computer (TUN)")
        }
    }
    pub fn mode_name(&self) -> &'static str {
        [
            self.tr("Авто", "Auto"),
            self.tr("Умный", "Smart"),
            self.tr("Белые списки", "Allowlist"),
        ][self.mode]
    }
    pub fn name(&self, i: usize) -> String {
        let cities = if self.en {
            ["Amsterdam", "Helsinki", "Frankfurt", "Paris", "Vienna"]
        } else {
            ["Амстердам", "Хельсинки", "Франкфурт", "Париж", "Вена"]
        };
        format!(
            "{} {:04}     ·     {} ms",
            cities[i % cities.len()],
            i + 1,
            19 + (i * 31 + 52) % 136
        )
    }
    pub fn selected(&self) -> String {
        self.added.clone().unwrap_or_else(|| self.name(self.server))
    }
    pub fn home(&self) -> &'static str {
        self.tr("Главная", "Home")
    }
    pub fn servers(&self) -> &'static str {
        self.tr("Серверы", "Servers")
    }
    pub fn add(&self) -> &'static str {
        self.tr("+  Добавить", "+  Add")
    }
    pub fn colors(&self) -> [u32; 5] {
        if self.dark {
            [0x19191f, 0x282830, 0xf5eff6, 0xc0bbcd, 0x50253b]
        } else {
            [0xf6f6fb, 0xffffff, 0x161b33, 0x5d637c, 0xfae5ee]
        }
    }
    // A fake backend acknowledgement arrives later. A stale success cannot undo cancellation or loss.
    pub fn apply(&mut self, a: Action, send: impl FnOnce(Action) + Send + 'static) {
        use Action::*;
        match a {
            Toggle if self.status == Status::Lost => self.status = Status::Off,
            Toggle if matches!(self.status, Status::Pending | Status::Online) => {
                self.status = Status::Off
            }
            Toggle => {
                self.epoch += 1;
                let id = self.epoch;
                self.status = Status::Pending;
                thread::spawn(move || {
                    thread::sleep(Duration::from_millis(850));
                    send(Connected(id))
                });
            }
            Connected(id) if self.epoch == id && self.status == Status::Pending => {
                self.status = Status::Online
            }
            Error => self.status = Status::Error,
            Lost => self.status = Status::Lost,
            Restore => self.status = Status::Off,
            Server(i) if self.page != Page::Add && i < COUNT => {
                self.server = i;
                self.added = None;
                self.page = Page::Home;
            }
            Next => {
                self.server = (self.server + 1) % COUNT;
                self.added = None;
            }
            Method => self.proxy = !self.proxy,
            Mode => self.mode = (self.mode + 1) % 3,
            Language => self.en = !self.en,
            Theme => self.dark = !self.dark,
            Add if self.page != Page::Add => {
                self.return_to = self.page;
                self.draft.clear();
                self.page = Page::Add;
            }
            Confirm if self.page == Page::Add && !self.draft.trim().is_empty() => {
                self.added = Some(self.draft.trim().to_owned());
                self.page = Page::Home;
            }
            Home if self.page == Page::Add => {
                self.page = self.return_to;
                self.draft.clear();
            }
            List | Server(_) if self.page == Page::Add => {}
            Home => self.page = Page::Home,
            List => self.page = Page::Servers,
            TrayLost => {
                self.tray = false;
                self.hidden = false;
            }
            Hide if self.tray => self.hidden = true,
            Show => self.hidden = false,
            _ => {}
        }
        trace(&format!(
            "{a:?} {:?} {:?} hidden={} server={} mode={} en={} dark={} chars={}",
            self.page,
            self.status,
            self.hidden,
            self.server,
            self.mode,
            self.en,
            self.dark,
            self.draft.chars().count()
        ));
    }
}
// Same mask in both tray implementations.
pub fn icon() -> Vec<u8> {
    (0i32..32 * 32)
        .flat_map(|i| {
            let x = i % 32;
            let y = i / 32;
            let inside = (5..=26).contains(&x)
                && (6..=24).contains(&y)
                && (y >= 20
                    || (y < 19
                        && (y >= 6 + (x - 5) || y >= 6 + (26 - x) || y >= 4 + 2 * (x - 16).abs())));
            [191, 28, 83, if inside { 255 } else { 0 }]
        })
        .collect()
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn modal_returns_to_invoker_and_discards_draft() {
        let mut s = Snapshot::default();
        for start in [Page::Servers, Page::Home] {
            s.page = start;
            s.apply(Action::Add, |_| {});
            s.draft = "  ".into();
            for a in [Action::List, Action::Server(4), Action::Confirm] {
                s.apply(a, |_| {});
                assert_eq!(s.page, Page::Add);
            }
            s.draft = "discard".into();
            s.apply(Action::Home, |_| {});
            s.apply(Action::Confirm, |_| {});
            assert_eq!(s.page, start);
            assert!(s.draft.is_empty() && s.added.is_none());
            assert_eq!(s.server, 0);
        }
    }

    #[test]
    fn cancel_does_not_confirm() {
        let mut s = Snapshot {
            epoch: 3,
            status: Status::Pending,
            ..Default::default()
        };
        for a in [Action::Toggle, Action::Connected(3)] {
            s.apply(a, |_| {})
        }
        assert_eq!(s.status, Status::Off);
    }
    #[test]
    fn lost_tray_restores_window_and_prevents_hiding_again() {
        let mut s = Snapshot {
            tray: true,
            hidden: true,
            status: Status::Online,
            ..Default::default()
        };
        for a in [Action::TrayLost, Action::TrayLost, Action::Hide] {
            s.apply(a, |_| {});
            assert!(!s.hidden && !s.tray);
            assert_eq!(s.status, Status::Online);
        }
    }

    #[test]
    fn switching_hidden() {
        let mut s = Snapshot {
            tray: true,
            ..Default::default()
        };
        for a in [Action::Hide, Action::Next, Action::Mode, Action::Show] {
            s.apply(a, |_| {})
        }
        assert_eq!((s.server, s.mode, s.hidden), (1, 1, false));
    }
    #[test]
    fn stale_after_loss() {
        let mut s = Snapshot {
            epoch: 3,
            status: Status::Pending,
            ..Default::default()
        };
        for a in [Action::Lost, Action::Connected(3), Action::Connected(1)] {
            s.apply(a, |_| {})
        }
        assert_eq!(s.status, Status::Lost);
    }
}
