//! Atomic snapshots for catalogs that exceed one v2 line.
//! Only the pipe reader assembles a transaction. The window receives one
//! complete update or a reference to its last committed list.
use crate::protocol::{self, PROTOCOL_VERSION, ProtocolError, Server, State};
use std::io::BufRead;

pub const VERSION: u64 = 4;
const MAX_ROWS: usize = 32768;
const PART_ROWS: usize = 48;

#[derive(serde::Deserialize)]
#[serde(deny_unknown_fields)]
struct Packet {
    version: u64,
    revision: u64,
    list: u64,
    count: usize,
    offset: Option<usize>,
    rows: Option<Vec<Server>>,
    state: Option<State>,
    flags: Option<Flags>,
    inbox: Option<Inbox>,
    repair: Option<Repair>,
    source: Option<Source>,
}

// Position is bound to the exact list revision on this pipe. Go owns
// both the choice and the set of actions, including locked states.
#[derive(serde::Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Flags {
    selected: usize,
    selectable: Vec<u32>,
}

impl Flags {
    fn enabled(&self, index: usize) -> bool {
        self.selectable[index / 32] & (1u32 << (index % 32)) != 0
    }

    fn valid(&self, count: usize) -> bool {
        self.selectable.len() == count.div_ceil(32)
            && self.selected <= count
            && (self.selected == 0 || !self.enabled(self.selected - 1))
            && (count.is_multiple_of(32) || self.selectable[count / 32] >> (count % 32) == 0)
    }

    pub fn apply(&self, rows: &mut [Server]) -> Result<(), ProtocolError> {
        if !self.valid(rows.len()) {
            return Err(invalid());
        }
        for (i, row) in rows.iter_mut().enumerate() {
            row.selected = i + 1 == self.selected;
            row.selectable = self.enabled(i);
        }
        Ok(())
    }
}

pub enum Update {
    Full,
    Reuse,
    Flags(Flags),
}

#[derive(serde::Deserialize, Copy, Clone, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
enum Rejected {
    Invalid,
    Full,
}

#[derive(serde::Deserialize, Clone, Copy, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
enum Stage {
    Checking,
    Adapters,
    Port,
    Rules,
    Recheck,
    Verifying,
    Stopping,
    Stopped,
    Busy,
    Proxy,
    Conflict,
    Firewall,
    Unknown,
    Clear,
    Failed,
    Fixed,
}

#[derive(serde::Deserialize, Clone, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct Repair {
    pub id: u64,
    status: Stage,
    #[serde(default)]
    conflict: bool,
    #[serde(default)]
    firewall: bool,
    #[serde(default)]
    proxy: bool,
    #[serde(default)]
    next: u16,
    #[serde(default)]
    report: String,
}
impl Repair {
    fn running(&self) -> bool {
        matches!(
            self.status,
            Stage::Checking
                | Stage::Adapters
                | Stage::Port
                | Stage::Rules
                | Stage::Recheck
                | Stage::Verifying
                | Stage::Stopping
        )
    }
    fn has_report(&self) -> bool {
        !self.running() && !matches!(self.status, Stage::Stopped | Stage::Failed)
    }
    fn valid(&self, s: &State) -> bool {
        self.id > 0
            && self.id <= i64::MAX as u64
            && s.port > 0
            && s.scope != protocol::Scope::Proxy
            && (self.next == 0
                || (self.status == Stage::Busy
                    && (2080..=2095).contains(&self.next)
                    && self.next != s.port))
            && (self.report.is_empty()
                || (self.has_report()
                    && self.report.len() <= 8192
                    && !self.report.chars().any(|c| c.is_control() && c != '\n')))
    }
}

#[derive(serde::Deserialize, Default, Clone, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct Inbox {
    #[serde(skip)]
    pub repair: Option<Repair>,
    #[serde(skip)]
    pub source: Option<Source>,
    pub question: u64,
    count: u8,
    rejected: Option<Rejected>,
}

impl Inbox {
    pub fn repair_panel(
        &self,
        lang: crate::view::Lang,
        state: Option<&State>,
    ) -> crate::ui::RepairPanel {
        let Some(s) = state.filter(|s| s.scope != protocol::Scope::Proxy && s.port != 0) else {
            return Default::default();
        };
        let tr = |ru, en| lang.tr(ru, en);
        let mut panel = crate::ui::RepairPanel {
            title: tr("Починка", "Repair").into(),
            hint: tr(
                "Локальная проверка не запускает VPN и не меняет настройки системы.",
                "Checks this device without starting the VPN or changing system settings.",
            )
            .into(),
            check: tr("Проверить", "Check device").into(),
            ..Default::default()
        };
        let Some(r) = &self.repair else { return panel };
        panel.running = r.running();
        if panel.running {
            panel.check = tr("Остановить", "Stop").into();
        }
        panel.hint = match r.status {
            Stage::Checking => tr("Запускаем проверку…", "Starting checks…"),
            Stage::Adapters => tr("Проверяем другие VPN…", "Checking for other VPNs…"),
            Stage::Port => tr("Проверяем прокси и порт…", "Checking the proxy and port…"),
            Stage::Rules => tr("Проверяем брандмауэр…", "Checking the firewall…"),
            Stage::Recheck | Stage::Verifying => {
                tr("Проверяем новый порт…", "Verifying the new port…")
            }
            Stage::Stopping => tr("Останавливаем…", "Stopping…"),
            Stage::Stopped => tr(
                "Проверка остановлена. Настройки сохранены без изменений.",
                "Check stopped. Settings are unchanged.",
            ),
            Stage::Busy if r.next != 0 => tr(
                "Порт занят. После смены обновите порт в программах с ручной настройкой.",
                "Port in use. After changing it, update apps that use a manual proxy.",
            ),
            Stage::Busy => tr(
                "Порт занят. Закройте другую программу и повторите проверку.",
                "Port in use. Close the other app and check again.",
            ),
            Stage::Proxy => tr(
                "Проверьте системный прокси. Его настройки не изменились.",
                "Review your system proxy. Its settings are unchanged.",
            ),
            Stage::Conflict => tr(
                "Найден другой VPN или прокси-клиент. Проверьте его настройки.",
                "Another VPN or proxy client was detected. Review its settings.",
            ),
            Stage::Firewall => tr(
                "Проверьте правила брандмауэра для Crown.",
                "Review the firewall rules for Crown.",
            ),
            Stage::Unknown => tr(
                "Причина неясна. Посмотрите отчёт о локальных проверках.",
                "Cause unknown. Review the local checks in the report.",
            ),
            Stage::Clear => tr(
                "Локальная причина не найдена. Сеть и серверы не проверялись.",
                "No local cause found. Network and servers were not tested.",
            ),
            Stage::Failed => tr(
                "Не удалось завершить проверку. Повторите её.",
                "Check incomplete. Try again.",
            ),
            Stage::Fixed => tr(
                "Порт изменён. Проверьте подключение и ручные настройки прокси.",
                "Port changed. Test the connection and update any manual proxy settings.",
            ),
        }
        .into();
        let mut detail = panel.hint.to_string();
        if r.conflict && r.status != Stage::Conflict {
            detail.push_str(tr(
                " Обнаружен другой VPN или прокси-клиент. Проверьте его настройки.",
                " Another VPN or proxy client was detected. Review its settings.",
            ));
        }
        if r.firewall && r.status != Stage::Firewall {
            detail.push_str(tr(
                " Проверьте правила брандмауэра.",
                " Review the firewall rules.",
            ));
        }
        if r.proxy && r.status != Stage::Proxy {
            detail.push_str(tr(
                " Проверьте системный прокси.",
                " Review your system proxy.",
            ));
        }
        panel.hint = detail.into();
        if r.next != 0 {
            panel.fix = format!(
                "{} {} → {}",
                tr("Сменить порт", "Change port"),
                s.port,
                r.next
            )
            .into();
        }
        if r.has_report() {
            panel.show_report = if r.report.is_empty() {
                tr("Открыть отчёт", "View report")
            } else {
                tr("Закрыть отчёт", "Hide report")
            }
            .into();
        }
        panel.report = r.report.as_str().into();
        panel
    }

    fn valid(&self, state: &State) -> bool {
        self.source.as_ref().is_none_or(|s| s.valid(state))
            && self.repair.as_ref().is_none_or(|r| r.valid(state))
            && self.count <= 8
            && self.question <= i64::MAX as u64
            && ((self.question == 0) == state.pending.is_empty())
            && (self.question == 0 || self.count > 0)
    }

    pub fn label(&self, lang: crate::view::Lang) -> String {
        let mut line = if self.question != 0 {
            format!("{} №{}", lang.tr("Запрос", "Request"), self.question)
        } else {
            String::new()
        };
        let waiting = self.count.saturating_sub(u8::from(self.question != 0));
        if waiting != 0 {
            if !line.is_empty() {
                line.push_str(" · ");
            }
            line.push_str(&format!("{} {}", lang.tr("В очереди", "Queued"), waiting));
        }
        if let Some(reason) = self.rejected {
            if !line.is_empty() {
                line.push_str(" · ");
            }
            line.push_str(match reason {
                Rejected::Full => lang.tr(
                    "Очередь заполнена. Повторите ссылку позже.",
                    "Queue full. Open the link again later.",
                ),
                Rejected::Invalid => lang.tr("Ссылка отклонена", "Link rejected"),
            });
        }
        line
    }
}

#[derive(Default)]
pub struct Reader {
    pub inbox: Inbox,
    revision: u64,
    list: u64,
    count: usize,
}

fn invalid() -> ProtocolError {
    ProtocolError::Json("incomplete or inconsistent server list".into())
}

impl Reader {
    // Return one atomic event, even when the list spans many lines.
    pub fn next(
        &mut self,
        input: &mut impl BufRead,
        buf: &mut Vec<u8>,
    ) -> Result<Option<(State, Update)>, ProtocolError> {
        let mut rows = Vec::new();
        let mut pending = None;
        loop {
            if !protocol::read_line(input, buf)? {
                return if pending.is_some() {
                    Err(ProtocolError::Unterminated)
                } else {
                    Ok(None)
                };
            }
            if buf.first() != Some(&b'{') {
                return Err(invalid());
            }
            let p: Packet = serde_json::from_slice(buf).map_err(|_| invalid())?;
            if p.version != VERSION
                || p.revision <= self.revision
                || p.list == 0
                || p.count > MAX_ROWS
                || pending.is_some_and(|id| id != (p.revision, p.count))
            {
                return Err(invalid());
            }
            match (p.rows, p.offset, p.state) {
                (Some(part), Some(offset), None) => {
                    if p.inbox.is_some()
                        || p.repair.is_some()
                        || p.source.is_some()
                        || p.flags.is_some()
                        || p.list != p.revision
                        || rows.len() != offset
                        || offset >= p.count
                        || part.len() != PART_ROWS.min(p.count - offset)
                    {
                        return Err(invalid());
                    }
                    if pending.is_none() {
                        pending = Some((p.revision, p.count));
                        rows.reserve(p.count);
                    }
                    rows.extend(part);
                }
                (None, None, Some(mut state)) => {
                    let mut inbox = p.inbox.unwrap_or_default();
                    inbox.repair = p.repair;
                    inbox.source = p.source;
                    if !inbox.valid(&state)
                        || state.revision != p.revision
                        || state.version != PROTOCOL_VERSION
                        || !state.servers.is_empty()
                    {
                        return Err(invalid());
                    }
                    let update = if p.count == 0 {
                        // First run can start empty and import a large list on
                        // this same pipe. An empty commit is never a reference.
                        if p.list != p.revision || p.flags.is_some() {
                            return Err(invalid());
                        }
                        Update::Full
                    } else if pending.is_none() {
                        if (self.list, self.count) != (p.list, p.count) {
                            return Err(invalid());
                        }
                        match p.flags {
                            Some(f) if f.valid(p.count) => Update::Flags(f),
                            Some(_) => return Err(invalid()),
                            None => Update::Reuse,
                        }
                    } else {
                        if p.flags.is_some() || p.list != p.revision || rows.len() != p.count {
                            return Err(invalid());
                        }
                        Update::Full
                    };
                    self.inbox = inbox;
                    self.revision = p.revision;
                    self.list = p.list;
                    self.count = p.count;
                    state.servers = rows;
                    return Ok(Some((state, update)));
                }
                _ => return Err(invalid()),
            }
        }
    }
}

// An optional, single subscription page on the v4 private library pipe.
// The owner retains all group IDs and addresses.
#[derive(serde::Deserialize, Clone, Copy, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
enum Availability {
    None,
    Unavailable,
    Blocked,
    Refresh,
    Running,
    Stopping,
}

#[derive(serde::Deserialize, Clone, Copy, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
enum ResultLabel {
    Failed,
    Limit,
    Empty,
    Updated,
    Cancelled,
}

#[derive(serde::Deserialize, Clone, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct Source {
    pub id: u64,
    position: usize,
    count: usize,
    action: Availability,
    #[serde(default)]
    host: String,
    #[serde(default)]
    records: usize,
    #[serde(default)]
    updated: String,
    #[serde(default)]
    expires: String,
    used: Option<u64>,
    #[serde(default)]
    total: u64,
    notice: Option<ResultLabel>,
}

fn timestamp(s: &str) -> bool {
    s.is_empty()
        || (s.len() == 16
            && s.bytes().enumerate().all(|(i, b)| match i {
                4 | 7 => b == b'-',
                10 => b == b' ',
                13 => b == b':',
                _ => b.is_ascii_digit(),
            }))
}

impl Source {
    fn valid(&self, s: &State) -> bool {
        if self.id == 0 || self.id > i64::MAX as u64 || !s.visible || !s.pending.is_empty() {
            return false;
        }
        if matches!(self.action, Availability::None | Availability::Unavailable) {
            return self.count == 0
                && self.position == 0
                && self.host.is_empty()
                && self.records == 0
                && self.notice.is_none()
                && self.updated.is_empty()
                && self.expires.is_empty()
                && self.used.is_none()
                && self.total == 0;
        }
        self.position > 0
            && self.position <= self.count
            && self.records <= MAX_ROWS
            && (self.used.is_some() || self.total == 0)
            && self.host.len() <= 255
            && (self.action == Availability::Blocked || !self.host.is_empty())
            && !self
                .host
                .chars()
                .any(|c| c.is_control() || c.is_whitespace() || "/?#@".contains(c))
            && timestamp(&self.updated)
            && timestamp(&self.expires)
    }
}

fn amount(n: u64, lang: crate::view::Lang) -> String {
    let units = if lang == crate::view::Lang::En {
        ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"]
    } else {
        ["Б", "КиБ", "МиБ", "ГиБ", "ТиБ", "ПиБ", "ЭиБ"]
    };
    let mut i = 0;
    let mut value = n as f64;
    while value >= 1024.0 && i < units.len() - 1 {
        i += 1;
        value /= 1024.0;
    }
    if i == 0 {
        format!("{n} {}", units[0])
    } else {
        format!("{value:.2} {}", units[i])
    }
}

impl Inbox {
    pub fn source_panel(&self, lang: crate::view::Lang) -> crate::ui::SourcePanel {
        let Some(v) = &self.source else {
            return Default::default();
        };
        let tr = |ru, en| lang.tr(ru, en);
        let title = tr("Подписки", "Subscriptions");
        let mut panel = crate::ui::SourcePanel {
            title: title.into(),
            ..Default::default()
        };
        if v.count == 0 {
            panel.message = match v.action {
                Availability::None => tr(
                    "Нет сохранённых подписок. Добавьте ссылку на Главной.",
                    "No saved subscriptions. Add a link on Home.",
                ),
                _ => tr(
                    "Не удалось прочитать список подписок.",
                    "Could not read the subscription list.",
                ),
            }
            .into();
            return panel;
        }
        let date = |s: &str| {
            if s.is_empty() {
                "—".to_owned()
            } else {
                format!("{s} UTC")
            }
        };
        panel.title = format!("{title}   {} / {}", v.position, v.count).into();
        panel.provider = tr("Поставщик", "Provider").into();
        panel.host = if v.host.is_empty() { "—" } else { &v.host }.into();
        panel.count_label = tr("Записи", "Entries").into();
        panel.entries = v.records.to_string().into();
        panel.traffic = tr("Использовано", "Used").into();
        panel.usage = match v.used {
            None => "—".to_owned(),
            Some(used) if v.total == 0 => amount(used, lang),
            Some(used) => format!("{} / {}", amount(used, lang), amount(v.total, lang)),
        }
        .into();
        panel.expiry = tr("Действует до", "Expires").into();
        panel.until = date(&v.expires).into();
        panel.last = tr("Обновлено", "Updated").into();
        panel.time = date(&v.updated).into();
        let active = matches!(v.action, Availability::Running | Availability::Stopping);
        if !active && v.position > 1 {
            panel.prev = tr("Назад", "Previous").into();
        }
        if !active && v.position < v.count {
            panel.next = tr("Далее", "Next").into();
        }
        panel.can_refresh = v.action == Availability::Refresh;
        panel.can_stop = v.action == Availability::Running;
        panel.button = if active {
            tr("Отменить", "Cancel")
        } else {
            tr("Обновить", "Refresh")
        }
        .into();
        panel.message = match v.action {
            Availability::Blocked => tr(
                "Обновление доступно после отключения и завершения текущей операции.",
                "Refresh is available when disconnected and idle.",
            ),
            Availability::Running => tr("Обновляем подписку…", "Refreshing subscription…"),
            Availability::Stopping => tr("Отменяем обновление…", "Cancelling refresh…"),
            _ => match v.notice {
                Some(ResultLabel::Limit) => tr(
                    "Достигнут лимит устройств подписки.",
                    "Subscription device limit reached.",
                ),
                Some(ResultLabel::Failed) => tr(
                    "Обновление не удалось. Список сохранён.",
                    "Refresh failed. Your saved list is unchanged.",
                ),
                Some(ResultLabel::Empty) => tr(
                    "В ответе нет доступных серверов.",
                    "No usable servers in the response.",
                ),
                Some(ResultLabel::Cancelled) => tr("Обновление отменено.", "Refresh cancelled."),
                Some(ResultLabel::Updated) => tr("Подписка обновлена.", "Subscription updated."),
                None => "",
            },
        }
        .into();
        panel
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::{Value, json};
    use std::io::Cursor;

    fn messages() -> Vec<Value> {
        let mut row = json!({"id":"1","name":"Лондон","availability":"available","selected":false,"selectable":true});
        let mut first = Vec::new();
        for id in 1..=48 {
            row["id"] = json!(id.to_string());
            first.push(row.clone());
        }
        row["id"] = json!("49");
        let mut state = json!({"version":2,"revision":1,"visible":true,"phase":"ready","server":"","group":"","pending":"","error":"","seconds":0,"rx":0,"tx":0,"port":2081,"listen":"127.0.0.1","scope":"proxy","servers":[]});
        let mut packets = vec![
            json!({"version":4,"revision":1,"list":1,"count":49,"offset":0,"rows":first}),
            json!({"version":4,"revision":1,"list":1,"count":49,"offset":48,"rows":[row]}),
            json!({"version":4,"revision":1,"list":1,"count":49,"state":state}),
        ];
        state["revision"] = json!(2);
        state["seconds"] = json!(22);
        packets.push(json!({"version":4,"revision":2,"list":1,"count":49,"state":state}));
        packets
    }
    fn pipe(v: &[Value]) -> Cursor<Vec<u8>> {
        let mut b = Vec::new();
        for line in v {
            serde_json::to_writer(&mut b, line).unwrap();
            b.push(b'\n');
        }
        Cursor::new(b)
    }
    #[test]
    fn prompts_belong_to_atomic_commits() {
        let mut batch = messages();
        batch[2]["state"]["pending"] = json!("same.test");
        batch[2]["inbox"] = json!({"question":7,"count":8,"rejected":"full"});
        let mut reader = Reader::default();
        let mut buf = vec![];
        let mut input = pipe(&batch);
        reader.next(&mut input, &mut buf).unwrap().unwrap();
        assert_eq!(reader.inbox.question, 7);
        let hint = reader.inbox.label(crate::view::Lang::En);
        assert!(hint.contains("Queued 7") && hint.contains("Queue full"));
        reader.next(&mut input, &mut buf).unwrap().unwrap();
        assert!(reader.inbox.label(crate::view::Lang::Ru).is_empty());
        for bad in [
            json!({"question":7,"count":9}),
            json!({"question":0,"count":1}),
            json!({"question":7,"count":0}),
            json!({"question":7,"count":1,"url":"secret"}),
            Value::Null,
        ] {
            batch[2]["inbox"] = bad;
            assert!(Reader::default().next(&mut pipe(&batch), &mut buf).is_err());
        }
        batch[2]["inbox"] = json!({"question":7,"count":1});
        batch[0]["inbox"] = batch[2]["inbox"].clone();
        assert!(Reader::default().next(&mut pipe(&batch), &mut buf).is_err());
    }

    #[test]
    fn commits_once_then_reuses_only_on_same_pipe() {
        let v = messages();
        let mut input = pipe(&v);
        let mut reader = Reader::default();
        let mut buf = vec![];
        let (s, reuse) = reader.next(&mut input, &mut buf).unwrap().unwrap();
        assert!(matches!(reuse, Update::Full));
        assert_eq!(s.servers.len(), 49);
        assert_eq!(s.servers[48].id, "49");
        let (s, reuse) = reader.next(&mut input, &mut buf).unwrap().unwrap();
        assert!(matches!(reuse, Update::Reuse) && s.servers.is_empty() && s.seconds == 22);
        assert!(reader.next(&mut input, &mut buf).unwrap().is_none());
        assert!(reader.next(&mut pipe(&v[3..]), &mut buf).is_err());
        assert!(
            Reader::default()
                .next(&mut pipe(&v[3..]), &mut buf)
                .is_err()
        );
    }
    #[test]
    fn empty_commit_discards_previous_rows_and_forbids_stale_references() {
        let v = messages();
        let mut empty = v[3].clone();
        empty["count"] = json!(0);
        empty["list"] = json!(2);
        empty["state"]["phase"] = json!("empty");
        let mut input = pipe(&[v[0].clone(), v[1].clone(), v[2].clone(), empty.clone()]);
        let mut reader = Reader::default();
        let mut buf = vec![];
        reader.next(&mut input, &mut buf).unwrap().unwrap();
        let (s, update) = reader.next(&mut input, &mut buf).unwrap().unwrap();
        assert!(matches!(update, Update::Full) && s.servers.is_empty());
        let mut stale = v[3].clone();
        stale["revision"] = json!(3);
        stale["state"]["revision"] = json!(3);
        assert!(reader.next(&mut pipe(&[stale]), &mut buf).is_err());
        empty["list"] = json!(1);
        assert!(
            Reader::default()
                .next(&mut pipe(&[empty]), &mut buf)
                .is_err()
        );
    }

    #[test]
    fn no_partial_publish_or_cross_revision_mix() {
        let v = messages();
        let mut buf = vec![];
        for range in [&v[..1], &v[..2], &v[1..], &v[2..]] {
            assert!(Reader::default().next(&mut pipe(range), &mut buf).is_err());
        }
        for (index, key, bad) in [
            (0, "count", json!(32769)),
            (0, "rows", json!([])),
            (0, "extra", json!(1)),
            (1, "revision", json!(2)),
            (1, "count", json!(50)),
            (1, "offset", json!(47)),
            (1, "list", json!(4)),
            (2, "version", json!(2)),
            (2, "offset", json!(0)),
            (2, "revision", json!(3)),
            (2, "list", json!(2)),
            (2, "count", json!(48)),
            (3, "count", json!(52)),
            (3, "list", json!(2)),
        ] {
            let mut input = v.clone();
            input[index][key] = bad;
            let mut input = pipe(&input);
            let mut reader = Reader::default();
            if index == 3 {
                reader.next(&mut input, &mut buf).unwrap().unwrap();
            }
            assert!(reader.next(&mut input, &mut buf).is_err(), "{index} {key}");
        }
    }

    #[test]
    fn flags_only_update_a_committed_list() {
        let mut v = messages();
        v[3]["flags"] = json!({"selected":49,"selectable":[4294967295u32,65535]});
        let mut input = pipe(&v);
        let mut reader = Reader::default();
        let mut buf = Vec::new();
        let (mut original, _) = reader.next(&mut input, &mut buf).unwrap().unwrap();
        let (_, Update::Flags(flags)) = reader.next(&mut input, &mut buf).unwrap().unwrap() else {
            panic!("flags missing")
        };
        flags.apply(&mut original.servers).unwrap();
        for (i, s) in original.servers.iter().enumerate() {
            assert_eq!(s.selected, i == 48);
            assert_eq!(s.selectable, i != 48);
        }
        for (at, value) in [
            (0, json!({"selected":0,"selectable":[0,0]})),
            (2, json!({"selected":0,"selectable":[0,0]})),
            (3, json!({"selected":1,"selectable":[1,0]})),
            (3, json!({"selected":50,"selectable":[0,0]})),
            (3, json!({"selected":0,"selectable":[0,131072]})),
            (3, json!({"selected":0,"selectable":[0]})),
        ] {
            let mut bad = messages();
            bad[at]["flags"] = value;
            let mut input = pipe(&bad);
            let mut reader = Reader::default();
            if at == 3 {
                reader.next(&mut input, &mut buf).unwrap().unwrap();
            }
            assert!(reader.next(&mut input, &mut buf).is_err());
        }
    }
    #[test]
    fn repair_is_bound_to_one_private_snapshot() {
        use crate::view::Lang;
        let mut batch = messages();
        batch[2]["repair"] = json!({"id":4,"status":"busy","next":2082,"conflict":true});
        let mut buf = vec![];
        assert!(Reader::default().next(&mut pipe(&batch), &mut buf).is_err());
        batch[2]["state"]["scope"] = json!("manual");
        let mut reader = Reader::default();
        let mut input = pipe(&batch);
        let (state, _) = reader.next(&mut input, &mut buf).unwrap().unwrap();
        for lang in [Lang::En, Lang::Ru] {
            let v = reader.inbox.repair_panel(lang, Some(&state));
            assert!(v.hint.contains("VPN"));
            assert!(v.fix.contains("2081 → 2082") && !v.running && !v.show_report.is_empty());
        }
        reader.next(&mut input, &mut buf).unwrap().unwrap();
        assert!(reader.inbox.repair.is_none());
        for bad in [
            json!({"id":0,"status":"clear"}),
            json!({"id":1,"status":"fixed","next":2082}),
            json!({"id":1,"status":"busy","next":2081}),
            json!({"id":1,"status":"busy","next":3010}),
            json!({"id":1,"status":"checking","report":"no"}),
            json!({"id":1,"status":"unknown","report":"\u{1b}"}),
            json!({"id":1,"status":"unknown","secret":"no"}),
        ] {
            batch[2]["repair"] = bad;
            assert!(Reader::default().next(&mut pipe(&batch), &mut buf).is_err());
        }
        batch[0]["repair"] = json!({"id":1,"status":"adapters"});
        batch[2]["repair"] = Value::Null;
        assert!(Reader::default().next(&mut pipe(&batch), &mut buf).is_err());
    }
    #[test]
    fn subscription_is_one_atomic_page() {
        let mut batch = messages();
        let card = json!({"id":8,"position":1,"count":2,"host":"same.test","records":48,"used":4194304,"total":1073741824,"updated":"2026-03-04 01:02","action":"refresh","notice":"updated"});
        batch[2]["source"] = card.clone();
        let mut reader = Reader::default();
        let mut buf = vec![];
        let mut input = pipe(&batch);
        reader.next(&mut input, &mut buf).unwrap().unwrap();
        for lang in [crate::view::Lang::En, crate::view::Lang::Ru] {
            let page = reader.inbox.source_panel(lang);
            assert!(page.can_refresh && !page.can_stop);
            assert_eq!(page.host, "same.test");
            assert!(page.prev.is_empty() && !page.next.is_empty());
            assert!(page.time.ends_with("UTC"));
            assert!(page.usage.starts_with("4.00") && page.usage.contains("1.00"));
        }
        reader.next(&mut input, &mut buf).unwrap().unwrap();
        assert!(reader.inbox.source.is_none());
        for (field, bad) in [
            ("id", json!(0)),
            ("position", json!(3)),
            ("host", json!("private.test?token=x")),
            ("updated", json!("hidden")),
            ("url", json!("https://hidden")),
            ("action", json!("select")),
        ] {
            let mut messages = batch.clone();
            messages[2]["source"][field] = bad;
            assert!(
                Reader::default()
                    .next(&mut pipe(&messages), &mut buf)
                    .is_err()
            );
        }
        batch[0]["source"] = card;
        assert!(Reader::default().next(&mut pipe(&batch), &mut buf).is_err());
    }
}
