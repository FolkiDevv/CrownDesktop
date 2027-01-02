//! Save a displayed Go report or a separate, local state log on explicit request.
//! Neither the path nor a request to send data to support crosses the pipe.
#[path = "repair.rs"]
mod repair;

use crate::ui::{CrownWindow, PagesBridge};
#[cfg(not(target_os = "linux"))]
use slint::winit_030::WinitWindowAccessor;
use slint::{ComponentHandle, Model};
use std::io::{self, Write};
use std::path::Path;

fn save(path: &Path, report: &str) -> io::Result<()> {
    let mut options = std::fs::OpenOptions::new();
    options.create_new(true).write(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(0o600);
    }
    let mut file = options.open(path)?;
    file.write_all(report.as_bytes())?;
    file.sync_all()
}

// The renderer receives no native application/core logs. Log only changes to
// public state flags and allowlisted enums. Never include a field containing
// a URL, label, error message, source handle, request text or user input.
#[derive(Default)]
struct Log(std::collections::VecDeque<String>);

fn stage(name: &str) -> &str {
    match name {
        "checking" | "adapters" | "port" | "rules" | "recheck" | "verifying" | "stopping"
        | "stopped" | "busy" | "proxy" | "conflict" | "firewall" | "unknown" | "clear"
        | "failed" | "fixed" => name,
        _ => "-",
    }
}

fn result(name: &str) -> &str {
    match name {
        "ok" | "warn" | "fail" | "skipped" | "fixed" => name,
        _ => "-",
    }
}

impl Log {
    fn push(&mut self, connected: bool, error: bool, step: &str, checks: [&str; 5]) {
        let [vpn, proxy, firewall, subscription, path] = checks.map(result);
        let stage = stage(step);
        let line = format!(
            "connected={connected} error={error} repair={stage} vpn={vpn} proxy={proxy} firewall={firewall} subscription={subscription} path={path}"
        );
        if self.0.back() != Some(&line) {
            if self.0.len() == 128 {
                self.0.pop_front();
            }
            self.0.push_back(line);
        }
    }

    fn observe(&mut self, window: &CrownWindow) {
        let s = window.get_s();
        let bridge = window.global::<PagesBridge>();
        let checks = bridge.get_repair_lines();
        self.push(
            s.stats,
            !s.error.is_empty(),
            &bridge.get_stage(),
            [
                &bridge.get_vpn(),
                &bridge.get_proxy(),
                &bridge.get_firewall(),
                &checks
                    .row_data(repair::SUBSCRIPTION_STATUS)
                    .unwrap_or_default(),
                &checks.row_data(repair::PATH_STATUS).unwrap_or_default(),
            ],
        );
    }

    fn text(&self) -> String {
        let mut text = format!(
            "Crown Simple / {} / session state changes\n",
            std::env::consts::OS
        );
        for line in &self.0 {
            text.push_str(line);
            text.push('\n');
        }
        text
    }
}

#[derive(Clone, Copy, PartialEq)]
enum Export {
    Report,
    Log,
}

impl Export {
    fn finish(self, window: &CrownWindow, result: &str) {
        let bridge = window.global::<PagesBridge>();
        bridge.set_saving(false);
        match self {
            Self::Report => bridge.set_saved(result.into()),
            Self::Log => bridge.set_support_saved(result.into()),
        }
    }

    fn current(self, window: &CrownWindow, text: &str) -> bool {
        window.get_s().pending.is_empty()
            && window.get_step() == 0
            && match self {
                Self::Report => {
                    window.get_page() == 5 && !text.is_empty() && window.get_repair().report == text
                }
                Self::Log => {
                    window.get_page() == 2 && window.global::<PagesBridge>().get_settings_tab() == 2
                }
            }
    }

    fn start(self, window: &CrownWindow, text: String) {
        let bridge = window.global::<PagesBridge>();
        if bridge.get_saving() || !self.current(window, &text) {
            return;
        }
        let ru = window.get_language_index() == 0;
        let (title, _extension, name) = match self {
            Self::Report => (
                if ru {
                    "Сохранить отчёт"
                } else {
                    "Save report"
                },
                "txt",
                "Crown-report.txt",
            ),
            Self::Log => (
                if ru {
                    "Сохранить журнал"
                } else {
                    "Save the log"
                },
                "log",
                "Crown.log",
            ),
        };
        self.finish(window, "");
        bridge.set_saving(true);
        #[cfg(not(target_os = "linux"))]
        let Some(pending) = window.window().with_winit_window(|native| {
            rfd::AsyncFileDialog::new()
                .set_parent(native)
                .set_title(title)
                .add_filter(_extension, &[_extension])
                .set_file_name(name)
                .save_file()
        }) else {
            self.finish(window, "failed");
            return;
        };
        let weak = window.as_weak();
        let dialog = slint::spawn_local(async move {
            #[cfg(not(target_os = "linux"))]
            let file = pending.await.map(|file| file.path().to_owned());
            let Some(window) = weak.upgrade() else { return };
            #[cfg(target_os = "linux")]
            let file = match crate::import_input::save_path(&window, title, name).await {
                Ok(file) => file,
                Err(()) => {
                    self.finish(
                        &window,
                        if self.current(&window, &text) {
                            "failed"
                        } else {
                            ""
                        },
                    );
                    return;
                }
            };
            let Some(path) = file.filter(|_| self.current(&window, &text)) else {
                self.finish(&window, "");
                return;
            };
            let task = std::thread::Builder::new()
                .name("crown-export".into())
                .spawn(move || {
                    let result = match save(&path, &text) {
                        Ok(()) => "saved",
                        Err(e) if e.kind() == io::ErrorKind::AlreadyExists => "exists",
                        Err(_) => "failed",
                    };
                    let _ = weak.upgrade_in_event_loop(move |w| {
                        self.finish(&w, if self.current(&w, &text) { result } else { "" });
                    });
                });
            if task.is_err() {
                self.finish(&window, "failed");
            }
        });
        if dialog.is_err() {
            self.finish(window, "failed");
        }
    }
}

pub(super) fn install(window: &CrownWindow) {
    let log = std::rc::Rc::new(std::cell::RefCell::new(Log::default()));
    let changes = log.clone();
    let weak = window.as_weak();
    window.global::<PagesBridge>().on_observe(move || {
        if let Some(window) = weak.upgrade() {
            changes.borrow_mut().observe(&window);
        }
    });
    let weak = window.as_weak();
    window.global::<PagesBridge>().on_save_log(move || {
        if let Some(window) = weak.upgrade() {
            log.borrow_mut().observe(&window);
            let text = log.borrow().text();
            Export::Log.start(&window, text);
        }
    });
    let weak = window.as_weak();
    window.global::<PagesBridge>().on_save_report(move || {
        if let Some(window) = weak.upgrade() {
            Export::Report.start(&window, window.get_repair().report.to_string());
        }
    });
}

pub(super) fn update(window: &CrownWindow, data: Option<&serde_json::Value>) {
    let bridge = window.global::<PagesBridge>();
    bridge.set_repair_enabled(
        data.and_then(|d| d["enabled"].as_bool())
            .unwrap_or_default(),
    );
    let Some(data) = data else {
        bridge.set_repair_lines(Default::default());
        bridge.set_repair_summary(Default::default());
        return;
    };
    let (lines, summary) =
        repair::project(data, window.get_language_index() == 0, &bridge.get_stage());
    bridge.set_repair_summary(summary);
    if !bridge.get_repair_lines().iter().eq(lines.iter().cloned()) {
        bridge.set_repair_lines(std::rc::Rc::new(slint::VecModel::from(lines)).into());
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn log_rejects_free_text_and_bounds_history() {
        let mut log = Log::default();
        for n in 0..200 {
            for _ in 0..2 {
                log.push(
                    n % 2 == 0,
                    false,
                    "proxy\nprivate",
                    ["ok", "fail", "private", "warn", "private"],
                );
            }
        }
        let text = log.text();
        assert_eq!(text.lines().count(), 129);
        assert!(text.contains("vpn=ok proxy=fail firewall=- subscription=warn path=-"));
        assert!(!text.contains("private"));
        assert!(!text.contains("repair=proxy"));
    }
}
