use super::{Display, GameBridge, scene};
use serde_json::Value;
use slint::{SharedString, VecModel};
use std::{rc::Rc, sync::OnceLock};

fn places() -> &'static [Value] {
    static DATA: OnceLock<Vec<Value>> = OnceLock::new();
    DATA.get_or_init(|| {
        serde_json::from_slice(include_bytes!("../../../../res/crown/runner/places.json"))
            .expect("bundled travel album")
    })
}

pub(super) fn name(id: usize, ru: bool) -> String {
    places()
        .get(id)
        .and_then(|row| row[if ru { "name" } else { "en" }].as_str())
        .unwrap_or_default()
        .into()
}
fn country(id: usize, ru: bool) -> &'static str {
    places()
        .get(id)
        .and_then(|row| row[if ru { "country" } else { "countryEn" }].as_str())
        .unwrap_or_default()
}

pub(super) fn valid_name(s: &str) -> bool {
    (2..=16).contains(&s.chars().count())
        && s.chars()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, 'А'..='я' | 'Ё' | 'ё' | '-' | '_'))
}

fn url(id: usize, locale: &str) -> Option<(String, bool)> {
    let locale = locale.to_ascii_lowercase().replace('_', "-");
    let primary = locale.split('-').next()?;
    let titles = &places().get(id)?["titles"];
    for tag in [locale.as_str(), primary, "en"] {
        let domain = match tag {
            "gsw" => "als",
            "sgs" => "bat-smg",
            "nb" => "no",
            "nan" => "zh-min-nan",
            "yue" => "zh-yue",
            "lzh" => "zh-classical",
            "vro" => "fiu-vro",
            "en-simple" => "simple",
            _ => tag,
        };
        if !domain.starts_with(|c: char| c.is_ascii_lowercase())
            || !domain
                .bytes()
                .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == b'-')
        {
            continue;
        }
        let Some(title) = titles[domain].as_str().filter(|s| !s.is_empty()) else {
            continue;
        };
        let mut url = format!("https://{domain}.wikipedia.org/wiki/");
        for b in title.replace(' ', "_").bytes() {
            if b.is_ascii_alphanumeric() || b"-_.~/#()".contains(&b) {
                url.push(char::from(b))
            } else {
                url.push_str(&format!("%{b:02X}"))
            }
        }
        return Some((url, domain == "en" && primary != "en"));
    }
    None
}

pub(super) fn album(d: &mut Display, g: &GameBridge, ru: bool) {
    d.article = None;
    g.set_article(Default::default());
    let mut images = vec![];
    let mut labels = Vec::<SharedString>::new();
    let mut countries = Vec::<SharedString>::new();
    for &id in d.frame.visits.iter().flatten().rev() {
        if let Some(tile) = scene::landmark(id) {
            images.push(scene::image(&tile));
            labels.push(name(id, ru).into());
            countries.push(country(id, ru).into());
        }
    }
    g.set_places(Rc::new(VecModel::from(images)).into());
    g.set_countries(Rc::new(VecModel::from(countries)).into());
    g.set_titles(Rc::new(VecModel::from(labels)).into());
}

pub(super) fn article(d: &mut Display, g: &GameBridge, index: usize) {
    let Some(&id) = d.frame.visits.iter().flatten().rev().nth(index) else {
        return;
    };
    let lang = ["LC_ALL", "LC_MESSAGES", "LANG"]
        .into_iter()
        .filter_map(|k| std::env::var(k).ok())
        .find(|s| !s.is_empty())
        .unwrap_or_default();
    let lang = lang.split('.').next().unwrap_or_default();
    let lang = if matches!(lang, "" | "C" | "POSIX") {
        if d.ru { "ru" } else { "en" }
    } else {
        lang
    };
    let Some((url, fallback)) = url(id, lang) else {
        return;
    };
    let country = country(id, d.ru);
    let fallback = if !fallback {
        ""
    } else if d.ru {
        "Откроется статья на английском языке.\n"
    } else {
        "The article will open in English.\n"
    };
    g.set_article(format!("{} · {country}\n{fallback}{url}", name(id, d.ru)).into());
    d.article = Some(url)
}

// The displayed URL comes from the bundled album only. No shell, clipboard,
// network request or browser launch until the user confirms an unlocked tile.
#[cfg(any(target_os = "linux", target_os = "macos"))]
pub(super) fn open(url: &str) {
    use std::process::{Command, Stdio};
    let mut child = Command::new(if cfg!(target_os = "macos") {
        "/usr/bin/open"
    } else {
        "/usr/bin/xdg-open"
    });
    child
        .arg(url)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    let _ = std::thread::Builder::new().spawn(move || {
        let _ = child.status();
    });
}

#[cfg(target_os = "windows")]
pub(super) fn open(url: &str) {
    #[link(name = "shell32")]
    unsafe extern "system" {
        fn ShellExecuteW(
            hwnd: usize,
            op: *const u16,
            file: *const u16,
            params: *const u16,
            dir: *const u16,
            show: i32,
        ) -> isize;
    }
    let file: Vec<_> = url.encode_utf16().chain([0]).collect();
    let none = std::ptr::null();
    // SAFETY: file is a NUL-terminated UTF-16 URL for the duration of the call.
    unsafe {
        ShellExecuteW(0, none, file.as_ptr(), none, none, 1);
    }
}
#[cfg(not(any(target_os = "windows", target_os = "linux", target_os = "macos")))]
pub(super) fn open(_: &str) {}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn travel_album() {
        assert_eq!(places().len(), 122);
        assert_eq!(country(0, true), "Франция");
        assert_eq!(country(121, false), "Russia");
        assert_eq!(country(122, false), "");
        for i in 0..122 {
            for lang in ["ru_RU", "en"] {
                assert!(!name(i, lang == "ru_RU").is_empty());
                let (path, fallback) = url(i, lang).unwrap();
                // Sagamore Hill has no Russian article in the bundled table.
                let russian = lang == "ru_RU" && i != 32;
                let domain = if russian { "ru" } else { "en" };
                assert!(path.starts_with(&format!("https://{domain}.wikipedia.org/wiki/")));
                assert_eq!(fallback, lang == "ru_RU" && !russian);
            }
            assert!(scene::landmark(i).is_some());
        }
        assert_eq!(
            url(0, "user@host/ru").unwrap(),
            ("https://en.wikipedia.org/wiki/Eiffel_Tower".into(), true)
        );
        assert!(url(122, "ru").is_none())
    }
    #[test]
    fn names() {
        assert!(valid_name("Ёж") && valid_name("Run_1234567890-я"));
        for bad in ["", "a", "12345678901234567", "A B", "A!", "Aa\n", "<b>"] {
            assert!(!valid_name(bad))
        }
    }
}
