//! Isolated return dialog. The owner supplies opaque tokens and fixed phase
//! names only. Neither paths nor profile data cross this channel.
use crate::{ui::QtReturnWindow, view::Lang};
use slint::ComponentHandle;
use std::collections::HashSet;
use std::io::{self, BufRead, Read, Write};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, mpsc};
use std::thread;

const LIMIT: usize = 128; // includes LF

fn choices(phase: &str) -> &'static [&'static str] {
    match phase {
        "ready" => &["handover", "keep"],
        "incompatible" | "blocked" => &["export", "keep"],
        "saved" => &["review", "keep"],
        "saved-blocked" | "failed" => &["keep"],
        "confirm" => &["restore", "back", "keep"],
        "restored" => &["finish"],
        _ => &[],
    }
}

fn successors(action: &str) -> &'static [&'static str] {
    match action {
        "export" => &["saved", "failed"],
        "export-blocked" => &["saved-blocked", "failed"],
        "review" => &["confirm", "failed"],
        "back" => &["saved"],
        "restore" => &["restored", "failed"],
        "handover" => &["failed"],
        _ => &[], // keep and finish wait for EOF
    }
}

#[derive(Default)]
enum Step {
    #[default]
    Initial,
    Offered {
        phase: &'static str,
        token: String,
    },
    Sent(&'static str),
}

#[derive(Default)]
struct Dialog {
    step: Step,
    seen: HashSet<String>,
}

impl Dialog {
    fn accept(&mut self, line: &[u8]) -> Option<&'static str> {
        if line.len() > LIMIT || !line.is_ascii() {
            return None;
        }
        let (token, phase) = std::str::from_utf8(line)
            .ok()?
            .strip_suffix('\n')?
            .strip_prefix("RETURN 1 ")?
            .split_once(' ')?;
        if token.len() != 32
            || !token
                .bytes()
                .all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
        {
            return None;
        }
        let allowed: &[&'static str] = match self.step {
            Step::Initial => &["ready", "incompatible", "blocked", "failed"],
            Step::Offered { .. } => return None,
            Step::Sent(action) => successors(action),
        };
        let phase = allowed.iter().copied().find(|&p| p == phase)?;
        if !self.seen.insert(token.to_owned()) {
            return None;
        }
        self.step = Step::Offered {
            phase,
            token: token.to_owned(),
        };
        Some(phase)
    }

    fn choose(&mut self, action: &str) -> Option<String> {
        let Step::Offered { phase, token } = &self.step else {
            return None;
        };
        let action = choices(phase).iter().copied().find(|&a| a == action)?;
        let reply = format!("CHOOSE 1 {token} {action}\n");
        self.step = Step::Sent(if *phase == "blocked" && action == "export" {
            "export-blocked"
        } else {
            action
        });
        Some(reply)
    }
}

fn read_frame(reader: &mut impl BufRead, buf: &mut Vec<u8>) -> io::Result<usize> {
    buf.clear();
    reader.by_ref().take(LIMIT as u64).read_until(b'\n', buf)
}

// Only the two pipe workers take this lock. The reader can observe EOF
// while waiting for a click. A reply is flushed before accepting its successor.
#[derive(Default)]
struct Pipe {
    dialog: Mutex<Dialog>,
    closed: AtomicBool,
}

impl Pipe {
    fn end(&self, status: i32) {
        if !self.closed.swap(true, Ordering::SeqCst) {
            crate::EXIT.store(status, Ordering::Relaxed);
            let _ = slint::invoke_from_event_loop(|| {
                let _ = slint::quit_event_loop();
            });
        }
    }

    fn write(&self, rx: mpsc::Receiver<String>) {
        for action in rx {
            let Ok(mut dialog) = self.dialog.lock() else {
                return self.end(3);
            };
            if self.closed.load(Ordering::SeqCst) {
                return;
            }
            let Some(reply) = dialog.choose(&action) else {
                return self.end(2);
            };
            let mut out = io::stdout().lock();
            if out
                .write_all(reply.as_bytes())
                .and_then(|_| out.flush())
                .is_err()
            {
                return self.end(3);
            }
        }
    }

    fn read(self: Arc<Self>, window: slint::Weak<QtReturnWindow>) {
        let mut input = io::stdin().lock();
        let mut buf = Vec::with_capacity(LIMIT);
        let mut first = true;
        loop {
            match read_frame(&mut input, &mut buf) {
                Ok(0) => return self.end(0),
                Err(_) => return self.end(3),
                Ok(_) => {}
            }
            if self.closed.load(Ordering::SeqCst) {
                return;
            }
            let phase = match self.dialog.lock() {
                Ok(mut dialog) => dialog.accept(&buf),
                Err(_) => return self.end(3),
            };
            let Some(phase) = phase else {
                return self.end(2);
            };
            let pipe = self.clone();
            if window
                .upgrade_in_event_loop(move |w| {
                    if pipe.closed.load(Ordering::SeqCst) {
                        return;
                    }
                    w.set_phase(phase.into());
                    w.set_busy(false);
                    if first && w.show().is_err() {
                        pipe.end(1);
                    }
                })
                .is_err()
            {
                return self.end(1);
            }
            first = false;
        }
    }
}

pub fn run(lang: Lang) -> Result<(), slint::PlatformError> {
    let window = QtReturnWindow::new()?;
    window.set_ru(lang == Lang::Ru);
    window.set_busy(true);
    let pipe = Arc::new(Pipe::default());
    let (tx, rx) = mpsc::channel();
    let weak = window.as_weak();
    let output = pipe.clone();
    window.on_choose(move |action| {
        let Some(w) = weak.upgrade() else { return };
        if w.get_busy() || output.closed.load(Ordering::SeqCst) {
            return;
        }
        w.set_busy(true);
        if tx.send(action.to_string()).is_err() {
            output.end(3);
        }
    });
    let close = pipe.clone();
    window.window().on_close_requested(move || {
        close.end(0);
        slint::CloseRequestResponse::KeepWindowShown
    });
    let writer = pipe.clone();
    let reader = pipe.clone();
    let weak = window.as_weak();
    if thread::Builder::new()
        .name("qt-return-writer".into())
        .spawn(move || writer.write(rx))
        .is_err()
        || thread::Builder::new()
            .name("qt-return-reader".into())
            .spawn(move || reader.read(weak))
            .is_err()
    {
        crate::EXIT.store(3, Ordering::Relaxed);
        return Ok(());
    }
    let result = slint::run_event_loop_until_quit();
    pipe.closed.store(true, Ordering::SeqCst);
    result
}

#[cfg(test)]
mod tests {
    use super::*;

    const TOKEN: &str = "0123456789abcdef0123456789abcdef";
    const PHASES: [&str; 8] = [
        "ready",
        "incompatible",
        "blocked",
        "saved",
        "saved-blocked",
        "confirm",
        "restored",
        "failed",
    ];

    fn frame(n: usize, phase: &str) -> Vec<u8> {
        format!("RETURN 1 {n:032x} {phase}\n").into_bytes()
    }

    #[test]
    fn exact_ascii_frame_and_bounded_reads() {
        let good = format!("RETURN 1 {TOKEN} ready\n");
        let mut bytes = good.as_bytes();
        let mut buf = Vec::new();
        assert_eq!(read_frame(&mut bytes, &mut buf).unwrap(), good.len());
        assert_eq!(Dialog::default().accept(&buf), Some("ready"));
        assert_eq!(read_frame(&mut bytes, &mut buf).unwrap(), 0);
        let long = [b'a'; LIMIT + 1];
        let mut bytes = long.as_slice();
        assert_eq!(read_frame(&mut bytes, &mut buf).unwrap(), LIMIT);
        assert_eq!(bytes.len(), 1);
        assert_eq!(Dialog::default().accept(&buf), None);

        for bad in [
            good.replace("RETURN", "return"),
            good.replace(" 1 ", " 2 "),
            good.replace(" 1 ", " 1  "),
            good.replace(" 1 ", "\t1 "),
            good.replace(TOKEN, &TOKEN[..31]),
            good.replace(TOKEN, &format!("{TOKEN}a")),
            good.replace('a', "A"),
            good.replace('0', "g"),
            good.replace("ready", "ready "),
            good.replace("ready", "ready keep"),
            good.replace("ready", "réady"),
            good.replace("ready", "ready\0"),
            good.replace('\n', "\r\n"),
            good.trim_end().to_owned(),
            format!(" {good}"),
            format!("{good}{good}"),
        ] {
            assert_eq!(Dialog::default().accept(bad.as_bytes()), None);
        }
        let mut invalid = good.into_bytes();
        invalid[9] = 0xff;
        assert_eq!(Dialog::default().accept(&invalid), None);
    }

    #[test]
    fn only_initial_phases_can_open_the_window() {
        for phase in PHASES {
            let opened = Dialog::default().accept(&frame(1, phase));
            assert_eq!(
                opened.is_some(),
                matches!(phase, "ready" | "incompatible" | "blocked" | "failed")
            );
        }
    }

    #[test]
    fn each_phase_accepts_only_its_choices_and_answers_once() {
        for (phase, allowed) in [
            ("ready", "handover keep"),
            ("incompatible", "export keep"),
            ("blocked", "export keep"),
            ("saved", "review keep"),
            ("saved-blocked", "keep"),
            ("confirm", "restore back keep"),
            ("restored", "finish"),
            ("failed", "keep"),
        ] {
            for action in [
                "handover",
                "keep",
                "export",
                "review",
                "restore",
                "back",
                "finish",
                "restore\n",
                "keep ",
                "Keep",
                "keep\0",
                "finish\nCHOOSE 1",
                "",
            ] {
                let mut d = Dialog {
                    step: Step::Offered {
                        phase,
                        token: TOKEN.into(),
                    },
                    ..Default::default()
                };
                let expected = allowed
                    .split(' ')
                    .any(|a| a == action)
                    .then(|| format!("CHOOSE 1 {TOKEN} {action}\n"));
                assert_eq!(d.choose(action), expected);
                if let Some(reply) = expected {
                    assert!(reply.is_ascii() && reply.len() <= LIMIT);
                    assert_eq!(d.choose(action), None);
                    assert_eq!(d.choose("keep"), None);
                }
            }
        }
    }

    #[test]
    fn reject_unsolicited_frames_and_token_reuse_including_review_loops() {
        let mut d = Dialog::default();
        assert_eq!(d.choose("restore"), None);
        for (i, (phase, action)) in [
            ("incompatible", "export"),
            ("saved", "review"),
            ("confirm", "back"),
            ("saved", "review"),
            ("confirm", "restore"),
            ("restored", "finish"),
        ]
        .into_iter()
        .enumerate()
        {
            if i > 0 {
                assert_eq!(d.accept(&frame(i - 1, phase)), None);
                assert_eq!(d.accept(&frame(0, phase)), None);
            }
            assert_eq!(d.accept(&frame(i, phase)), Some(phase));
            assert_eq!(d.accept(&frame(i + 1, phase)), None);
            assert_eq!(
                d.choose(action),
                Some(format!("CHOOSE 1 {i:032x} {action}\n"))
            );
        }
        assert_eq!(d.accept(&frame(6, "ready")), None);
    }

    #[test]
    fn only_documented_successors_are_accepted() {
        for (action, allowed) in [
            ("handover", "failed"),
            ("export", "saved failed"),
            ("export-blocked", "saved-blocked failed"),
            ("review", "confirm failed"),
            ("back", "saved"),
            ("restore", "restored failed"),
            ("keep", ""),
            ("finish", ""),
        ] {
            for phase in PHASES {
                let mut d = Dialog {
                    step: Step::Sent(action),
                    ..Default::default()
                };
                assert_eq!(
                    d.accept(&frame(1, phase)).is_some(),
                    allowed.split(' ').any(|s| s == phase)
                );
            }
        }
    }
}
