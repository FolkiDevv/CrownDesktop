//! GUI launches on Windows and macOS often have no LANG. Native preference
//! supplies the final fallback for the private catalog renderer.
use crate::view::Lang;

pub fn initial(args: &[String]) -> Lang {
    resolve(args, |name| std::env::var(name).ok(), native)
}

fn resolve(
    args: &[String],
    env: impl Fn(&str) -> Option<String>,
    native_locale: impl Fn() -> Option<String>,
) -> Lang {
    let catalog = args
        .iter()
        .any(|arg| arg == "--catalog-stream" || arg == "--qt-return" || arg == "--qt-wizard");
    Lang::detect(args, |key| {
        let value = env(key).filter(|s| !s.is_empty());
        if catalog && key == "LANG" && value.is_none() {
            native_locale()
        } else {
            value
        }
    })
}

#[cfg(target_os = "windows")]
fn native() -> Option<String> {
    use windows_sys::Win32::Globalization::GetUserDefaultLocaleName;
    let mut buffer = [0u16; 85];
    // SAFETY: the length is in UTF-16 code units, including space for NUL.
    let count = unsafe { GetUserDefaultLocaleName(buffer.as_mut_ptr(), buffer.len() as i32) };
    let length = usize::try_from(count).ok()?.checked_sub(1)?;
    String::from_utf16(buffer.get(..length)?).ok()
}

#[cfg(target_os = "macos")]
fn native() -> Option<String> {
    unsafe extern "C" {
        fn crown_prefers_russian() -> std::ffi::c_int;
    }
    // SAFETY: Foundation owns the preference strings. Only the integer
    // result crosses this boundary, and no UI or settings are changed.
    (unsafe { crown_prefers_russian() } != 0).then(|| "ru".to_owned())
}

#[cfg(not(any(target_os = "windows", target_os = "macos")))]
fn native() -> Option<String> {
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn russian_native_locale_is_used_only_when_no_language_was_supplied() {
        let stream = ["--catalog-stream".to_owned()];
        for name in ["ru", "ru-RU", "ru-KZ", "RU_ru"] {
            assert_eq!(resolve(&stream, |_| None, || Some(name.into())), Lang::Ru);
        }
        for name in ["en-US", "fr-FR", "C.UTF-8"] {
            assert_eq!(resolve(&stream, |_| None, || Some(name.into())), Lang::En);
        }
        for key in ["LC_ALL", "LC_MESSAGES", "LANG", "CROWN_UI_LANG"] {
            assert_eq!(
                resolve(
                    &stream,
                    |k| (k == key).then(|| "en_US.UTF-8".into()),
                    || panic!("native locale must not override {key}")
                ),
                Lang::En
            );
        }
        assert_eq!(
            resolve(
                &stream,
                |k| (k == "LANG").then(|| "C.UTF-8".into()),
                || Some("ru-RU".into())
            ),
            Lang::En
        );
        assert_eq!(
            resolve(
                &["--catalog-stream".into(), "--lang=ru".into()],
                |_| None,
                || Some("en-US".into())
            ),
            Lang::Ru
        );
        assert_eq!(resolve(&[], |_| None, || Some("en-US".into())), Lang::Ru);
    }
}
