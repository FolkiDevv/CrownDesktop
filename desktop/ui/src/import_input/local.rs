//! Local chooser for Linux desktops without a FileChooser portal. A choice
//! returns paths only. Neither selecting a file nor proposing a save name
//! opens it, creates it, or sends the directory listing to the owner.
use super::input::MAX_ITEMS;
use crate::ui::CrownWindow;
use slint::{ComponentHandle, Model, SharedString, VecModel};
use std::path::{Path, PathBuf};
use std::rc::Rc;
use std::sync::Mutex;
use std::task::Poll;
use std::time::Duration;

slint::slint! {
    #[edition = "1.19"]
    export { Entry, LocalPicker } from "src/import_input/local.slint";
}

const MAX_ENTRIES: usize = 512;
type Choice = Result<Option<Vec<PathBuf>>, ()>;

#[derive(Clone, Copy)]
pub(super) enum Mode {
    Open,
    Program,
    Save(&'static str),
}

fn valid(text: &str) -> bool {
    !text.is_empty()
        && text.len() < 4096
        && !text.starts_with("//")
        && !text.contains("://")
        && !text.chars().any(|c| {
            c.is_control() || matches!(c, '\u{202a}'..='\u{202e}' | '\u{2066}'..='\u{2069}')
        })
}

pub(super) fn local_path(path: &Path) -> bool {
    path.is_absolute() && path.to_str().is_some_and(valid)
}

fn resolve(folder: &Path, name: &str) -> Option<PathBuf> {
    if !valid(name) || name.ends_with('/') || matches!(name, "." | "..") {
        return None;
    }
    let path = folder.join(name);
    local_path(&path).then_some(path)
}

struct Listing {
    folder: PathBuf,
    entries: Vec<(bool, String)>,
    limited: bool,
}

fn list(path: PathBuf) -> Option<Listing> {
    // At most one read_dir worker even when a mount stalls and the user
    // cancels, then opens another chooser. Manual path entry stays available.
    static READING: Mutex<()> = Mutex::new(());
    let _guard = READING.try_lock().ok()?;
    if !local_path(&path) {
        return None;
    }
    let folder = path.canonicalize().ok()?;
    if !local_path(&folder) {
        return None;
    }
    let mut entries = Vec::new();
    let mut limited = false;
    for (i, item) in folder.read_dir().ok()?.take(MAX_ENTRIES + 1).enumerate() {
        if i == MAX_ENTRIES {
            limited = true;
            break;
        }
        let Ok(item) = item else { continue };
        let Ok(name) = item.file_name().into_string() else {
            continue;
        };
        if !valid(&name) || name.starts_with('.') {
            continue;
        }
        let Ok(kind) = item.file_type() else { continue };
        if kind.is_file() || kind.is_dir() {
            entries.push((kind.is_dir(), name));
        }
    }
    entries.sort_unstable_by(|a, b| b.0.cmp(&a.0).then_with(|| a.1.cmp(&b.1)));
    Some(Listing {
        folder,
        entries,
        limited,
    })
}

fn warning(picker: &LocalPicker, ru: &str, en: &str) {
    picker.set_warning(if picker.get_ru() { ru } else { en }.into());
}

fn browse(picker: &LocalPicker, path: PathBuf) {
    if picker.get_busy() {
        return;
    }
    picker.set_busy(true);
    let id = picker.get_read_id().wrapping_add(1);
    picker.set_read_id(id);
    let weak = picker.as_weak();
    slint::Timer::single_shot(Duration::from_secs(5), move || {
        if let Some(p) = weak.upgrade()
            && p.get_busy()
            && p.get_read_id() == id
        {
            p.set_busy(false);
            warning(
                &p,
                "Папка не отвечает. Введите полный путь.",
                "Folder timed out. Enter a full path.",
            );
        }
    });
    picker.set_warning(SharedString::new());
    picker.set_entries(Default::default());
    picker.set_count(0);
    if !picker.get_saving() {
        picker.set_file_name(SharedString::new());
    }
    if local_path(&path) {
        picker.set_folder(path.to_string_lossy().as_ref().into());
    }
    let weak = picker.as_weak();
    let task = std::thread::Builder::new()
        .name("crown-folder".into())
        .spawn(move || {
            let listing = list(path);
            let _ = weak.upgrade_in_event_loop(move |p| {
                if !p.get_busy() || p.get_read_id() != id {
                    return;
                }
                p.set_busy(false);
                if let Some(listing) = listing {
                    p.set_folder(listing.folder.to_string_lossy().as_ref().into());
                    let entries = listing
                        .entries
                        .into_iter()
                        .map(|(folder, name)| Entry {
                            folder,
                            name: name.into(),
                            marked: false,
                        })
                        .collect::<Vec<_>>();
                    p.set_entries(Rc::new(VecModel::from(entries)).into());
                    if listing.limited {
                        warning(
                            &p,
                            "Показана часть папки. Введите имя файла.",
                            "Only part of this folder is shown. Enter the file name.",
                        );
                    }
                } else {
                    warning(
                        &p,
                        "Не удалось открыть папку. Введите полный путь.",
                        "Cannot browse this folder. Enter a full path.",
                    );
                }
            });
        });
    if task.is_err() {
        picker.set_busy(false);
        warning(
            picker,
            "Введите полный путь к файлу.",
            "Enter the full path to the file.",
        );
    }
}

fn unmark(p: &LocalPicker) {
    let rows = p.get_entries();
    for (i, mut row) in rows.iter().enumerate() {
        if row.marked {
            row.marked = false;
            rows.set_row_data(i, row);
        }
    }
    p.set_count(0);
}

fn select(p: &LocalPicker, i: usize) {
    let rows = p.get_entries();
    let Some(mut item) = rows.row_data(i) else {
        return;
    };
    if item.folder {
        browse(
            p,
            Path::new(p.get_folder().as_str()).join(item.name.as_str()),
        );
    } else if !p.get_multiple() {
        p.set_file_name(item.name);
    } else {
        if !item.marked && p.get_count() >= MAX_ITEMS as i32 {
            warning(p, "Можно выбрать до 8 файлов.", "Choose up to 8 files.");
            return;
        }
        p.set_file_name(SharedString::new());
        item.marked = !item.marked;
        p.set_count(p.get_count() + if item.marked { 1 } else { -1 });
        rows.set_row_data(i, item);
    }
}

fn selected(p: &LocalPicker) -> Option<Vec<PathBuf>> {
    let folder = PathBuf::from(p.get_folder().as_str());
    if p.get_count() == 0 {
        return Some(vec![resolve(&folder, p.get_file_name().as_str())?]);
    }
    p.get_entries()
        .iter()
        .filter(|row| row.marked)
        .map(|row| resolve(&folder, row.name.as_str()))
        .collect()
}

pub(super) async fn choose(
    parent: &CrownWindow,
    title: &'static str,
    mode: Mode,
    active: impl Fn() -> bool,
) -> Choice {
    let p = LocalPicker::new().map_err(|_| ())?;
    p.set_caption(title.into());
    p.set_ru(parent.get_russian());
    p.set_multiple(matches!(mode, Mode::Open));
    if let Mode::Save(name) = mode {
        p.set_saving(true);
        p.set_file_name(name.into());
    }
    let home = std::env::home_dir()
        .filter(|path| local_path(path))
        .unwrap_or_else(|| PathBuf::from("/"));
    p.set_folder(home.to_string_lossy().as_ref().into());
    let weak = p.as_weak();
    p.on_navigate(move |path| {
        if let Some(p) = weak.upgrade() {
            let folder = PathBuf::from(p.get_folder().as_str());
            let next = if path == ".." {
                folder.parent().unwrap_or(&folder).to_owned()
            } else {
                PathBuf::from(path.as_str())
            };
            browse(&p, next);
        }
    });
    let weak = p.as_weak();
    p.on_select(move |i| {
        if let Some(p) = weak.upgrade() {
            select(&p, i as usize);
        }
    });
    let weak = p.as_weak();
    p.on_unmark(move || {
        if let Some(p) = weak.upgrade() {
            unmark(&p);
        }
    });
    let weak = p.as_weak();
    p.on_edit_folder(move || {
        if let Some(p) = weak.upgrade() {
            // Changing the folder must never silently retarget checked names.
            p.set_entries(Default::default());
            p.set_count(0);
            p.set_warning(SharedString::new());
            if !p.get_saving() {
                p.set_file_name(SharedString::new());
            }
        }
    });
    let answer = Rc::new(std::cell::RefCell::new(None));
    let out = answer.clone();
    p.on_dismiss(move || *out.borrow_mut() = Some(None));
    let out = answer.clone();
    let weak = p.as_weak();
    p.on_submit(move || {
        let Some(p) = weak.upgrade() else { return };
        if p.get_busy() {
            return;
        }
        if let Some(paths) = selected(&p) {
            out.borrow_mut().get_or_insert(Some(paths));
        } else {
            warning(
                &p,
                "Введите имя файла или полный локальный путь.",
                "Enter a file name or an absolute local path.",
            );
        }
    });
    let out = answer.clone();
    p.window().on_close_requested(move || {
        *out.borrow_mut() = Some(None);
        slint::CloseRequestResponse::KeepWindowShown
    });
    p.show().map_err(|_| ())?;
    browse(&p, home);
    let timer = slint::Timer::default();
    let result = std::future::poll_fn(|cx| {
        if !active() {
            return Poll::Ready(None);
        }
        if let Some(value) = answer.take() {
            return Poll::Ready(value);
        }
        let waker = cx.waker().clone();
        timer.start(
            slint::TimerMode::SingleShot,
            Duration::from_millis(80),
            move || waker.wake_by_ref(),
        );
        Poll::Pending
    })
    .await;
    p.hide().map_err(|_| ())?;
    Ok(result)
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn local_names_only_and_no_creation() {
        let home = std::env::temp_dir();
        for bad in [
            "",
            ".",
            "..",
            "a/",
            "ssh://example.invalid/a",
            "//host/share",
            "file:///tmp/x",
            "a\0b",
            "a\u{202e}b",
            "x\ny",
        ] {
            assert!(resolve(&home, bad).is_none());
        }
        assert!(resolve(&home, &"a".repeat(4096)).is_none());
        assert_eq!(
            resolve(&home, "name with spaces"),
            Some(home.join("name with spaces"))
        );
        let destination = home.join(format!("crown-save-proposal-{}", std::process::id()));
        assert_eq!(
            resolve(Path::new("/"), destination.to_str().unwrap()),
            Some(destination.clone())
        );
        assert!(!destination.exists());
    }
    #[test]
    fn browser_caps_entries_and_ignores_special_files() {
        let dir = std::env::temp_dir().join(format!("crown-list-{}", std::process::id()));
        std::fs::create_dir(&dir).unwrap();
        std::fs::create_dir(dir.join("z")).unwrap();
        std::fs::write(dir.join("a"), []).unwrap();
        std::fs::write(dir.join(".ignore"), []).unwrap();
        std::fs::write(dir.join("bad\nname"), []).unwrap();
        std::os::unix::fs::symlink(dir.join("a"), dir.join("link")).unwrap();
        let data = list(dir.clone()).unwrap();
        assert_eq!(data.entries, [(true, "z".into()), (false, "a".into())]);
        assert!(!data.limited);
        for n in 0..MAX_ENTRIES {
            std::fs::write(dir.join(n.to_string()), []).unwrap();
        }
        let data = list(dir.clone()).unwrap();
        assert!(data.limited && data.entries.len() <= MAX_ENTRIES);
        std::fs::remove_dir_all(dir).unwrap();
    }
}
