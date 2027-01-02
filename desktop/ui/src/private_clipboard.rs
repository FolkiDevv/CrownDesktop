//! Windows counterpart of SensitiveClipboard::Copy. The caller supplies the
//! active Crown window and must never retry a failure with a plain text write.

const HISTORY: &str = "CanIncludeInClipboardHistory";
const CLOUD: &str = "CanUploadToCloudClipboard";

trait Clipboard {
    fn register(&mut self, name: &str) -> Option<u32>;
    fn open(&mut self) -> bool;
    fn empty(&mut self) -> bool;
    fn flag(&mut self, format: u32, value: &[u8; 4]) -> bool;
    fn text(&mut self, text: &str) -> bool;
    fn close(&mut self) -> bool;
}

fn publish(clip: &mut impl Clipboard, text: &str) -> bool {
    // CF_UNICODETEXT ends at the first NUL. The UTF-8 conversion in
    // clipboard-win uses a signed 32-bit byte count.
    if text.contains('\0') || i32::try_from(text.len()).is_err() {
        return false;
    }
    // Register before opening so a registration failure leaves the user's
    // previous clipboard intact. Windows reserves 0xC000..=0xFFFF for these.
    let Some(history @ 0xc000..=0xffff) = clip.register(HISTORY) else {
        return false;
    };
    let Some(cloud @ 0xc000..=0xffff) = clip.register(CLOUD) else {
        return false;
    };
    if history == cloud || !clip.open() {
        return false;
    }

    // Empty once. Keep the same open clipboard until both serialized DWORDs
    // and finally the pasteable text are installed. Close even on failure.
    let no = 0_u32.to_le_bytes();
    let written =
        clip.empty() && clip.flag(history, &no) && clip.flag(cloud, &no) && clip.text(text);
    let closed = clip.close();
    written && closed
}

#[cfg(windows)]
pub(super) fn copy_private(hwnd: windows_sys::Win32::Foundation::HWND, text: &str) -> bool {
    use clipboard_win::{options::NoClear, raw};

    struct WindowClipboard(clipboard_win::types::HWND);

    impl Clipboard for WindowClipboard {
        fn register(&mut self, name: &str) -> Option<u32> {
            clipboard_win::register_format(name).map(|id| id.get())
        }

        fn open(&mut self) -> bool {
            raw::open_for(self.0).is_ok()
        }

        fn empty(&mut self) -> bool {
            raw::empty().is_ok()
        }

        fn flag(&mut self, format: u32, value: &[u8; 4]) -> bool {
            raw::set_without_clear(format, value).is_ok()
        }

        fn text(&mut self, text: &str) -> bool {
            raw::set_string_with(text, NoClear).is_ok()
        }

        fn close(&mut self) -> bool {
            raw::close().is_ok()
        }
    }

    !hwnd.is_null() && publish(&mut WindowClipboard(hwnd), text)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[derive(Debug, PartialEq)]
    enum Event {
        Register(String),
        Open,
        Empty,
        Flag(u32, [u8; 4]),
        Text(String),
        Close,
    }

    #[derive(Default)]
    struct Fake {
        events: Vec<Event>,
        fail_at: usize,
        second_id: Option<u32>,
    }

    impl Fake {
        fn record(&mut self, event: Event) -> bool {
            self.events.push(event);
            self.events.len() != self.fail_at
        }
    }

    impl Clipboard for Fake {
        fn register(&mut self, name: &str) -> Option<u32> {
            if !self.record(Event::Register(name.to_owned())) {
                return None;
            }
            match name {
                "CanIncludeInClipboardHistory" => Some(0xc110),
                "CanUploadToCloudClipboard" => Some(self.second_id.unwrap_or(0xc315)),
                _ => None,
            }
        }

        fn open(&mut self) -> bool {
            self.record(Event::Open)
        }

        fn empty(&mut self) -> bool {
            self.record(Event::Empty)
        }

        fn flag(&mut self, format: u32, value: &[u8; 4]) -> bool {
            self.record(Event::Flag(format, *value))
        }

        fn text(&mut self, text: &str) -> bool {
            self.record(Event::Text(text.to_owned()))
        }

        fn close(&mut self) -> bool {
            self.record(Event::Close)
        }
    }

    const SAMPLE: &str = "Тест 🗝\r\nα";

    fn sequence() -> Vec<Event> {
        vec![
            Event::Register("CanIncludeInClipboardHistory".into()),
            Event::Register("CanUploadToCloudClipboard".into()),
            Event::Open,
            Event::Empty,
            Event::Flag(0xc110, [0; 4]),
            Event::Flag(0xc315, [0; 4]),
            Event::Text(SAMPLE.into()),
            Event::Close,
        ]
    }

    #[test]
    fn both_zero_dwords_precede_unmodified_unicode() {
        let mut clip = Fake::default();
        assert!(publish(&mut clip, SAMPLE));
        assert_eq!(clip.events, sequence());
    }

    #[test]
    fn failure_short_circuits_without_fallback_and_closes_if_open() {
        let all = sequence();
        for fail_at in 1..=all.len() {
            let mut clip = Fake {
                fail_at,
                ..Fake::default()
            };
            assert!(!publish(&mut clip, SAMPLE));
            assert_eq!(clip.events[..fail_at], all[..fail_at]);
            if (4..=7).contains(&fail_at) {
                assert_eq!(clip.events[fail_at..], [Event::Close]);
            } else {
                assert_eq!(clip.events.len(), fail_at);
            }
        }
    }

    #[test]
    fn invalid_formats_and_truncated_text_do_not_open() {
        for id in [0, 13, 0xc110, 0x10000] {
            let mut clip = Fake {
                second_id: Some(id),
                ..Fake::default()
            };
            assert!(!publish(&mut clip, SAMPLE));
            assert_eq!(clip.events, sequence()[..2]);
        }
        let mut clip = Fake::default();
        assert!(!publish(&mut clip, "left\0right"));
        assert!(clip.events.is_empty());
    }
}
