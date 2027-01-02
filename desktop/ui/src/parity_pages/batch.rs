//! Batch eligibility and progress come only from the owner. Never infer a
//! subscription from its position, a server id, a URL or an import result.
use super::cards;
use crate::ui::{CrownWindow, PageRow, PagesBridge};
use crate::view::Lang;
use serde::Deserialize;
use serde_json::Value;
use slint::ComponentHandle;
use std::collections::HashSet;

#[derive(Default, Deserialize)]
#[serde(deny_unknown_fields)]
struct Batch {
    state: String,
    total: u64,
    skipped: u64,
    updated: u64,
    failed: u64,
    #[serde(default)]
    failed_ids: Vec<String>,
    #[serde(default)]
    start: String,
    #[serde(default)]
    cancel: String,
}

impl Batch {
    // Decode separately so an invalid optional batch never discards the
    // individual subscription controls or any other page data.
    fn read(value: Option<&Value>, revision: &str) -> Self {
        let Some(value) = value else {
            return Self::default();
        };
        if let Ok(batch) = Self::deserialize(value)
            && batch.valid(revision)
        {
            return batch;
        }
        Self {
            state: "unavailable".into(),
            ..Self::default()
        }
    }

    fn valid(&self, revision: &str) -> bool {
        let Some(done) = self.updated.checked_add(self.failed) else {
            return false;
        };
        if done > self.total
            || self.failed_ids.len() as u64 > self.failed
            || !cards::valid_revision(revision)
        {
            return false;
        }
        let mut ids = HashSet::new();
        if self
            .failed_ids
            .iter()
            .any(|id| !cards::handle(id) || !ids.insert(id))
            || (!self.start.is_empty()
                && (!cards::handle(&self.start) || ids.contains(&self.start)))
            || (!self.cancel.is_empty()
                && (!cards::handle(&self.cancel) || ids.contains(&self.cancel)))
        {
            return false;
        }
        let can_cancel = !self.cancel.is_empty();
        if can_cancel != (self.state == "running")
            || (!self.start.is_empty()
                && !matches!(
                    self.state.as_str(),
                    "ready" | "updated" | "partial" | "failed" | "cancelled"
                ))
        {
            return false;
        }
        match self.state.as_str() {
            "empty" => self.total == 0,
            "busy" | "unavailable" => done == 0,
            "ready" => self.total > 0 && done == 0 && !self.start.is_empty(),
            "running" | "stopping" => done < self.total,
            "updated" => self.total > 0 && self.updated == self.total,
            "partial" => self.updated > 0 && self.failed > 0 && done == self.total,
            "failed" => self.total > 0 && self.failed == self.total,
            "cancelled" | "interrupted" => self.total > 0,
            _ => false,
        }
    }

    fn describe(&self, lang: Lang) -> (&'static str, String) {
        let t = |ru, en| lang.tr(ru, en);
        let title = match self.state.as_str() {
            "" => return ("", String::new()),
            "empty" => t(
                "Нет доступных для обновления подписок",
                "No eligible subscriptions",
            ),
            "unavailable" => {
                return (
                    t(
                        "Обновление подписок недоступно",
                        "Subscription updates unavailable",
                    ),
                    String::new(),
                );
            }
            "busy" => t(
                "Обновление пока недоступно",
                "Updates temporarily unavailable",
            ),
            "ready" => t("Подписки", "Subscriptions"),
            "running" => t("Обновляем подписки…", "Updating subscriptions…"),
            "stopping" => t("Останавливаем обновление…", "Stopping updates…"),
            "updated" => t("Подписки обновлены", "Subscriptions updated"),
            "partial" => t("Обновлена часть подписок", "Some subscriptions updated"),
            "failed" => t(
                "Не удалось обновить подписки",
                "Subscription updates failed",
            ),
            "cancelled" => t("Обновление отменено", "Update cancelled"),
            _ => t("Обновление прервано", "Update interrupted"),
        };
        let done = self.updated + self.failed;
        let mut counts = if matches!(self.state.as_str(), "empty" | "ready" | "busy") {
            format!("{} {}", t("К обновлению", "Eligible"), self.total)
        } else {
            format!(
                "{} {} {} {} · {} {} · {} {} · {} {}",
                t("Обработано", "Completed"),
                done,
                t("из", "of"),
                self.total,
                t("Обновлено", "Updated"),
                self.updated,
                t("Ошибок", "Failed"),
                self.failed,
                t("Не завершено", "Unfinished"),
                self.total - done
            )
        };
        counts.push_str(&format!(
            " · {} {}",
            t("Пропущено", "Skipped"),
            self.skipped
        ));
        (title, counts)
    }

    // Only mark unique, currently visible subscription cards. The owner
    // may omit failed_ids entirely to keep the stream header bounded.
    fn mark_failures(&self, rows: &mut [PageRow]) -> bool {
        if self.failed == 0 {
            return false;
        }
        if matches!(self.state.as_str(), "running" | "stopping") {
            return self.failed > self.failed_ids.len() as u64;
        }
        let ids: HashSet<_> = self.failed_ids.iter().map(String::as_str).collect();
        let mut seen = HashSet::new();
        let mut ambiguous = HashSet::new();
        for row in rows
            .iter()
            .filter(|r| r.kind == "subscription" && ids.contains(r.key.as_str()))
        {
            if !seen.insert(row.key.clone()) {
                ambiguous.insert(row.key.clone());
            }
        }
        for row in rows {
            row.failed_update = row.kind == "subscription"
                && seen.contains(&row.key)
                && !ambiguous.contains(&row.key);
        }
        self.failed > (seen.len() - ambiguous.len()) as u64
    }
}

pub(crate) fn dismiss_batch(window: &CrownWindow) {
    let b = window.global::<PagesBridge>();
    b.set_batch_epoch(b.get_batch_epoch().wrapping_add(1));
}

fn browser_open(w: &CrownWindow) -> bool {
    w.get_has_stream()
        && w.get_window_shown()
        && w.get_page() == 1
        && w.get_source().title.is_empty()
        && w.get_step() == 0
        && w.get_s().pending.is_empty()
        && !w.get_invalid_import()
}

pub(super) fn update(
    window: &CrownWindow,
    value: Option<&Value>,
    revision: &str,
    rows: &mut [PageRow],
) {
    let b = window.global::<PagesBridge>();
    let batch = Batch::read(value, revision);
    let lang = if window.get_language_index() == 0 {
        Lang::Ru
    } else {
        Lang::En
    };
    let (status, counts) = batch.describe(lang);
    let total = batch.total.to_string();
    let skipped = batch.skipped.to_string();
    // Invalidate synchronously, including a change and reversal before
    // Slint processes the next changed handler.
    if !browser_open(window)
        || b.get_card_revision() != revision
        || b.get_batch_start() != batch.start.as_str()
        || b.get_batch_cancel() != batch.cancel.as_str()
        || b.get_batch_total() != total.as_str()
        || b.get_batch_skipped() != skipped.as_str()
        || b.get_batch_status() != status
    {
        dismiss_batch(window);
    }
    b.set_batch_running(matches!(batch.state.as_str(), "running" | "stopping"));
    b.set_batch_missing(batch.mark_failures(rows));
    b.set_batch_status(status.into());
    b.set_batch_counts(counts.into());
    b.set_batch_total(total.into());
    b.set_batch_skipped(skipped.into());
    b.set_batch_start(batch.start.into());
    b.set_batch_cancel(batch.cancel.into());
}

#[derive(PartialEq)]
struct Ticket<'a> {
    id: &'a str,
    revision: &'a str,
    total: &'a str,
    epoch: i32,
}

fn command(action: &str, shown: Ticket<'_>, current: Ticket<'_>) -> Option<String> {
    if shown != current || !matches!(action, "refresh_all" | "cancel_all") {
        return None;
    }
    cards::request(action, shown.id, shown.revision, "")
}

pub(super) fn install(window: &CrownWindow) {
    let weak = window.as_weak();
    window
        .global::<PagesBridge>()
        .on_batch(move |action, id, revision, total, epoch| {
            let Some(window) = weak.upgrade().filter(browser_open) else {
                return;
            };
            let b = window.global::<PagesBridge>();
            let token = match action.as_str() {
                "refresh_all" => b.get_batch_start(),
                "cancel_all" => b.get_batch_cancel(),
                _ => return,
            };
            let shown = Ticket {
                id: &id,
                revision: &revision,
                total: &total,
                epoch,
            };
            let current = Ticket {
                id: &token,
                revision: &b.get_card_revision(),
                total: &b.get_batch_total(),
                epoch: b.get_batch_epoch(),
            };
            if let Some(message) = command(&action, shown, current) {
                dismiss_batch(&window);
                window.invoke_command(message.into());
            }
        });
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{client, link::Request, protocol::Action};
    use serde_json::json;

    const START: &str = "0011aabbccddeeff";
    const CANCEL: &str = "1122aabbccddeeff";
    const ONE: &str = "2233aabbccddeeff";
    const TWO: &str = "3344aabbccddeeff";

    fn read(v: Value) -> Batch {
        Batch::read(Some(&v), "7")
    }

    fn result(state: &str, total: u64, updated: u64, failed: u64) -> Value {
        json!({"state": state, "total": total, "skipped": 2, "updated": updated, "failed": failed})
    }

    fn source(id: &str) -> PageRow {
        PageRow {
            kind: "subscription".into(),
            key: id.into(),
            ..Default::default()
        }
    }

    #[test]
    fn large_rosters_and_omitted_failures_keep_exact_counts() {
        for total in [64, 65, 900, 16_384, 16_777_217] {
            let mut v = result("ready", total, 0, 0);
            v["start"] = json!(START);
            assert_eq!(read(v).start, START);
            let mut v = result("failed", total, 0, total);
            v["start"] = json!(TWO);
            let batch = read(v);
            assert_eq!(batch.start, TWO);
            assert_eq!(batch.failed, total);
            let mut rows = [source(ONE)];
            assert!(batch.mark_failures(&mut rows));
            assert!(!rows[0].failed_update);
            assert!(
                batch
                    .describe(Lang::Ru)
                    .1
                    .contains(&format!("Ошибок {total} · Не завершено 0 · Пропущено 2"))
            );
            assert!(batch.describe(Lang::En).1.contains(&format!(
                "Completed {total} of {total} · Updated 0 · Failed {total}"
            )));
        }
    }

    #[test]
    fn incomplete_failure_list_only_marks_matching_unique_subscription_cards() {
        let mut large = result("failed", 65, 0, 65);
        large["failed_ids"] = json!((0..65).map(|id| format!("{id:016x}")).collect::<Vec<_>>());
        let mut all: Vec<_> = (0..65).map(|id| source(&format!("{id:016x}"))).collect();
        assert!(!read(large).mark_failures(&mut all));
        assert!(all.iter().all(|row| row.failed_update));
        let mut v = result("partial", 65, 62, 3);
        v["failed_ids"] = json!([ONE, TWO]);
        let batch = read(v);
        let mut rows = [source(ONE), source(TWO), source(START)];
        rows[1].kind = "own".into();
        assert!(batch.mark_failures(&mut rows));
        assert_eq!(rows.map(|r| r.failed_update), [true, false, false]);
        assert_eq!(batch.failed, 3);
        assert!(batch.mark_failures(&mut []));
        let mut rows = [source(ONE), source(ONE)];
        assert!(batch.mark_failures(&mut rows));
        assert!(rows.iter().all(|r| !r.failed_update));
        let mut v = result("partial", 3, 2, 1);
        v["failed_ids"] = json!([ONE]);
        let mut rows = [source(TWO), source(ONE)];
        assert!(!read(v).mark_failures(&mut rows));
        assert_eq!(rows.map(|r| r.failed_update), [false, true]);
    }

    #[test]
    fn running_and_terminal_counts_are_independent_of_card_edit_and_import() {
        let mut v = result("running", 7, 3, 1);
        v["cancel"] = json!(CANCEL);
        v["failed_ids"] = json!([ONE]);
        let batch = read(v);
        assert_eq!(batch.cancel, CANCEL);
        assert!(batch.start.is_empty());
        let mut rows = [source(ONE)];
        assert!(!batch.mark_failures(&mut rows));
        assert!(!rows[0].failed_update);
        let mut running = result("running", 7, 3, 1);
        running["cancel"] = json!(CANCEL);
        assert!(read(running).mark_failures(&mut rows));
        for state in ["stopping", "interrupted", "cancelled"] {
            let batch = read(result(state, 7, 3, 1));
            assert_eq!(batch.state, state);
            assert!(batch.start.is_empty() && batch.cancel.is_empty());
            assert_eq!(
                batch.describe(Lang::En).1,
                "Completed 4 of 7 · Updated 3 · Failed 1 · Unfinished 3 · Skipped 2"
            );
        }
        for state in ["empty", "busy", "unavailable"] {
            let batch = read(result(state, 0, 0, 0));
            assert_eq!(batch.state, state);
            assert!(batch.start.is_empty() && batch.cancel.is_empty());
        }
        for (state, n) in [
            ("updated", 7),
            ("cancelled", 4),
            ("partial", 5),
            ("failed", 0),
        ] {
            let mut v = result(state, 7, n, 7 - n);
            v["start"] = json!(TWO);
            assert_eq!(read(v).start, TWO);
        }
    }

    #[test]
    fn invalid_optional_batch_never_authorizes_or_breaks_the_card_list() {
        assert_eq!(
            Batch::read(None, "7").describe(Lang::Ru),
            ("", String::new())
        );
        let mut good = result("partial", 3, 2, 1);
        good["start"] = json!(START);
        assert!(Batch::read(Some(&good), "07").start.is_empty());
        let mut invalid = vec![
            Value::Null,
            json!({}),
            result("ready", 3, 0, 0),
            result("running", 3, 0, 0),
            json!({"state":"running","total":3,"skipped":1,"updated":1,"failed":0,"start":START,"cancel":CANCEL}),
            json!({"state":"stopping","total":3,"skipped":1,"updated":1,"failed":0,"cancel":CANCEL}),
            json!({"state":"ready","total":3,"updated":0,"failed":0,"start":START}),
            result("empty", 1, 0, 0),
            result("updated", 3, 1, 2),
            result("partial", 3, 0, 3),
            result("failed", 3, 0, 1),
            result("cancelled", 2, 3, 0),
            result("interrupted", u64::MAX, u64::MAX, 1),
        ];
        for (key, bad) in [
            ("state", json!("unknown")),
            ("state", json!("stopping")),
            ("state", json!("busy")),
            ("total", json!(-1)),
            ("updated", json!(1.5)),
            ("failed", json!("1")),
            ("skipped", json!(false)),
            ("cancel", json!(CANCEL)),
            ("start", json!("0011AABBCCDDEEFF")),
            ("start", Value::Null),
            ("failed_ids", json!([ONE, TWO])),
            ("failed_ids", json!([START])),
            ("failed_ids", json!(["untrusted"])),
            ("failed_ids", Value::Null),
            ("url", json!("untrusted")),
        ] {
            let mut v = good.clone();
            v[key] = bad;
            invalid.push(v);
        }
        let mut duplicate = result("failed", 2, 0, 2);
        duplicate["failed_ids"] = json!([ONE, ONE]);
        invalid.push(duplicate);
        for val in invalid {
            let batch = Batch::read(Some(&val), "7");
            assert_eq!(batch.state, "unavailable", "{val}");
            assert!(batch.start.is_empty() && batch.cancel.is_empty());
            let cards: cards::Cards =
                serde_json::from_value(json!({"revision":"7","batch":val})).unwrap();
            assert_eq!(cards.revision, "7");
        }
    }

    #[test]
    fn commands_require_the_displayed_handle_revision_total_and_live_question() {
        let start = || Ticket {
            id: START,
            revision: "7",
            total: "65",
            epoch: 6,
        };
        let cancel = || Ticket {
            id: CANCEL,
            revision: "8",
            total: "65",
            epoch: 7,
        };
        for stale in [
            Ticket { id: TWO, ..start() },
            Ticket {
                revision: "8",
                ..start()
            },
            Ticket {
                total: "64",
                ..start()
            },
            Ticket {
                epoch: 7,
                ..start()
            },
        ] {
            assert!(command("refresh_all", start(), stale).is_none());
        }
        assert!(command("cancel_all", start(), cancel()).is_none());
        assert!(command("refresh_all", cancel(), start()).is_none());
        assert!(command("refresh", start(), start()).is_none());
        for (action, ticket) in [("refresh_all", start()), ("cancel_all", cancel())] {
            let mut card = json!({"action":action,"id":ticket.id,"revision":ticket.revision});
            let cmd = command(action, Ticket { ..ticket }, ticket).unwrap();
            assert_eq!(
                client::request(&cmd),
                Some(Request::Value(Action::Pages, json!({"card":card})))
            );
            card["name"] = json!("extra");
            assert!(!cards::valid_card(&card));
        }
    }
}
