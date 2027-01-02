//! Isolated transition wizard. Go retains the profile, server identifiers
//! and export directory. The only editable input is an archive stem.
use crate::{ui::QtWizardWindow, view::Lang};
use slint::ComponentHandle;
use std::collections::HashSet;
use std::io::{self, BufRead, Read, Write};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, mpsc};
use std::thread;

const LIMIT: usize = 512; // Includes LF.
const HEX: &[u8] = b"0123456789abcdef";

fn digit(b: u8) -> Option<u8> {
    match b {
        b'0'..=b'9' => Some(b - b'0'),
        b'a'..=b'f' => Some(b - b'a' + 10),
        _ => None,
    }
}

fn label(encoded: &str) -> Option<String> {
    let (pairs, tail) = encoded.as_bytes().as_chunks::<2>();
    if !(1..=80).contains(&pairs.len()) || !tail.is_empty() {
        return None;
    }
    let bytes = pairs
        .iter()
        .map(|&[a, b]| Some(digit(a)? << 4 | digit(b)?))
        .collect::<Option<Vec<_>>>()?;
    let text = String::from_utf8(bytes).ok()?;
    if text.trim().is_empty() || text.chars().any(|c| c.is_control() ||
        matches!(c, '\u{061c}' | '\u{200e}' | '\u{200f}' | '\u{2028}'..='\u{202e}' | '\u{2066}'..='\u{2069}')) {
        return None;
    }
    Some(text)
}

fn archive(stem: &str) -> Option<String> {
    if stem.is_empty()
        || stem.len() > 195
        || !stem
            .chars()
            .all(|c| c.is_alphanumeric() || matches!(c, '-' | '_'))
    {
        return None;
    }
    let mut name = String::with_capacity((stem.len() + 5) * 2);
    for b in stem.bytes().chain(b".thrn".iter().copied()) {
        name.push(HEX[usize::from(b >> 4)] as char);
        name.push(HEX[usize::from(b & 15)] as char);
    }
    Some(name)
}

fn page(number: &str) -> Option<i32> {
    let n: i32 = number.parse().ok()?;
    ((1..=32768).contains(&n) && n.to_string() == number).then_some(n)
}

#[derive(Default)]
struct Offer {
    phase: &'static str,
    current: String,
    candidate: String,
    index: i32,
    count: i32,
}

#[derive(Default)]
struct Wizard {
    expected: Option<&'static str>,
    pending: Option<(&'static str, String, bool)>,
    seen: HashSet<String>,
}

impl Wizard {
    fn accept(&mut self, line: &[u8]) -> Option<Offer> {
        if self.pending.is_some() || line.len() > LIMIT || !line.is_ascii() {
            return None;
        }
        let mut words = std::str::from_utf8(line)
            .ok()?
            .strip_suffix('\n')?
            .strip_prefix("WIZARD 1 ")?
            .split(' ');
        let token = words.next()?;
        if token.len() != 32 || !token.bytes().all(|b| digit(b).is_some()) {
            return None;
        }
        let allowed: &[&'static str] = match self.expected {
            None => &[
                "copy-profile",
                "intro",
                "resume",
                "limited",
                "unsupported-method",
                "unsupported-route",
                "unsupported",
                "failed",
            ],
            Some("begin") => &["pick", "single", "busy", "failed"],
            Some("next" | "prev") => &["pick", "failed"],
            Some("select") => &["changed", "failed"],
            Some("return") => &["archive", "busy", "failed"],
            Some("name") => &["invalid", "taken", "failed"],
            _ => return None,
        };
        let phase = words.next()?;
        let mut offer = Offer {
            phase: allowed.iter().copied().find(|&p| p == phase)?,
            ..Offer::default()
        };
        if matches!(phase, "pick" | "changed") {
            offer.current = label(words.next()?)?;
            offer.candidate = label(words.next()?)?;
            offer.index = page(words.next()?)?;
            offer.count = page(words.next()?)?;
            if offer.current == offer.candidate || offer.index > offer.count {
                return None;
            }
        }
        if words.next().is_some() || !self.seen.insert(token.to_owned()) {
            return None;
        }
        self.pending = Some((offer.phase, token.to_owned(), offer.count > 1));
        Some(offer)
    }

    fn choose(&mut self, action: &str, stem: &str) -> Option<String> {
        let (phase, token, multiple) = self.pending.as_ref()?;
        let allowed: &[&'static str] = match *phase {
            "copy-profile" => &["copy"],
            "intro" => &["begin"],
            "resume" => &["begin", "return"],
            "single" | "limited" => &["return"],
            "pick" | "changed" if *multiple => &["prev", "next", "select", "return"],
            "pick" | "changed" => &["select", "return"],
            "archive" | "taken" | "invalid" => &["name"],
            _ => &[],
        };
        let choice = if action == "exit" {
            "exit"
        } else {
            allowed.iter().copied().find(|&a| a == action)?
        };
        let mut line = format!("CHOOSE 1 {token} {choice}");
        if choice == "name" {
            line.push(' ');
            line.push_str(&archive(stem)?);
        }
        line.push('\n');
        self.pending = None;
        self.expected = Some(choice);
        Some(line)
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
    dialog: Mutex<Wizard>,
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

    fn write(&self, rx: mpsc::Receiver<(String, String)>) {
        for (action, stem) in rx {
            let Ok(mut dialog) = self.dialog.lock() else {
                return self.end(3);
            };
            if self.closed.load(Ordering::SeqCst) {
                return;
            }
            let Some(reply) = dialog.choose(&action, &stem) else {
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

    fn read(self: Arc<Self>, window: slint::Weak<QtWizardWindow>) {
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
            let offer = match self.dialog.lock() {
                Ok(mut dialog) => dialog.accept(&buf),
                Err(_) => return self.end(3),
            };
            let Some(offer) = offer else {
                return self.end(2);
            };
            let pipe = self.clone();
            if window
                .upgrade_in_event_loop(move |w| {
                    if pipe.closed.load(Ordering::SeqCst) {
                        return;
                    }
                    w.set_current(offer.current.into());
                    w.set_candidate(offer.candidate.into());
                    w.set_index(offer.index);
                    w.set_count(offer.count);
                    w.set_phase(offer.phase.into());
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
    let window = QtWizardWindow::new()?;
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
        let stem = if action.as_str() == "name" {
            let value = w.get_stem();
            if archive(value.as_str()).is_none() {
                w.set_bad_stem(true);
                return;
            }
            w.set_submitted_stem(value.clone());
            value.to_string()
        } else {
            String::new()
        };
        w.set_bad_stem(false);
        w.set_busy(true);
        if tx.send((action.to_string(), stem)).is_err() {
            output.end(3);
        }
    });
    let close = pipe.clone();
    let weak = window.as_weak();
    window.window().on_close_requested(move || {
        match weak.upgrade() {
            Some(w) if !w.get_busy() => w.invoke_choose("exit".into()),
            // After either reply the owner closes the pipe when it is done.
            Some(w) if w.get_phase().as_str() == "copy-profile" => {}
            _ => close.end(0),
        }
        slint::CloseRequestResponse::KeepWindowShown
    });
    let writer = pipe.clone();
    let reader = pipe.clone();
    let weak = window.as_weak();
    if thread::Builder::new()
        .name("qt-wizard-writer".into())
        .spawn(move || writer.write(rx))
        .is_err()
        || thread::Builder::new()
            .name("qt-wizard-reader".into())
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

    fn frame(n: usize, phase: &str) -> Vec<u8> {
        format!("WIZARD 1 {n:032x} {phase}\n").into_bytes()
    }

    fn begun() -> Wizard {
        let mut wizard = Wizard::default();
        wizard.accept(&frame(0, "intro")).unwrap();
        wizard.choose("begin", "").unwrap();
        wizard
    }

    #[test]
    fn only_exact_bounded_ascii_frames_are_read() {
        let mut buf = Vec::new();
        let data = [b'a'; LIMIT + 1];
        let mut input = data.as_slice();
        assert_eq!(read_frame(&mut input, &mut buf).unwrap(), LIMIT);
        assert!(Wizard::default().accept(&buf).is_none());
        assert_eq!(input.len(), 1);
        let good = String::from_utf8(frame(10, "intro")).unwrap();
        for bad in [
            good.replace("WIZARD", "RETURN"),
            good.replace(" 1 ", " 2 "),
            good.replace(" 1 ", " 1  "),
            good.replace('a', "A"),
            good.replace('0', "g"),
            good.replace('a', ""),
            good.replace("intro", "intro "),
            good.replace("intro", "intro extra"),
            good.replace("intro", "intрo"),
            good.replace("intro", "intro\0"),
            good.trim().to_owned(),
            good.replace('\n', "\r\n"),
            format!("{good}{good}"),
        ] {
            assert!(Wizard::default().accept(bad.as_bytes()).is_none());
        }
    }

    #[test]
    fn copy_profile_is_initial_and_allows_one_terminal_reply() {
        assert!(begun().accept(&frame(1, "copy-profile")).is_none());
        let mut intro = Wizard::default();
        intro.accept(&frame(1, "intro")).unwrap();
        assert!(intro.choose("copy", "").is_none());

        for action in ["copy", "exit"] {
            let mut w = Wizard::default();
            let request = frame(10, "copy-profile");
            assert!(w.accept(&frame(10, "copy-profile extra")).is_none());
            assert_eq!(w.accept(&request).unwrap().phase, "copy-profile");
            assert!(w.accept(&request).is_none());
            for bad in ["begin", "return", "select", "name", "next", "prev", "copy "] {
                assert!(w.choose(bad, "test").is_none());
            }
            assert_eq!(
                w.choose(action, "ignored"),
                Some(format!("CHOOSE 1 {:032x} {action}\n", 10))
            );
            assert!(w.choose("copy", "").is_none());
            assert!(w.choose("exit", "").is_none());
            assert!(w.accept(&request).is_none());
            assert!(w.accept(&frame(11, "copy-profile")).is_none());
            assert!(w.accept(&frame(11, "failed")).is_none());
        }
    }

    #[test]
    fn navigation_and_selection_require_fresh_offers() {
        let mut w = begun();
        for (i, (phase, action)) in [
            ("pick 466972737420233431 4d6964646c652023363032 1 2", "next"),
            ("pick 41 43 2 2", "prev"),
            ("pick 41 42 1 2", "select"),
            ("changed 42 41 1 2", "return"),
            ("archive", "exit"),
        ]
        .into_iter()
        .enumerate()
        {
            assert!(w.accept(&frame(0, phase)).is_none());
            let offer = w.accept(&frame(i + 1, phase)).unwrap();
            if i == 0 {
                assert_eq!(offer.current, "First #41");
                assert_eq!(offer.candidate, "Middle #602");
                assert_eq!((offer.index, offer.count), (1, 2));
            }
            assert!(w.accept(&frame(99, "failed")).is_none());
            assert!(w.choose("select 602", "").is_none());
            assert!(w.choose("restore", "").is_none());
            let n = i + 1;
            assert_eq!(
                w.choose(action, ""),
                Some(format!("CHOOSE 1 {n:032x} {action}\n"))
            );
            assert!(w.choose("exit", "").is_none());
        }
        assert!(w.accept(&frame(7, "failed")).is_none());
    }

    #[test]
    fn labels_and_page_bounds() {
        for bad in [
            "",
            "20",
            "41",
            "4A",
            "0a",
            "ff",
            "0001",
            "e280ae",
            "c280",
            &"41".repeat(81),
        ] {
            assert!(
                begun()
                    .accept(&frame(1, &format!("pick {bad} 41 1 2")))
                    .is_none()
            );
        }
        assert_eq!(label("d0afd0bd").as_deref(), Some("Ян"));
        assert_eq!(label(&"41".repeat(80)), Some("A".repeat(80)));
        for bad in [
            "", "1", "1 0", "1 32769", "2 1", "1 2 3", "0 1", "1 -1", "01 1", "+1 2",
        ] {
            assert!(
                begun()
                    .accept(&frame(1, &format!("pick 41 42 {bad}")))
                    .is_none()
            );
        }
        assert!(
            begun()
                .accept(&frame(1, "pick 41 42 32768 32768"))
                .is_some()
        );
        let mut w = begun();
        w.accept(&frame(1, "pick 41 42 1 1")).unwrap();
        assert!(w.choose("next", "").is_none());
        assert!(w.choose("prev", "").is_none());
        assert!(w.choose("select", "").is_some());
        assert!(w.accept(&frame(2, "archive")).is_none());
    }

    #[test]
    fn only_name_replies_carry_a_validated_leaf() {
        let mut w = Wizard::default();
        w.accept(&frame(1, "limited")).unwrap();
        assert!(w.choose("begin", "").is_none());
        w.choose("return", "").unwrap();
        w.accept(&frame(2, "archive")).unwrap();
        for bad in [
            "",
            "x.thrn",
            "\\foo",
            "../file",
            "X:bar",
            "a\nb",
            "a\0b",
            &"x".repeat(196),
            &"я".repeat(98),
        ] {
            assert!(w.choose("name", bad).is_none());
        }
        assert_eq!(
            w.choose("name", "con"),
            Some(format!("CHOOSE 1 {:032x} name 636f6e2e7468726e\n", 2))
        );
        w.accept(&frame(3, "invalid")).unwrap();
        assert_eq!(
            w.choose("name", "Я_1"),
            Some(format!("CHOOSE 1 {:032x} name d0af5f312e7468726e\n", 3))
        );
        w.accept(&frame(4, "taken")).unwrap();
        assert!(w.choose("name", &"x".repeat(195)).unwrap().len() <= LIMIT);
    }

    #[test]
    fn initial_errors_and_busy_states_are_exit_only() {
        for phase in [
            "busy", "single", "pick", "changed", "invalid", "taken", "archive",
        ] {
            assert!(Wizard::default().accept(&frame(1, phase)).is_none());
        }
        for phase in [
            "failed",
            "unsupported",
            "unsupported-method",
            "unsupported-route",
            "busy",
        ] {
            let mut w = if phase == "busy" {
                begun()
            } else {
                Wizard::default()
            };
            w.accept(&frame(1, phase)).unwrap();
            for a in ["begin", "select", "name", "return", "next", "prev", "exit "] {
                assert!(w.choose(a, "test").is_none());
            }
            assert_eq!(
                w.choose("exit", "private"),
                Some(format!("CHOOSE 1 {:032x} exit\n", 1))
            );
        }
        let mut w = Wizard::default();
        w.accept(&frame(1, "resume")).unwrap();
        w.choose("begin", "").unwrap();
        w.accept(&frame(2, "single")).unwrap();
        assert!(w.choose("select", "").is_none());
        w.choose("return", "").unwrap();
        w.accept(&frame(3, "failed")).unwrap();
    }
}
