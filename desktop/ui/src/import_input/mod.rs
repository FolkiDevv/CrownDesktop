//! User gestures only. No command, path, capture or clipboard polling from IPC.
mod input;
#[cfg(target_os = "linux")]
mod linux;
#[cfg(target_os = "linux")]
mod local;
#[cfg(target_os = "linux")]
pub(crate) use linux::{program_path, save_path};
mod screen;

use crate::{client::can_import, ui::CrownWindow};
use input::{Batch, MAX_ITEMS, Problem};
use slint::{ComponentHandle, SharedString, Timer, Weak, winit_030::WinitWindowAccessor};
use std::cell::RefCell;
use std::path::{Path, PathBuf};
use std::sync::{
    Arc, Mutex,
    atomic::{AtomicBool, Ordering},
};
use std::time::Duration;

type Ticket = Arc<AtomicBool>;
// Limit cancelled workers independently. A stalled display server must not
// prevent the user opening an image from a local file.
static FILES: Mutex<()> = Mutex::new(());
static SCREEN: Mutex<()> = Mutex::new(());

struct Job {
    window: Weak<CrownWindow>,
    page: i32,
    cancelled: Ticket,
    drops: Option<Vec<PathBuf>>,
    message: SharedString,
    hidden: bool,
}

thread_local! {
    static CURRENT: RefCell<Option<Job>> = const { RefCell::new(None) };
}

fn notice(window: &CrownWindow, problem: Problem) {
    let (ru, en) = match problem {
        #[cfg(target_os = "linux")]
        Problem::Picker => (
            "Не удалось открыть окно выбора. Перетащите файл в Crown или вставьте ссылку.",
            "Could not open the chooser. Drop a file into Crown or paste a link.",
        ),
        Problem::Open => (
            "Не удалось открыть файл. Выберите локальный файл.",
            "Could not open the file. Choose a local file.",
        ),
        Problem::Large => (
            "Слишком большой файл. Выберите картинку до 50 МБ или короткий конфиг до 16 КБ.",
            "Too large. Choose an image up to 50 MB or a shorter config under 16 KB.",
        ),
        Problem::Text => (
            "Выберите текстовый конфиг или картинку с QR-кодом.",
            "Choose a text config or a picture with a QR code.",
        ),
        Problem::Image => (
            "Не удалось прочитать картинку. Попробуйте PNG или JPEG.",
            "Could not read the image. Try PNG or JPEG.",
        ),
        Problem::NoCode => (
            "QR-код не найден. Покажите его целиком и повторите.",
            "No QR code found. Show the entire code and try again.",
        ),
        Problem::TooMany => (
            "Выберите до 8 файлов или QR-кодов за раз.",
            "Choose up to 8 files or QR codes at a time.",
        ),
        Problem::Capture => (
            "Не удалось прочитать экран. Откройте картинку с QR-кодом как файл.",
            "Could not read the screen. Open the QR image as a file.",
        ),
        Problem::Busy => (
            "Дождитесь окончания чтения или нажмите Esc.",
            "Wait for reading to finish or press Esc.",
        ),
        Problem::Cancelled => return,
    };
    let message: SharedString = if window.get_russian() { ru } else { en }.into();
    window.set_notice(message.clone());
    let weak = window.as_weak();
    Timer::single_shot(Duration::from_secs(6), move || {
        if let Some(window) = weak.upgrade()
            && window.get_notice() == message
        {
            window.set_notice(SharedString::new());
        }
    });
}

fn begin(window: &CrownWindow, scan: bool) -> Option<Ticket> {
    if !can_import(window) {
        return None;
    }
    if CURRENT.with_borrow(Option::is_some) {
        notice(window, Problem::Busy);
        return None;
    }
    let cancelled = Ticket::default();
    let message: SharedString = match (scan, window.get_russian()) {
        (true, true) => "Поиск QR-кода через 2,5 с. Esc — отмена.",
        (true, false) => "Scanning the screen in 2.5 seconds. Esc to cancel.",
        (false, true) => "Читаем файлы… Esc — отмена.",
        (false, false) => "Reading files… Esc to cancel.",
    }
    .into();
    CURRENT.set(Some(Job {
        window: window.as_weak(),
        page: window.get_page(),
        cancelled: cancelled.clone(),
        drops: None,
        message: message.clone(),
        hidden: false,
    }));
    window.set_notice(message);
    Some(cancelled)
}

/// Return whether Escape cancelled work on the page still being shown.
pub fn cancel() -> bool {
    #[cfg(target_os = "linux")]
    linux::invalidate();
    if let Some(job) = CURRENT.take() {
        job.cancelled.store(true, Ordering::Release);
        if let Some(window) = job.window.upgrade() {
            if job.hidden && window.get_window_shown() {
                window
                    .window()
                    .with_winit_window(|native| native.set_visible(true));
            }
            if window.get_notice() == job.message {
                window.set_notice(SharedString::new());
            }
            return window.get_page() == job.page;
        }
    }
    false
}

fn current(ticket: &Ticket) -> Option<CrownWindow> {
    if ticket.load(Ordering::Acquire) {
        return None;
    }
    let window = CURRENT.with_borrow(|job| {
        let job = job.as_ref()?;
        job.window.upgrade().filter(|w| w.get_page() == job.page)
    });
    if window.as_ref().is_some_and(can_import) {
        return window;
    }
    cancel();
    None
}

fn finish(ticket: &Ticket, result: Result<Batch, Problem>) {
    let Some(window) = current(ticket) else {
        return;
    };
    cancel();
    match result {
        Err(problem) => notice(&window, problem),
        Ok(batch) => {
            // Keep each document separate. The owner queues independent
            // confirmations and never receives native paths or image bytes.
            for text in batch.items {
                if !can_import(&window) {
                    break;
                }
                window.invoke_submit(text.into());
            }
            if let Some(problem) = batch.problem {
                notice(&window, problem);
            }
        }
    }
}

fn work(
    worker: &'static Mutex<()>,
    ticket: Ticket,
    task: impl FnOnce(&AtomicBool) -> Result<Batch, Problem> + Send + 'static,
) {
    // A cancelled decoder can still be unwinding. Never pile up image buffers.
    let token = ticket.clone();
    let spawned = std::thread::Builder::new()
        .name("crown-input".into())
        .spawn(move || {
            let result = if let Ok(_guard) = worker.try_lock() {
                std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| task(&token)))
                    .unwrap_or(Err(Problem::Image))
            } else {
                Err(Problem::Busy)
            };
            let _ = slint::invoke_from_event_loop(move || finish(&token, result));
        });
    if spawned.is_err() {
        finish(&ticket, Err(Problem::Open));
    }
}

pub fn choose(window: &CrownWindow) {
    let Some(ticket) = begin(window, false) else {
        return;
    };
    let token = ticket.clone();
    let picker = slint::spawn_local(async move {
        let Some(window) = current(&token) else {
            return;
        };
        let title = if window.get_russian() {
            "Открыть файл"
        } else {
            "Open a file"
        };
        #[cfg(target_os = "linux")]
        let paths = match linux::open(&window, title, &token).await {
            Ok(Some(paths)) => paths,
            Ok(None) => {
                finish(&token, Err(Problem::Cancelled));
                return;
            }
            Err(()) => {
                finish(&token, Err(Problem::Picker));
                return;
            }
        };
        #[cfg(not(target_os = "linux"))]
        let paths = {
            let Some(pending) = window.window().with_winit_window(|native| {
                rfd::AsyncFileDialog::new()
                    .set_title(title)
                    .set_parent(native)
                    .pick_files()
            }) else {
                finish(&token, Err(Problem::Open));
                return;
            };
            let selection = pending.await;
            if current(&token).is_none() {
                return;
            }
            let Some(files) = selection else {
                cancel();
                return;
            };
            files
                .into_iter()
                .take(MAX_ITEMS + 1)
                .map(|file| file.path().to_owned())
                .collect()
        };
        work(&FILES, token, move |cancelled| {
            input::files(paths, cancelled)
        });
    });
    if picker.is_err() {
        finish(&ticket, Err(Problem::Open));
    }
}

pub fn drop_file(window: &CrownWindow, path: &Path) {
    if !can_import(window) {
        return;
    }
    // Winit reports one event per file, including for a single multi-file drop.
    let queued = CURRENT.with_borrow_mut(|job| {
        if let Some(paths) = job.as_mut().and_then(|job| job.drops.as_mut()) {
            if paths.len() <= MAX_ITEMS {
                paths.push(path.to_owned());
            }
            return true;
        }
        false
    });
    if queued {
        return;
    }
    let Some(ticket) = begin(window, false) else {
        return;
    };
    CURRENT.with_borrow_mut(|job| {
        if let Some(job) = job {
            job.drops = Some(vec![path.to_owned()]);
        }
    });
    Timer::single_shot(Duration::from_millis(75), move || {
        if current(&ticket).is_none() {
            return;
        }
        if let Some(paths) = CURRENT.with_borrow_mut(|job| job.as_mut()?.drops.take()) {
            work(&FILES, ticket, move |cancelled| {
                input::files(paths, cancelled)
            });
        }
    });
}

pub fn scan(window: &CrownWindow) {
    if !can_import(window) {
        return;
    }
    #[cfg(target_os = "linux")]
    if !screen::supported() {
        notice(window, Problem::Capture);
        return;
    }
    let Some(ticket) = begin(window, true) else {
        return;
    };
    Timer::single_shot(Duration::from_millis(2200), move || {
        let Some(window) = current(&ticket) else {
            return;
        };
        if window.window().is_minimized() {
            cancel();
            return;
        }
        // ScreenCaptureKit excludes this app. Elsewhere briefly hide only the
        // native window without changing the owner's visibility or tray state.
        #[cfg(not(target_os = "macos"))]
        {
            CURRENT.with_borrow_mut(|job| {
                if let Some(job) = job {
                    job.hidden = true;
                }
            });
            if window
                .window()
                .with_winit_window(|native| native.set_visible(false))
                .is_none()
            {
                finish(&ticket, Err(Problem::Capture));
                return;
            }
            // A stalled display server must never strand a window off screen.
            let timeout = ticket.clone();
            Timer::single_shot(Duration::from_secs(5), move || {
                if !timeout.load(Ordering::Acquire)
                    && CURRENT.with_borrow(|job| job.as_ref().is_some_and(|job| job.hidden))
                {
                    finish(&timeout, Err(Problem::Capture));
                }
            });
        }
        Timer::single_shot(Duration::from_millis(300), move || {
            let Some(window) = current(&ticket) else {
                return;
            };
            let message: SharedString = if window.get_russian() {
                "Ищем QR-код на экране… Esc — отмена."
            } else {
                "Looking for QR codes on screen… Esc to cancel."
            }
            .into();
            CURRENT.with_borrow_mut(|job| {
                if let Some(job) = job {
                    job.message = message.clone();
                }
            });
            window.set_notice(message);
            let token = ticket.clone();
            work(&SCREEN, ticket, move |cancelled| {
                let images = screen::capture(cancelled);
                let _ = slint::invoke_from_event_loop(move || {
                    if let Some(window) = current(&token) {
                        let hidden = CURRENT.with_borrow_mut(|job| {
                            job.as_mut()
                                .is_some_and(|job| std::mem::take(&mut job.hidden))
                        });
                        if hidden {
                            window
                                .window()
                                .with_winit_window(|native| native.set_visible(true));
                        }
                    }
                });
                input::screens(images, cancelled)
            });
        });
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn cancelled_callback_cannot_consume_the_next_job() {
        let start = || {
            let ticket = Ticket::default();
            CURRENT.set(Some(Job {
                window: Weak::default(),
                page: 0,
                cancelled: ticket.clone(),
                drops: None,
                message: SharedString::new(),
                hidden: false,
            }));
            ticket
        };
        let first = start();
        cancel();
        let second = start();
        finish(&first, Ok(Batch::default()));
        assert!(first.load(Ordering::Acquire));
        assert!(!second.load(Ordering::Acquire));
        assert!(CURRENT.with_borrow(Option::is_some));
        cancel();
        assert!(second.load(Ordering::Acquire));
    }
}
