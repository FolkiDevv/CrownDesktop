//! Снимки разметки без окна ОС: программный рендерер Slint рисует окно в память.
//! Ни Go, ни сети, ни Трея: только `Panel` с вымышленными снимками.
//! `CROWN_UI_SHOTS=<папка> cargo test --locked -- --ignored shots`
use crate::panel::{Paint, Panel};
use crate::protocol::{Availability, Phase, Scope, Server, State};
use crate::ui::CrownWindow;
use crate::view::{Lang, Onboarding};
use slint::platform::software_renderer::{MinimalSoftwareWindow, RepaintBufferType};
use slint::platform::{Platform, WindowAdapter};
use slint::{ComponentHandle, PhysicalSize, Rgb8Pixel};
use std::rc::Rc;

const W: u32 = 980;
const H: u32 = 680;

struct Offscreen(Rc<MinimalSoftwareWindow>);

impl Platform for Offscreen {
    fn create_window_adapter(&self) -> Result<Rc<dyn WindowAdapter>, slint::PlatformError> {
        Ok(self.0.clone())
    }
}

fn state(phase: Phase, servers: usize) -> State {
    let names = ["Germany 1", "Германия 2", "DE-3 Frankfurt", "Amsterdam 1"];
    let servers: Vec<Server> = (0..servers)
        .map(|i| Server {
            id: format!("id{i}"),
            name: names[i % names.len()].into(),
            availability: if i == 3 {
                Availability::Restricted
            } else {
                Availability::Available
            },
            selected: i == 0,
            selectable: i != 0 && i != 3 && phase != Phase::Connected,
        })
        .collect();
    let has = !servers.is_empty();
    State {
        version: 2,
        revision: 1,
        visible: true,
        phase,
        server: if has {
            "Germany 1".into()
        } else {
            String::new()
        },
        group: if has {
            "Crown normal".into()
        } else {
            String::new()
        },
        pending: String::new(),
        error: String::new(),
        seconds: 75,
        rx: 2048,
        tx: 512,
        port: 2081,
        listen: "127.0.0.1".into(),
        scope: Scope::Proxy,
        servers,
    }
}

#[test]
#[ignore = "рисует снимки в CROWN_UI_SHOTS"]
fn shots() {
    let Some(dir) = std::env::var_os("CROWN_UI_SHOTS") else {
        return;
    };
    let dir = std::path::PathBuf::from(dir);
    std::fs::create_dir_all(&dir).unwrap();
    let screen = MinimalSoftwareWindow::new(RepaintBufferType::NewBuffer);
    slint::platform::set_platform(Box::new(Offscreen(screen.clone()))).unwrap();
    let window = CrownWindow::new().unwrap();
    window.set_picture(crate::icon());
    window.show().unwrap();
    screen.set_size(PhysicalSize::new(W, H));
    let panel = Panel::new(window);

    let mut first = Onboarding::default();
    first.observe(&state(Phase::Importing, 0));
    first.observe(&state(Phase::Ready, 4));
    let mut method = Onboarding::default();
    method.observe(&state(Phase::Importing, 0));
    method.observe(&state(Phase::Ready, 4));
    method.next();
    let mut traffic = Onboarding::default();
    traffic.observe(&state(Phase::Importing, 0));
    traffic.observe(&state(Phase::Ready, 4));
    traffic.next();
    traffic.next();
    let none = Onboarding::default();

    let mut pending = state(Phase::Empty, 0);
    pending.pending = "127.0.0.1:18080".into();
    let mut failed = state(Phase::Failed, 0);
    failed.error = "Для проверки используйте локальную тестовую подписку.".into();
    let cases: Vec<(&str, State, &Onboarding, Lang, i32, bool)> = vec![
        (
            "welcome-ru",
            state(Phase::Empty, 0),
            &none,
            Lang::Ru,
            0,
            true,
        ),
        ("welcome-error-en", failed, &none, Lang::En, 0, true),
        ("confirm-ru", pending, &none, Lang::Ru, 0, true),
        (
            "summary-ru",
            state(Phase::Ready, 4),
            &first,
            Lang::Ru,
            0,
            true,
        ),
        (
            "method-ru",
            state(Phase::Ready, 4),
            &method,
            Lang::Ru,
            0,
            true,
        ),
        (
            "traffic-en",
            state(Phase::Ready, 4),
            &traffic,
            Lang::En,
            0,
            true,
        ),
        ("home-ru", state(Phase::Ready, 4), &none, Lang::Ru, 0, true),
        (
            "home-connected-en",
            state(Phase::Connected, 4),
            &none,
            Lang::En,
            0,
            true,
        ),
        (
            "servers-ru",
            state(Phase::Ready, 4),
            &none,
            Lang::Ru,
            1,
            true,
        ),
        (
            "settings-ru",
            state(Phase::Ready, 4),
            &none,
            Lang::Ru,
            2,
            true,
        ),
        (
            "notray-ru",
            state(Phase::Ready, 4),
            &none,
            Lang::Ru,
            0,
            false,
        ),
    ];
    for (name, s, onboarding, lang, page, tray_ok) in cases {
        panel.window.set_page(page);
        panel.paint(&Paint {
            live: Some(&s),
            lang,
            tray_ok,
            own_group: false,
            ended: false,
            onboarding,
        });
        slint::platform::update_timers_and_animations();
        screen.request_redraw();
        let mut buffer = vec![Rgb8Pixel::new(0, 0, 0); (W * H) as usize];
        screen.draw_if_needed(|renderer| {
            renderer.render(&mut buffer, W as usize);
        });
        let rgb: Vec<u8> = buffer.iter().flat_map(|p| [p.r, p.g, p.b]).collect();
        std::fs::write(dir.join(format!("{name}.png")), png(W, H, &rgb)).unwrap();
    }
}

/// PNG без сжатия: блоки deflate типа «stored».
fn png(w: u32, h: u32, rgb: &[u8]) -> Vec<u8> {
    fn crc(data: &[u8]) -> u32 {
        let mut c = !0u32;
        for b in data {
            c ^= u32::from(*b);
            for _ in 0..8 {
                c = if c & 1 != 0 {
                    0xEDB8_8320 ^ (c >> 1)
                } else {
                    c >> 1
                };
            }
        }
        !c
    }
    fn chunk(out: &mut Vec<u8>, kind: &[u8], data: &[u8]) {
        out.extend((data.len() as u32).to_be_bytes());
        let mut body = kind.to_vec();
        body.extend(data);
        out.extend(&body);
        out.extend(crc(&body).to_be_bytes());
    }
    let mut raw = Vec::new();
    for row in rgb.chunks(w as usize * 3) {
        raw.push(0);
        raw.extend(row);
    }
    let mut z = vec![0x78, 0x01];
    let blocks: Vec<&[u8]> = raw.chunks(65535).collect();
    for (i, block) in blocks.iter().enumerate() {
        z.push(u8::from(i + 1 == blocks.len()));
        let len = block.len() as u16;
        z.extend(len.to_le_bytes());
        z.extend((!len).to_le_bytes());
        z.extend(*block);
    }
    let (mut a, mut b) = (1u32, 0u32);
    for x in &raw {
        a = (a + u32::from(*x)) % 65521;
        b = (b + a) % 65521;
    }
    z.extend(((b << 16) | a).to_be_bytes());
    let mut out = b"\x89PNG\r\n\x1a\n".to_vec();
    let mut header = w.to_be_bytes().to_vec();
    header.extend(h.to_be_bytes());
    header.extend([8, 2, 0, 0, 0]);
    chunk(&mut out, b"IHDR", &header);
    chunk(&mut out, b"IDAT", &z);
    chunk(&mut out, b"IEND", &[]);
    out
}

#[path = "keyboard.rs"]
mod keyboard;
