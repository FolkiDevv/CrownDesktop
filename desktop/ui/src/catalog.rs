//! Atomic snapshots for catalogs that exceed one v2 line.
//! Only the pipe reader assembles a transaction. The window receives one
//! complete update or a reference to its last committed list.
use crate::client::quota_size;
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
    home: Option<Home>,
    telemetry: Option<serde_json::Value>,
    pages: Option<serde_json::Value>,
}

#[derive(serde::Deserialize, Default, Clone, PartialEq, Eq)]
#[serde(default, deny_unknown_fields)]
pub struct Home {
    pub language: String,
    pub theme: String,
    pub onboarded: bool,
    pub downloaded: u64,
    pub uploaded: u64,
    pub latency: u64,
    pub vm: bool,
    pub save_failed: bool,
}

// Externally tagged: exactly one key, separate from the catalog packet.
#[derive(serde::Deserialize, Debug, PartialEq)]
#[serde(rename_all = "lowercase", deny_unknown_fields)]
pub enum Frame {
    Game(serde_json::Value),
    Activate(u64),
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

#[derive(serde::Deserialize, Clone, Copy, PartialEq, Eq, Debug)]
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
        !self.running() && self.status != Stage::Failed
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
    #[serde(skip)]
    pub home: Option<Home>,
    #[serde(skip)]
    pub telemetry: Option<serde_json::Value>,
    #[serde(skip)]
    pub pages: Option<serde_json::Value>,
    pub welcome: Option<crate::welcome::Grant>,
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
        panel.status = format!("{:?}", r.status).to_ascii_lowercase().into();
        panel.conflict = r.conflict;
        panel.firewall = r.firewall;
        panel.proxy = r.proxy;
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

    // Older v4 readers require a known notice in the strict source object.
    // Details are optional and only refine the matching failure in this commit.
    fn refine_fetch_failures(&mut self, state: &mut State) {
        let Some(pages) = self.pages.as_ref() else {
            return;
        };
        if let Some(source) = self.source.as_mut()
            && source.notice == Some(ResultLabel::Failed)
            && pages["source_id"].as_u64() == Some(source.id)
            && let Some(reason) = ResultLabel::fetch_failure(&pages["source_failure"])
        {
            source.notice = Some(reason);
        }
        if state.phase == protocol::Phase::Failed
            && state.error == "Не удалось обновить подписку. Список серверов сохранён."
            && let Some(reason) = ResultLabel::fetch_failure(&pages["refresh_failure"])
        {
            state.error = format!(
                "{} Список серверов сохранён.",
                reason.plan_message(crate::view::Lang::Ru)
            );
        }
    }

    fn valid(&self, state: &State) -> bool {
        self.welcome.as_ref().is_none_or(|grant| {
            self.source.is_none()
                && self.repair.is_none()
                && self.rejected.is_none()
                && grant.valid(state, self.home.as_ref(), self.question, self.count)
        }) && self.source.as_ref().is_none_or(|s| s.valid(state))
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
    activation_enabled: bool,
    can_activate: bool,
    revision: u64,
    list: u64,
    count: usize,
}

fn invalid() -> ProtocolError {
    ProtocolError::Json("incomplete or inconsistent server list".into())
}

impl Reader {
    pub fn new(activation_enabled: bool) -> Self {
        Self {
            activation_enabled,
            ..Self::default()
        }
    }

    // Return one atomic event, even when the list spans many lines.
    #[cfg(test)]
    fn next(
        &mut self,
        input: &mut impl BufRead,
        buf: &mut Vec<u8>,
    ) -> Result<Option<(State, Update)>, ProtocolError> {
        self.read(input, buf, |_| {})
    }

    pub fn read(
        &mut self,
        input: &mut impl BufRead,
        buf: &mut Vec<u8>,
        mut on_frame: impl FnMut(Frame),
    ) -> Result<Option<(State, Update)>, ProtocolError> {
        let mut rows = Vec::new();
        let mut pending = None;
        loop {
            // Only the very next line may activate the last visible commit.
            let can_activate = std::mem::take(&mut self.can_activate);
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
            // Neither frame advances a catalog revision or splits a list.
            let p: Packet = match serde_json::from_slice(buf) {
                Ok(packet) => packet,
                Err(_) if pending.is_none() => {
                    let frame: Frame = serde_json::from_slice(buf).map_err(|_| invalid())?;
                    let valid = match &frame {
                        Frame::Game(game) => game.is_object(),
                        Frame::Activate(n) => can_activate && *n == self.revision,
                    };
                    if !valid {
                        return Err(invalid());
                    }
                    on_frame(frame);
                    continue;
                }
                Err(_) => return Err(invalid()),
            };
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
                    if p.home.is_some()
                        || p.telemetry.is_some()
                        || p.pages.is_some()
                        || p.inbox.is_some()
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
                    inbox.home = p.home;
                    inbox.telemetry = p.telemetry;
                    inbox.pages = p.pages;
                    inbox.repair = p.repair;
                    inbox.source = p.source;
                    if !inbox.valid(&state)
                        || (p.count != 0 && inbox.welcome.is_some())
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
                    inbox.refine_fetch_failures(&mut state);
                    self.inbox = inbox;
                    self.can_activate = self.activation_enabled && state.visible;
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

// v4 notices are JSON strings, never externally tagged objects such as {"low":null}.
#[derive(serde::Deserialize, Clone, Copy, PartialEq, Eq)]
#[serde(rename_all = "lowercase", variant_identifier)]
pub(crate) enum ResultLabel {
    Failed,
    Timeout,
    Incomplete,
    Limit,
    DeviceBlocked,
    DeviceRequired,
    Placeholders,
    Unsupported,
    Empty,
    Updated,
    Cancelled,
    Expired,
    Exhausted,
    Expiring,
    Low,
}

impl ResultLabel {
    pub(crate) fn fetch_failure(value: &serde_json::Value) -> Option<Self> {
        match value.as_str()? {
            "timeout" => Some(Self::Timeout),
            "incomplete" => Some(Self::Incomplete),
            _ => None,
        }
    }

    pub(crate) fn plan_message(self, lang: crate::view::Lang) -> &'static str {
        match self {
            Self::Failed => lang.tr(
                "Не удалось обновить подписку.",
                "Could not refresh the subscription.",
            ),
            Self::Timeout => lang.tr("Время ожидания ответа истекло.", "The request timed out."),
            Self::Incomplete => lang.tr("Получен неполный ответ.", "The response was incomplete."),
            Self::Empty => lang.tr(
                "В ответе нет доступных серверов.",
                "No usable servers in the response.",
            ),
            Self::Placeholders => lang.tr(
                "Провайдер прислал сообщение вместо рабочих серверов.",
                "The provider sent a message instead of working servers.",
            ),
            Self::Unsupported => lang.tr(
                "В ответе нет серверов с поддерживаемыми настройками.",
                "The response contains no servers with supported settings.",
            ),
            Self::Limit => lang.tr(
                "Достигнут лимит устройств подписки.",
                "Subscription device limit reached.",
            ),
            Self::DeviceBlocked => lang.tr(
                "Поставщик заблокировал это устройство.",
                "The provider blocked this device.",
            ),
            Self::DeviceRequired => lang.tr(
                "Поставщик требует идентификатор устройства (HWID).",
                "The provider requires a device ID (HWID).",
            ),
            Self::Expired => lang.tr("Срок подписки истёк.", "Subscription expired."),
            Self::Exhausted => lang.tr("Трафик закончился.", "Traffic quota used up."),
            Self::Expiring => lang.tr(
                "До конца подписки не более 3 дней.",
                "Subscription expires within 3 days.",
            ),
            Self::Low => lang.tr("Осталось мало трафика.", "Traffic quota is running low."),
            Self::Updated | Self::Cancelled => "",
        }
    }
}

pub(crate) fn expiry_label(notice: Option<ResultLabel>, lang: crate::view::Lang) -> &'static str {
    if notice == Some(ResultLabel::Expired) {
        lang.tr("Истекла", "Expired")
    } else {
        lang.tr("Действует до", "Expires")
    }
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

/// Validated facts for a single committed group. Never derive them from the
/// selected server, the current subscription card or the full catalog.
pub struct SubscriptionSummary {
    pub generation: i64,
    pub sole: bool,
    pub host: Option<String>,
    pub servers: u32,
    pub countries: Option<u32>,
    pub used: Option<u64>,
    pub total: Option<u64>,
    pub expires: Option<String>,
    pub auto: bool,
    pub refresh_hours: Option<u32>,
}

pub enum DownloadFailure {
    Limit,
    Forbidden,
    Timeout,
    Incomplete,
}

impl DownloadFailure {
    fn for_attempt(detail: &serde_json::Value, failed: &serde_json::Value) -> Option<Self> {
        if detail.as_object()?.len() != 3
            || detail["generation"] != failed["generation"]
            || detail["attempt"] != failed["attempt"]
        {
            return None;
        }
        match detail["reason"].as_str()? {
            "limit" => Some(Self::Limit),
            "forbidden" => Some(Self::Forbidden),
            "timeout" => Some(Self::Timeout),
            "incomplete" => Some(Self::Incomplete),
            _ => None,
        }
    }
}

pub enum Addition {
    DownloadFailed {
        attempt: i64,
        reason: Option<DownloadFailure>,
    },
    Subscription(SubscriptionSummary),
    Personal {
        servers: u32,
    },
}

fn generation(value: &serde_json::Value) -> Option<i64> {
    let text = value.as_str()?;
    let n = text.parse::<i64>().ok()?;
    (n > 0 && n.to_string() == text).then_some(n)
}

fn valid_expiry(s: &str) -> bool {
    if s.is_empty() || !timestamp(s) {
        return false;
    }
    // timestamp checked fixed-width ASCII digits and separators.
    let number = |part: &str| part.parse::<u32>().unwrap_or_default();
    let year = number(&s[..4]);
    let days = match number(&s[5..7]) {
        2 if year.is_multiple_of(400) || year.is_multiple_of(4) && !year.is_multiple_of(100) => 29,
        2 => 28,
        4 | 6 | 9 | 11 => 30,
        1 | 3 | 5 | 7 | 8 | 10 | 12 => 31,
        _ => return false,
    };
    year > 0
        && (1..=days).contains(&number(&s[8..10]))
        && number(&s[11..13]) < 24
        && number(&s[14..]) < 60
}

impl Inbox {
    pub fn library_generation(&self) -> Option<i64> {
        generation(&self.pages.as_ref()?["experience"]["revision"])
    }

    // Consume all event keys together, including on malformed or conflicting input.
    // These are optional events, never persistent page data or protocol errors.
    pub fn take_addition(&mut self) -> Option<Addition> {
        let pages = self.pages.as_mut()?.as_object_mut()?;
        let subscription = pages.remove("subscription_added");
        let personal = pages.remove("personal_added");
        let detail = pages.remove("add_failure_detail");
        if let Some(failed) = pages.remove("subscription_add_failed") {
            if subscription.is_some()
                || personal.is_some()
                || failed.as_object()?.len() != 2
                || self.library_generation()? != generation(&failed["generation"])?
            {
                return None;
            }
            return Some(Addition::DownloadFailed {
                attempt: generation(&failed["attempt"])?,
                reason: detail
                    .as_ref()
                    .and_then(|d| DownloadFailure::for_attempt(d, &failed)),
            });
        }
        let (value, personal) = match (subscription, personal) {
            (Some(value), None) => (value, false),
            (None, Some(value)) => (value, true),
            _ => return None,
        };
        let fields = value.as_object()?;
        let revision = generation(&value["generation"])?;
        let servers = u32::try_from(value["servers"].as_u64()?).ok()?;
        if self.library_generation() != Some(revision) || !(1..=MAX_ROWS as u32).contains(&servers)
        {
            return None;
        }
        if personal {
            return (fields.len() == 2).then_some(Addition::Personal { servers });
        }

        let mut result = SubscriptionSummary {
            generation: revision,
            sole: value["sole"].as_bool()?,
            servers,
            host: None,
            countries: None,
            used: None,
            total: None,
            expires: None,
            auto: false,
            refresh_hours: None,
        };
        for (key, field) in fields {
            match key.as_str() {
                "generation" | "sole" | "servers" => {}
                "host" => {
                    let host = field.as_str()?;
                    if host.is_empty()
                        || host.len() > 255
                        || !host
                            .bytes()
                            .all(|c| c.is_ascii_graphic() && !b"/?#@".contains(&c))
                    {
                        return None;
                    }
                    result.host = Some(host.to_owned());
                }
                "countries" => {
                    let n = u32::try_from(field.as_u64()?).ok()?;
                    if !(1..=servers.min(676)).contains(&n) {
                        return None;
                    }
                    result.countries = Some(n);
                }
                "used" => result.used = Some(field.as_u64()?),
                "total" => result.total = Some(field.as_u64()?),
                "expires" if valid_expiry(field.as_str()?) => {
                    result.expires = Some(field.as_str()?.to_owned())
                }
                "auto" if field.as_bool()? => result.auto = true,
                "refresh_hours" => {
                    let hours = u32::try_from(field.as_u64()?).ok()?;
                    if !(1..=8784).contains(&hours) {
                        return None;
                    }
                    result.refresh_hours = Some(hours);
                }
                _ => return None,
            }
        }
        (result.used.is_some() == result.total.is_some()).then_some(Addition::Subscription(result))
    }
}

impl Source {
    pub(crate) fn parameter_view(&self, state: &State) -> bool {
        self.action == Availability::Refresh && self.removable_view(state)
    }

    pub(crate) fn removable_view(&self, state: &State) -> bool {
        self.valid(state)
            && matches!(self.action, Availability::Refresh | Availability::Blocked)
            && !self.host.is_empty()
            && (!self.host.contains(':') || self.host.parse::<std::net::Ipv6Addr>().is_ok())
            && self
                .host
                .bytes()
                .all(|c| c.is_ascii_graphic() && !b"=\\%".contains(&c))
    }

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
            Some(used) if v.total == 0 => quota_size(used, lang),
            Some(used) => format!("{} / {}", quota_size(used, lang), quota_size(v.total, lang)),
        }
        .into();
        panel.expiry = expiry_label(v.notice, lang).into();
        panel.until = date(&v.expires).into();
        panel.last = tr("Обновлено", "Updated").into();
        panel.time = date(&v.updated).into();
        let active = matches!(v.action, Availability::Running | Availability::Stopping);
        if !active && v.position > 1 {
            panel.prev = tr("Назад", "Previous").into();
            panel.prev_to_first = v.position == 2;
        }
        if !active && v.position < v.count {
            panel.next = tr("Далее", "Next").into();
            panel.next_to_last = v.position == v.count - 1;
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
                Some(ResultLabel::Failed) => tr(
                    "Обновление не удалось. Список сохранён.",
                    "Refresh failed. Your saved list is unchanged.",
                ),
                Some(ResultLabel::Cancelled) => tr("Обновление отменено.", "Refresh cancelled."),
                Some(ResultLabel::Updated) => tr("Подписка обновлена.", "Subscription updated."),
                Some(label) => label.plan_message(lang),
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
    mod additions {
        use super::*;
        use crate::protocol::Phase;
        use crate::view::{AdditionNotice, Onboarding, Step};

        fn pages(g: i64) -> Value {
            json!({"experience":{"revision":g.to_string()},"own_group":true})
        }

        fn added(g: i64, sole: bool) -> Value {
            let mut p = pages(g);
            p["subscription_added"] = json!({
                "generation":g.to_string(), "sole":sole, "host":"provider.example",
                "servers":2, "countries":2, "used":3072, "total":4096,
                "expires":"2030-01-02 03:04", "auto":true, "refresh_hours":3
            });
            p
        }

        fn input(data: Value, onboarded: bool) -> Inbox {
            Inbox {
                home: Some(Home {
                    onboarded,
                    ..Default::default()
                }),
                pages: Some(data),
                ..Default::default()
            }
        }

        fn state() -> State {
            let (s, _) = Reader::default()
                .next(&mut pipe(&messages()), &mut vec![])
                .unwrap()
                .unwrap();
            s
        }

        fn failed(g: i64, attempt: i64) -> Value {
            let mut p = pages(g);
            p["subscription_add_failed"] = json!({
                "generation": g.to_string(), "attempt": attempt.to_string()
            });
            p
        }

        #[test]
        fn failed_add_requires_exact_unambiguous_decimal_fields() {
            let key = "subscription_add_failed";
            let bad = |p| {
                let mut inbox = input(p, false);
                assert!(inbox.take_addition().is_none());
                assert_eq!(inbox.pages, Some(pages(7)));
            };
            for field in ["generation", "attempt"] {
                for value in [
                    json!(""),
                    json!("0"),
                    json!("01"),
                    json!("+7"),
                    json!("-1"),
                    json!(" 7"),
                    json!("9223372036854775808"),
                    json!(7),
                    Value::Null,
                ] {
                    let mut p = failed(7, 1);
                    p[key][field] = value;
                    bad(p);
                }
                let mut p = failed(7, 1);
                p[key].as_object_mut().unwrap().remove(field);
                bad(p);
            }
            for extra in ["subscription_added", "personal_added"] {
                let mut p = failed(7, 1);
                p[extra] = json!({"generation":"7","servers":1});
                bad(p);
            }
            let mut p = failed(7, 1);
            p[key]["reason"] = json!("unexpected");
            bad(p);
            let mut p = failed(7, 1);
            p[key]["generation"] = json!("6");
            bad(p);
            assert!(matches!(
                input(failed(7, i64::MAX), false).take_addition(),
                Some(Addition::DownloadFailed {
                    attempt: i64::MAX,
                    reason: None
                })
            ));
        }

        #[test]
        fn failed_add_detail_follows_one_attempt_through_questions_and_hiding() {
            use crate::view::Lang;
            for (reason, ru, en) in [
                ("limit", "Достигнут лимит устройств.", "Device limit reached."),
                ("forbidden", "Провайдер отказал в доступе.", "The provider denied access."),
                ("timeout", "Время ожидания ответа истекло.", "The request timed out."),
                ("incomplete", "Получен неполный ответ.", "The response was incomplete."),
            ] {
                let mut s = state();
                let mut o = Onboarding::default();
                o.observe_catalog(&s, &mut input(pages(7), false));
                let mut p = failed(7, 1);
                p["add_failure_detail"] = json!({"attempt":"1","generation":"7","reason":reason});
                let mut inbox = input(p, false);
                o.observe_catalog(&s, &mut inbox);
                assert_eq!(inbox.pages, Some(pages(7)));
                for i in 0..3 {
                    if i != 0 {
                        s.visible = i != 1;
                        if i == 2 {
                            s.pending = "next.example".into();
                        }
                        o.observe_catalog(&s, &mut input(pages(7), false));
                        assert_eq!(o.step(), Step::None);
                        assert!(o.download_error(Lang::Ru).is_empty());
                        s.visible = true;
                        s.pending.clear();
                        o.observe_catalog(&s, &mut input(pages(7), false));
                    }
                    assert_eq!(o.present(&s, true), None);
                    assert_eq!(o.step(), Step::DownloadFailed);
                    assert!(o.download_error(Lang::Ru).starts_with(ru));
                    assert!(o.download_error(Lang::En).starts_with(en));
                    assert!(o.download_error(Lang::Ru).contains("Ничего не добавлено."));
                    assert!(o.download_error(Lang::En).contains("Nothing was added."));
                }
                o.close();
                assert!(o.download_error(Lang::Ru).is_empty());
                o.observe_catalog(&s, &mut input(failed(7, 2), false));
                assert_eq!(o.present(&s, true), None);
                assert_eq!(o.step(), Step::DownloadFailed);
                assert!(o.download_error(Lang::En).is_empty());
            }
        }

        #[test]
        fn failed_add_ignores_invalid_and_unbound_detail_without_losing_recovery() {
            let detail = json!({"generation":"7","attempt":"1","reason":"timeout"});
            let mut p = pages(7);
            p["add_failure_detail"] = detail.clone();
            let mut inbox = input(p, false);
            assert!(inbox.take_addition().is_none());
            assert_eq!(inbox.pages, Some(pages(7)));
            for (field, value) in [
                ("generation", json!("8")),
                ("attempt", json!("2")),
                ("attempt", json!(1)),
                ("reason", json!("Timeout")),
                ("reason", json!("provider-secret")),
                ("reason", json!({"limit":null})),
                ("unexpected", json!(null)),
            ] {
                let mut p = failed(7, 1);
                p["add_failure_detail"] = detail.clone();
                p["add_failure_detail"][field] = value;
                let mut inbox = input(p, false);
                assert!(matches!(
                    inbox.take_addition(),
                    Some(Addition::DownloadFailed {
                        attempt: 1,
                        reason: None
                    })
                ));
                assert_eq!(inbox.pages, Some(pages(7)));
            }
        }

        #[test]
        fn failed_add_is_local_and_once_per_attempt_even_at_one_revision() {
            let mut s = state();
            for empty in [false, true] {
                if empty {
                    s.servers.clear();
                    s.phase = Phase::Empty;
                }
                let mut o = Onboarding::default();
                o.observe_catalog(&s, &mut input(pages(7), false));
                let mut commands = Vec::new();
                for attempt in [1, 2, i64::MAX] {
                    o.observe_catalog(&s, &mut input(failed(7, attempt), false));
                    assert_eq!(o.present(&s, true), None);
                    assert_eq!(o.step(), Step::DownloadFailed);
                    assert!(!o.first() && o.subscription().is_none());
                    for cmd in ["cta", "connect", "paste", "confirm", "cancel"] {
                        assert!(
                            !o.step()
                                .dispatch_window(cmd, false, |c| commands.push(c.to_owned()))
                        );
                    }
                    assert!(o.step().dispatch_window("acknowledge-failure", false, |c| {
                        commands.push(c.to_owned())
                    }));
                    o.close();
                    for old in [attempt, 1] {
                        o.observe_catalog(&s, &mut input(failed(7, old), false));
                        assert_eq!(o.present(&s, true), None);
                        assert_eq!(o.step(), Step::None);
                    }
                }
                assert!(commands.is_empty());
            }
        }

        #[test]
        fn failed_add_yields_to_questions_and_expires_before_setup() {
            let mut s = state();
            let mut o = Onboarding::default();
            o.observe_catalog(&s, &mut input(pages(7), false));
            s.visible = false;
            o.observe_catalog(&s, &mut input(failed(7, 1), false));
            assert_eq!(o.present(&s, true), None);
            assert_eq!(o.step(), Step::None);
            s.visible = true;
            s.pending = "next.example".into();
            o.observe_catalog(&s, &mut input(pages(7), false));
            assert_eq!(o.present(&s, true), None);
            assert_eq!(o.step(), Step::None);
            s.pending.clear();
            o.observe_catalog(&s, &mut input(pages(7), false));
            assert_eq!(o.present(&s, false), None);
            assert_eq!(o.step(), Step::None);
            assert_eq!(o.present(&s, true), None);
            assert_eq!(o.step(), Step::DownloadFailed);
            s.pending = "other.example".into();
            o.observe_catalog(&s, &mut input(pages(7), false));
            assert_eq!(o.step(), Step::None);
            assert!(
                !o.step()
                    .dispatch_window("acknowledge-failure", true, |_| panic!())
            );
            s.pending.clear();
            s.phase = Phase::Importing;
            o.observe_catalog(&s, &mut input(pages(7), false));
            s.phase = Phase::Ready;
            o.observe_catalog(&s, &mut input(failed(7, 1), false));
            assert_eq!(o.present(&s, true), None);
            assert_eq!(o.step(), Step::None);
            o.observe_catalog(&s, &mut input(failed(7, 2), false));
            o.observe_catalog(&s, &mut input(added(8, true), false));
            assert_eq!(o.present(&s, true), None);
            assert_eq!(o.step(), Step::Summary);
            assert!(o.first() && o.subscription().is_some());
            assert!(
                !o.step()
                    .dispatch_window("acknowledge-failure", false, |_| panic!())
            );
        }

        #[test]
        fn failed_add_does_not_replace_other_failures_or_survive_invalid_state() {
            for phase in [
                Phase::Failed,
                Phase::Stopping,
                Phase::Importing,
                Phase::Connected,
                Phase::Empty,
                Phase::Ready,
            ] {
                let mut s = state();
                let mut o = Onboarding::default();
                o.observe_catalog(&s, &mut input(pages(7), false));
                s.phase = phase;
                if phase == Phase::Ready {
                    s.error = "restore_required".into();
                }
                o.observe_catalog(&s, &mut input(failed(7, 1), false));
                assert_eq!(o.present(&s, true), None);
                assert_eq!(o.step(), Step::None);
                s.phase = Phase::Ready;
                s.error.clear();
                o.observe_catalog(&s, &mut input(failed(7, 1), false));
                assert_eq!(o.present(&s, true), None);
                assert_eq!(o.step(), Step::None);
                o.observe_catalog(&s, &mut input(failed(7, 2), false));
                assert_eq!(o.present(&s, true), None);
                assert_eq!(o.step(), Step::DownloadFailed);
                o.observe_catalog(&s, &mut input(pages(8), false));
                assert_eq!(o.step(), Step::None);
            }
        }

        #[test]
        fn atomic_result_is_for_two_servers_even_with_personal_history() {
            let mut frames = messages();
            frames.remove(1);
            frames[0]["rows"].as_array_mut().unwrap().truncate(3);
            for packet in &mut frames {
                packet["count"] = json!(3);
            }
            frames[1]["home"] = json!({"onboarded":false});
            frames[1]["pages"] = added(7, true);
            frames[2]["home"] = frames[1]["home"].clone();
            frames[2]["pages"] = pages(7);
            let mut bad = frames.clone();
            bad[0]["pages"] = added(7, true);
            assert!(
                Reader::default()
                    .next(&mut pipe(&bad), &mut vec![])
                    .is_err()
            );
            let mut reader = Reader::default();
            let mut stream = pipe(&frames);
            let (s, _) = reader.next(&mut stream, &mut vec![]).unwrap().unwrap();
            assert_eq!(s.servers.len(), 3);
            let mut prior = s.clone();
            prior.servers.truncate(1);
            let mut o = Onboarding::default();
            o.observe_catalog(&prior, &mut input(pages(6), false));
            o.observe_catalog(&s, &mut reader.inbox);
            assert!(reader.inbox.pages == Some(pages(7)));
            assert!(o.present(&s, true).is_none());
            let summary = o.subscription().unwrap();
            assert_eq!(summary.generation, 7);
            assert_eq!(summary.host.as_deref(), Some("provider.example"));
            assert_eq!((summary.servers, summary.countries), (2, Some(2)));
            assert_eq!((summary.used, summary.total), (Some(3072), Some(4096)));
            assert_eq!(summary.expires.as_deref(), Some("2030-01-02 03:04"));
            assert!(summary.auto && summary.refresh_hours == Some(3));
            assert!(o.first());
            let (mut reference, update) = reader.next(&mut stream, &mut vec![]).unwrap().unwrap();
            assert!(matches!(update, Update::Reuse));
            reference.servers = s.servers;
            o.observe_catalog(&reference, &mut reader.inbox);
            assert_eq!(o.subscription().unwrap().servers, 2);
            assert!(!o.handle_action("next"));
            assert!(o.subscription().is_none());
            assert_eq!(o.step(), Step::Method);
            assert!(!o.handle_action("next"));
            assert_eq!(o.step(), Step::Traffic);
            assert!(o.handle_action("routing"));
            assert!(!o.handle_action("routing"));
        }

        #[test]
        fn only_real_additions_open_and_setup_depends_on_home() {
            let mut s = state();
            for onboarded in [false, true] {
                let mut o = Onboarding::default();
                o.observe_catalog(&s, &mut input(added(7, true), onboarded));
                assert!(o.present(&s, true).is_none());
                assert_eq!(o.step(), Step::Summary);
                assert!(o.subscription().is_some());
                assert_eq!(o.first(), !onboarded);
                o.next();
                assert_eq!(o.step(), if onboarded { Step::None } else { Step::Method });
                if !onboarded {
                    o.next();
                    assert_eq!(o.step(), Step::Traffic);
                }
            }
            let mut o = Onboarding::default();
            for g in 1..=4 {
                s.phase = Phase::Importing;
                o.observe_catalog(&s, &mut input(pages(g), false));
                s.phase = Phase::Ready;
                let mut inbox = input(pages(g + 1), false);
                if g == 2 {
                    inbox.pages = None;
                }
                if g == 3 {
                    inbox.home = None;
                }
                o.observe_catalog(&s, &mut inbox);
                assert!(o.present(&s, true).is_none());
                assert_eq!(o.step(), Step::None);
            }
        }

        fn personal(g: i64, servers: u32) -> Value {
            let mut p = pages(g);
            p["personal_added"] = json!({"generation":g.to_string(), "servers":servers});
            p
        }

        #[test]
        fn personal_success_uses_the_committed_count_once() {
            let s = state();
            let mut o = Onboarding::default();
            o.observe_catalog(&s, &mut input(personal(1, 1), false));
            assert_eq!(o.present(&s, true), None);
            assert_eq!(o.step(), Step::Summary);
            assert!(o.first() && o.subscription().is_none());
            assert_eq!(o.personal_servers(), Some(1));
            o.next();
            assert_eq!(o.step(), Step::Method);
            assert_eq!(o.personal_servers(), None);
            o.next();
            assert_eq!(o.step(), Step::Traffic);
            o.close();

            // Even before setup was acknowledged, existing servers suffice.
            for g in [2, 3] {
                o.observe_catalog(&s, &mut input(personal(g, 2), false));
                assert_eq!(o.present(&s, true), Some(AdditionNotice::Personal(2)));
                assert_eq!(o.step(), Step::None);
                assert!(!o.first() && o.subscription().is_none());
                assert_eq!(o.personal_servers(), None);
                o.observe_catalog(&s, &mut input(personal(g, 2), false));
                assert_eq!(o.present(&s, true), None);
                assert_eq!(o.step(), Step::None);
            }
        }

        #[test]
        fn personal_notice_waits_for_visibility_questions_and_local_dialogs() {
            for onboarded in [false, true] {
                let mut s = state();
                let mut o = Onboarding::default();
                s.visible = false;
                o.observe_catalog(&s, &mut input(personal(7, 3), onboarded));
                assert_eq!(o.present(&s, true), None);
                s.visible = true;
                s.pending = "next.example".into();
                // Setup may also complete while the result is pending.
                o.observe_catalog(&s, &mut input(pages(7), true));
                assert_eq!(o.present(&s, true), None);
                s.pending.clear();
                o.observe_catalog(&s, &mut input(pages(7), true));
                assert_eq!(o.present(&s, false), None);
                assert_eq!(o.present(&s, true), Some(AdditionNotice::Personal(3)));
                assert_eq!(o.present(&s, true), None);
                assert_eq!(o.step(), Step::None);
            }
        }

        #[test]
        fn personal_notice_expires_on_replacement_or_failure() {
            let s = state();
            let mut o = Onboarding::default();
            o.observe_catalog(&s, &mut input(personal(7, 2), true));
            assert_eq!(o.present(&s, false), None);
            o.observe_catalog(&s, &mut input(pages(8), true));
            o.observe_catalog(&s, &mut input(personal(7, 2), true));
            assert_eq!(o.present(&s, true), None);
            o.observe_catalog(&s, &mut input(personal(9, 2), true));
            o.observe_catalog(&s, &mut input(failed(9, 1), true));
            assert_eq!(o.present(&s, true), None);
            assert_eq!(o.step(), Step::DownloadFailed);
            o.close();
            assert_eq!(o.present(&s, true), None);
        }

        #[test]
        fn hidden_queued_and_local_dialogs_defer_until_one_current_wakeup() {
            for sole in [true, false] {
                let mut s = state();
                let mut o = Onboarding::default();
                s.visible = false;
                o.observe_catalog(&s, &mut input(added(4, sole), false));
                assert!(o.present(&s, true).is_none());
                s.visible = true;
                s.pending = "next.example".into();
                o.observe_catalog(&s, &mut input(pages(4), false));
                assert!(o.present(&s, true).is_none());
                s.pending.clear();
                o.observe_catalog(&s, &mut input(pages(4), true));
                assert!(o.present(&s, false).is_none());
                assert_eq!(o.step(), Step::None);
                assert!(o.subscription().is_none());
                assert_eq!(
                    o.present(&s, true),
                    (!sole).then_some(AdditionNotice::Subscription(2))
                );
                assert_eq!(o.step(), if sole { Step::Summary } else { Step::None });
                assert!(!o.first());
                assert!(o.present(&s, true).is_none());
                o.close();
                for g in [4, 3, 4] {
                    o.observe_catalog(&s, &mut input(added(g, sole), false));
                    assert!(o.present(&s, true).is_none());
                    assert_eq!(o.step(), Step::None);
                }
            }
        }

        #[test]
        fn replacement_and_failed_or_cancelled_imports_cannot_replay() {
            for shown in [true, false] {
                for (phase, error, g) in [
                    (Phase::Ready, "", 9),
                    (Phase::Failed, "failed", 8),
                    (Phase::Stopping, "", 8),
                    (Phase::Importing, "", 8),
                    (Phase::Ready, "inactive", 8),
                ] {
                    let mut o = Onboarding::default();
                    let mut s = state();
                    o.observe_catalog(&s, &mut input(added(8, true), false));
                    assert!(o.present(&s, shown).is_none());
                    s.phase = phase;
                    s.error = error.into();
                    o.observe_catalog(&s, &mut input(pages(g), false));
                    assert!(o.subscription().is_none());
                    s.phase = Phase::Ready;
                    s.error.clear();
                    o.observe_catalog(&s, &mut input(added(8, true), false));
                    assert!(o.present(&s, true).is_none());
                    assert_eq!(o.step(), Step::None);
                }
            }
            let mut s = state();
            s.phase = Phase::Connected;
            let mut old = s.clone();
            old.revision += 1;
            old.rx += 1;
            let mut o = Onboarding::default();
            let mut inbox = input(added(10, true), false);
            assert!(inbox != input(pages(10), false));
            o.observe_catalog(&s, &mut inbox);
            assert!(inbox == input(pages(10), false));
            assert!(crate::panel::counters_only(old, &s));
            assert!(o.present(&s, true).is_none());
            assert_eq!(o.step(), Step::None);
        }

        #[test]
        fn missing_or_ineligible_commit_cannot_be_filled_in_later() {
            for case in 0..6 {
                let mut s = state();
                let mut o = Onboarding::default();
                let mut first = input(added(7, true), false);
                match case {
                    0 => s.phase = Phase::Failed,
                    1 => s.phase = Phase::Stopping,
                    2 => s.error = "inactive".into(),
                    3 => first.home = None,
                    4 => s.servers.clear(),
                    _ => first.pages = Some(pages(7)),
                }
                o.observe_catalog(&s, &mut first);
                assert!(o.present(&s, true).is_none());
                assert_eq!(o.step(), Step::None);
                let current = state();
                o.observe_catalog(&current, &mut input(added(7, true), false));
                assert!(o.present(&current, true).is_none());
                assert_eq!(o.step(), Step::None);
                o.observe_catalog(&current, &mut input(added(8, true), false));
                assert!(o.present(&current, true).is_none());
                assert_eq!(o.step(), Step::Summary);
                o.close();
                assert!(!o.first());
            }
        }

        #[test]
        fn exact_fields_and_bounded_numbers_only() {
            let read = |p| input(p, false).take_addition();
            for (key, bad) in [
                ("generation", json!("07")),
                ("generation", json!("8")),
                ("generation", json!(7)),
                ("sole", json!(1)),
                ("servers", json!(0)),
                ("servers", json!(32769)),
                ("servers", json!(1.5)),
                ("countries", json!(3)),
                ("countries", json!(0)),
                ("used", json!(-1)),
                ("total", Value::Null),
                ("refresh_hours", json!(0)),
                ("refresh_hours", json!(8785)),
                ("auto", json!(false)),
                ("expires", json!("2029-02-29 12:00")),
                ("expires", json!("2028-02-29 24:00")),
                ("host", json!("a".repeat(256))),
                ("host", json!("bad\nname")),
                ("host", json!("name@example")),
                ("host", json!("https://example")),
                ("host", json!("example?token")),
                ("host", json!("example#token")),
                ("host", json!("а")),
                ("url", json!("private")),
                ("token", json!(1)),
            ] {
                let mut p = added(7, true);
                p["subscription_added"][key] = bad;
                assert!(read(p).is_none(), "{key}");
            }
            for key in ["generation", "servers", "sole", "used", "total"] {
                let mut p = added(7, true);
                p["subscription_added"].as_object_mut().unwrap().remove(key);
                assert!(read(p).is_none());
            }
            for rev in ["", "0", "-1", "+1", "01", "9223372036854775808"] {
                let mut p = added(7, true);
                p["experience"]["revision"] = json!(rev);
                p["subscription_added"]["generation"] = json!(rev);
                assert!(read(p).is_none());
            }
            let mut p = added(7, true);
            p["personal_added"] = json!({"generation":"7","servers":1});
            assert!(read(p.clone()).is_none());
            p.as_object_mut().unwrap().remove("subscription_added");
            p["personal_added"]["sole"] = json!(true);
            assert!(read(p).is_none());
            let mut p = pages(i64::MAX);
            p["subscription_added"] = json!({"generation":i64::MAX.to_string(),"sole":true,
                "servers":32768,"countries":676,"host":"h".repeat(255),
                "used":u64::MAX,"total":0,"expires":"2028-02-29 23:59","refresh_hours":8784});
            assert!(matches!(read(p.clone()), Some(Addition::Subscription(_))));
            p["subscription_added"]["countries"] = json!(677);
            assert!(read(p).is_none());
        }
    }

    #[test]
    fn activation_follows_each_visible_commit_by_state_revision() {
        let mut batch = messages();
        batch.insert(3, json!({"activate":1}));
        batch.push(json!({"activate":2}));
        let mut input = pipe(&batch);
        let mut reader = Reader::new(true);
        let mut buf = vec![];
        let mut frames = vec![];
        let mut read = || {
            reader
                .read(&mut input, &mut buf, |f| frames.push(f))
                .unwrap()
        };
        assert!(matches!(read(), Some((_, Update::Full))));
        assert!(matches!(read(), Some((_, Update::Reuse))));
        assert!(read().is_none());
        assert_eq!(frames, [Frame::Activate(1), Frame::Activate(2)]);
    }

    #[test]
    fn activation_requires_a_negotiated_immediately_preceding_visible_commit() {
        let batch = messages();
        let check = |enabled, prefix: &[Value], tail: &str| {
            let mut input = pipe(prefix);
            input.get_mut().extend_from_slice(tail.as_bytes());
            let mut reader = Reader::new(enabled);
            let mut buf = vec![];
            loop {
                match reader.next(&mut input, &mut buf) {
                    Ok(Some(_)) => {}
                    Err(ProtocolError::Json(_)) => break,
                    _ => panic!("expected invalid frame for {tail:?}"),
                }
            }
        };
        let activate = "{\"activate\":1}\n";
        check(false, &batch[..3], activate);
        check(true, &[], activate);
        check(true, &batch[..1], activate);
        check(true, &batch, activate);
        let mut hidden = batch[..3].to_vec();
        hidden[2]["state"]["visible"] = json!(false);
        check(true, &hidden, activate);
        let mut mixed = batch[..3].to_vec();
        mixed[2]["activate"] = json!(1);
        check(true, &mixed, "");
        for tail in [
            "{\"activate\":1}\n{\"activate\":1}\n",
            "{\"game\":{}}\n{\"activate\":1}\n",
            "{\"activate\":1,\"game\":{}}\n",
            "{\"activate\":1,\"activate\":1}\n",
            "{\"activate\":1,\"extra\":null}\n",
            "{\"activate\":\"1\"}\n",
            "{\"activate\":1.0}\n",
            "{\"activate\":2}\n",
        ] {
            check(true, &batch[..3], tail);
        }
    }

    #[test]
    fn game_frames_and_page_data_are_isolated_from_catalog_revisions() {
        let mut batch = messages();
        batch[2]["home"] = json!({"theme":"light","latency":48});
        batch[2]["telemetry"] = json!({"runner":true});
        batch[2]["pages"] = json!({"route":"proxy"});
        batch.insert(3, json!({"game":{"Winter":true,"Score":5}}));
        let mut r = Reader::default();
        let mut buf = vec![];
        let mut input = pipe(&batch);
        let mut frames = vec![];
        let (s, _) = r.next(&mut input, &mut buf).unwrap().unwrap();
        assert_eq!(s.servers.len(), 49);
        assert_eq!(r.inbox.home.as_ref().unwrap().latency, 48);
        assert_eq!(r.inbox.telemetry.as_ref().unwrap()["runner"], true);
        assert_eq!(r.inbox.pages.as_ref().unwrap()["route"], "proxy");
        let (s, update) = r
            .read(&mut input, &mut buf, |f| frames.push(f))
            .unwrap()
            .unwrap();
        assert_eq!(s.revision, 2);
        assert!(matches!(update, Update::Reuse));
        assert_eq!(frames, vec![Frame::Game(json!({"Winter":true,"Score":5}))]);
        assert!(r.inbox.home.is_none() && r.inbox.telemetry.is_none() && r.inbox.pages.is_none());
        batch.swap(1, 3);
        assert!(Reader::default().next(&mut pipe(&batch), &mut buf).is_err());
        for packet in [json!({"game":false}), json!({"game":{},"list":7})] {
            assert!(
                Reader::default()
                    .next(&mut pipe(&[packet]), &mut buf)
                    .is_err()
            );
        }
    }

    #[test]
    fn scope_and_private_settings_change_in_one_revision() {
        let mut batch = messages();
        batch[2]["state"]["scope"] = json!("tun");
        batch[2]["pages"] = json!({
            "routing":{"mode":"proxy","revision":"12","editable":false},
            "protection":{"tun":true,"kill_switch":true,"revision":"42"},
            "startup":{"login":false,"connect":false,"revision":"1"}
        });
        let mut reader = Reader::default();
        let mut input = pipe(&batch);
        let mut buf = Vec::new();
        let (state, _) = reader.next(&mut input, &mut buf).unwrap().unwrap();
        assert_eq!(state.scope, protocol::Scope::Tun);
        let p = reader.inbox.pages.as_ref().unwrap();
        let controls = crate::client::ConnectionControls::from_pages(Some(p));
        assert_eq!(controls.route, "proxy");
        assert!(controls.locked && controls.kill_switch);
        assert_eq!(p["startup"]["connect"], false);
        let (state, _) = reader.next(&mut input, &mut buf).unwrap().unwrap();
        assert_eq!(state.scope, protocol::Scope::Proxy);
        assert!(reader.inbox.pages.is_none());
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
    fn stopped_repair_accepts_a_report_but_unfinished_checks_do_not() {
        let mut batch = messages();
        batch[2]["state"]["scope"] = json!("manual");
        for status in ["stopped", "stopping", "failed"] {
            batch[2]["repair"] = json!({"id":4,"status":status,"report":"Stopped"});
            let mut reader = Reader::default();
            let result = reader.next(&mut pipe(&batch), &mut vec![]);
            if status == "stopped" {
                let (state, _) = result.unwrap().unwrap();
                let panel = reader
                    .inbox
                    .repair_panel(crate::view::Lang::En, Some(&state));
                assert!(
                    !panel.running && panel.report == "Stopped" && !panel.show_report.is_empty()
                );
            } else {
                assert!(result.is_err());
            }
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
    fn source_warnings_keep_operation_status_and_expiry() {
        use crate::view::Lang;
        let mut batch = messages();
        batch[2]["source"] = json!({"id":8,"position":1,"count":1,"host":"same.test",
            "expires":"2026-03-04 01:02","action":"refresh"});
        let read = |packets: &[Value]| {
            let mut reader = Reader::default();
            reader
                .next(&mut pipe(packets), &mut vec![])
                .unwrap()
                .unwrap();
            reader.inbox
        };
        for (code, label) in [
            ("deviceblocked", ResultLabel::DeviceBlocked),
            ("devicerequired", ResultLabel::DeviceRequired),
            ("expired", ResultLabel::Expired),
            ("exhausted", ResultLabel::Exhausted),
            ("expiring", ResultLabel::Expiring),
            ("low", ResultLabel::Low),
        ] {
            batch[2]["source"]["notice"] = json!(code);
            let inbox = read(&batch);
            for lang in [Lang::En, Lang::Ru] {
                let panel = inbox.source_panel(lang);
                assert_eq!(panel.message, label.plan_message(lang));
                assert_eq!(panel.until, "2026-03-04 01:02 UTC");
                let title = if code == "expired" {
                    lang.tr("Истекла", "Expired")
                } else {
                    lang.tr("Действует до", "Expires")
                };
                assert_eq!(panel.expiry, title);
                assert!(panel.can_refresh && !panel.can_stop);
            }
        }
        batch[2]["source"]["notice"] = json!("expired");
        for (action, text) in [
            ("running", "Refreshing subscription…"),
            ("stopping", "Cancelling refresh…"),
            (
                "blocked",
                "Refresh is available when disconnected and idle.",
            ),
        ] {
            batch[2]["source"]["action"] = json!(action);
            let panel = read(&batch).source_panel(Lang::En);
            assert_eq!(panel.message, text);
            assert_eq!(panel.expiry, "Expired");
            assert!(!panel.can_refresh && panel.can_stop == (action == "running"));
        }
    }

    #[test]
    fn device_notices_ignore_unrelated_packet_fields() {
        use crate::view::Lang;
        let mut batch = messages();
        batch[2]["source"] =
            json!({"id":8,"position":1,"count":1,"host":"same.test","action":"refresh"});
        batch[2]["telemetry"] =
            json!({"notice":"deviceblocked","plan":{"notice":"devicerequired"}});
        batch[2]["pages"] = json!({"notice":"deviceblocked","plan":{"name":"devicerequired"}});
        let mut reader = Reader::default();
        reader
            .next(&mut pipe(&batch), &mut vec![])
            .unwrap()
            .unwrap();
        for lang in [Lang::En, Lang::Ru] {
            let home = crate::client::HomeDetails::from_pages(reader.inbox.pages.as_ref(), lang);
            assert!(home.notice.is_empty());
            assert!(reader.inbox.source_panel(lang).message.is_empty());
        }
    }

    #[test]
    fn response_notices_follow_full_and_incremental_snapshots() {
        use crate::client::HomeDetails;
        use crate::view::{Lang, project, refresh_failed};
        let cases = [
            (
                "placeholders",
                "Провайдер прислал сообщение вместо рабочих серверов.",
                "The provider sent a message instead of working servers.",
            ),
            (
                "unsupported",
                "В ответе нет серверов с поддерживаемыми настройками.",
                "The response contains no servers with supported settings.",
            ),
        ];
        let mut batch = messages();
        for (packet, (code, ru, _)) in batch[2..].iter_mut().zip(cases) {
            packet["state"]["phase"] = json!("failed");
            packet["state"]["error"] = json!(ru);
            packet["source"] = json!({"id":8,"position":1,"count":1,"host":"same.test",
                "action":"refresh","notice":code});
            packet["pages"] = json!({"plan":{"notice":code},
                "sections":[{"kind":"subscription","plan":{"notice":code}}]});
        }
        let mut input = pipe(&batch);
        let mut reader = Reader::default();
        for (_, ru, en) in cases {
            let (state, _) = reader.next(&mut input, &mut vec![]).unwrap().unwrap();
            assert!(refresh_failed(&state));
            let pages = reader.inbox.pages.as_ref().unwrap();
            for (lang, expected) in [(Lang::Ru, ru), (Lang::En, en)] {
                let home = HomeDetails::from_pages(Some(pages), lang);
                let section = HomeDetails::from_pages(Some(&pages["sections"][0]), lang);
                assert_eq!(home.notice, expected);
                assert_eq!(section.notice, expected);
                assert_eq!(reader.inbox.source_panel(lang).message, expected);
                assert_eq!(project(&state, lang, false).error, expected);
            }
        }
    }

    #[test]
    fn fetch_failures_follow_full_and_incremental_snapshots() {
        use crate::client::HomeDetails;
        use crate::view::{Lang, project, refresh_failed};
        let timeout = (
            "timeout",
            "Время ожидания ответа истекло.",
            "The request timed out.",
        );
        let incomplete = (
            "incomplete",
            "Получен неполный ответ.",
            "The response was incomplete.",
        );
        for cases in [[timeout, incomplete], [incomplete, timeout]] {
            let mut batch = messages();
            for (packet, (code, ru, _)) in batch[2..].iter_mut().zip(cases) {
                packet["state"]["phase"] = json!("failed");
                packet["state"]["error"] = json!(format!("{ru} Список серверов сохранён."));
                packet["source"] = json!({"id":8,"position":1,"count":1,"host":"same.test",
                    "records":49,"action":"refresh","notice":code});
                packet["pages"] = json!({"plan":{"notice":code},
                    "indexed_sections":[{"kind":"subscription","plan":{"notice":code}}]});
            }
            let mut reader = Reader::default();
            let mut input = pipe(&batch);
            for (i, (_, ru, en)) in cases.into_iter().enumerate() {
                let (state, update) = reader.next(&mut input, &mut vec![]).unwrap().unwrap();
                assert!(matches!((i, update), (0, Update::Full) | (1, Update::Reuse)));
                assert!(refresh_failed(&state));
                let pages = reader.inbox.pages.as_ref().unwrap();
                let section = &pages["indexed_sections"][0];
                for (lang, expected, kept) in [
                    (Lang::Ru, ru, "Список серверов сохранён."),
                    (Lang::En, en, "Your server list was kept."),
                ] {
                    let panel = reader.inbox.source_panel(lang);
                    assert!(panel.can_refresh && !panel.can_stop);
                    assert_eq!(panel.message, expected);
                    assert_eq!(HomeDetails::from_pages(Some(pages), lang).notice, expected);
                    assert_eq!(HomeDetails::from_pages(Some(section), lang).notice, expected);
                    assert_eq!(project(&state, lang, false).error, format!("{expected} {kept}"));
                }
            }
        }
    }

    #[test]
    fn optional_fetch_details_are_local_to_their_snapshot_and_target() {
        use crate::client::HomeDetails;
        use crate::view::{Lang, project};
        const GENERIC: &str = "Не удалось обновить подписку. Список серверов сохранён.";
        let mut batch = messages();
        for packet in &mut batch[2..] {
            packet["state"]["phase"] = json!("failed");
            packet["state"]["error"] = json!(GENERIC);
            packet["source"] = json!({"id":8,"position":1,"count":2,"host":"same.test",
                "action":"refresh","notice":"failed"});
            packet["pages"] = json!({"source_id":8,"plan":{"notice":"failed"}});
        }
        for i in [2, 3] {
            let mut packets = batch.clone();
            packets[i]["pages"] = json!({
                "source_id":8,"source_failure":"timeout","refresh_failure":"incomplete",
                "plan":{"notice":"failed","failure":"incomplete"},
                "indexed_sections":[{"kind":"subscription",
                    "plan":{"notice":"failed","failure":"timeout"}}]
            });
            let mut reader = Reader::default();
            let mut input = pipe(&packets);
            for j in [2, 3] {
                let (state, _) = reader.next(&mut input, &mut vec![]).unwrap().unwrap();
                let pages = reader.inbox.pages.as_ref().unwrap();
                let panel = reader.inbox.source_panel(Lang::En);
                let home = HomeDetails::from_pages(Some(pages), Lang::En);
                if i == j {
                    let section = &pages["indexed_sections"][0];
                    assert_eq!(panel.message, "The request timed out.");
                    assert_eq!(
                        HomeDetails::from_pages(Some(section), Lang::En).notice,
                        panel.message.as_str()
                    );
                    assert_eq!(home.notice, "The response was incomplete.");
                    assert_eq!(
                        project(&state, Lang::En, false).error,
                        "The response was incomplete. Your server list was kept."
                    );
                } else {
                    assert_eq!(state.error, GENERIC);
                    assert_eq!(panel.message, "Refresh failed. Your saved list is unchanged.");
                    assert_eq!(home.notice, "Could not refresh the subscription.");
                }
            }
        }
        for bad in [
            json!("Timeout"),
            json!("incomplete\n"),
            json!("unknown"),
            json!("expired"),
            json!({"timeout":null}),
            json!(1),
        ] {
            let mut packets = batch.clone();
            packets[2]["pages"]["source_failure"] = bad.clone();
            packets[2]["pages"]["refresh_failure"] = bad.clone();
            packets[2]["pages"]["plan"]["failure"] = bad;
            let mut reader = Reader::default();
            let (state, _) = reader
                .next(&mut pipe(&packets), &mut vec![])
                .unwrap()
                .unwrap();
            assert_eq!(state.error, GENERIC);
            assert_eq!(
                reader.inbox.source_panel(Lang::En).message,
                "Refresh failed. Your saved list is unchanged."
            );
            assert_eq!(
                HomeDetails::from_pages(reader.inbox.pages.as_ref(), Lang::En).notice,
                "Could not refresh the subscription."
            );
        }
        for (phase, error, id, notice) in [
            ("ready", GENERIC, json!(7), "failed"),
            ("failed", "other", json!("8"), "failed"),
            ("failed", "", json!(8), "updated"),
            (
                "failed",
                "Получен неполный ответ. Список серверов сохранён.",
                json!(8),
                "incomplete",
            ),
        ] {
            let mut packets = batch.clone();
            packets[2]["state"]["phase"] = json!(phase);
            packets[2]["state"]["error"] = json!(error);
            packets[2]["source"]["notice"] = json!(notice);
            packets[2]["pages"] = json!({"source_id":id,"source_failure":"timeout",
                "refresh_failure":"timeout","plan":{"notice":"expired","failure":"timeout"}});
            let mut reader = Reader::default();
            let (state, _) = reader
                .next(&mut pipe(&packets), &mut vec![])
                .unwrap()
                .unwrap();
            assert_eq!(state.error, error);
            let expected = match notice {
                "updated" => "Subscription updated.",
                "incomplete" => "The response was incomplete.",
                _ => "Refresh failed. Your saved list is unchanged.",
            };
            assert_eq!(reader.inbox.source_panel(Lang::En).message, expected);
            assert_eq!(
                HomeDetails::from_pages(reader.inbox.pages.as_ref(), Lang::En).notice,
                "Subscription expired."
            );
        }
    }

    #[test]
    fn empty_notice_describes_the_response_with_saved_servers() {
        use crate::client::HomeDetails;
        use crate::view::Lang;
        let mut batch = messages();
        batch[0]["rows"].as_array_mut().unwrap().truncate(2);
        batch[0]["count"] = json!(2);
        batch[2]["count"] = json!(2);
        batch[2]["source"] = json!({"id":8,"position":1,"count":1,"host":"same.test",
            "records":2,"action":"refresh","notice":"empty"});
        batch[2]["pages"] = json!({"plan":{"notice":"empty"},
            "sections":[{"kind":"subscription","plan":{"notice":"empty"},
                "countries":[{"code":"","members":["1","2"]}]}]});
        let mut input = pipe(&[batch[0].clone(), batch[2].clone()]);
        let mut reader = Reader::default();
        let (state, _) = reader.next(&mut input, &mut vec![]).unwrap().unwrap();
        assert_eq!(state.servers.len(), 2);
        let pages = reader.inbox.pages.as_ref().unwrap();
        for (lang, expected) in [
            (Lang::Ru, "В ответе нет доступных серверов."),
            (Lang::En, "No usable servers in the response."),
        ] {
            let home = HomeDetails::from_pages(Some(pages), lang);
            let section = HomeDetails::from_pages(Some(&pages["sections"][0]), lang);
            let panel = reader.inbox.source_panel(lang);
            assert_eq!(home.notice, expected);
            assert_eq!(section.notice, expected);
            assert_eq!(panel.message, expected);
            assert_eq!(panel.entries, "2");
        }
    }

    #[test]
    fn source_usage_formats_known_amounts_in_both_languages() {
        use crate::view::Lang;
        let gb = 1_u64 << 30;
        for (used, total, ru, en) in [
            (None, 0, "—", "—"),
            (Some(0), 0, "0 КБ", "0 KB"),
            (Some(1536), 0, "1,5 КБ", "1.5 KB"),
            (Some(512), 1536, "0,5 КБ / 1,5 КБ", "0.5 KB / 1.5 KB"),
            (Some(3 * gb), 10 * gb, "3 ГБ / 10 ГБ", "3 GB / 10 GB"),
        ] {
            let mut batch = messages();
            let mut source = json!({"id":8,"position":1,"count":1,"host":"same.test",
                "action":"refresh","total":total});
            if let Some(value) = used {
                source["used"] = json!(value);
            }
            batch[2]["source"] = source;
            let mut reader = Reader::default();
            reader
                .next(&mut pipe(&batch), &mut vec![])
                .unwrap()
                .unwrap();
            assert_eq!(reader.inbox.source_panel(Lang::Ru).usage, ru);
            assert_eq!(reader.inbox.source_panel(Lang::En).usage, en);
        }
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
            assert_eq!(page.usage, lang.tr("4 МБ / 1 ГБ", "4 MB / 1 GB"));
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
            ("notice", json!("DeviceBlocked")),
            ("notice", json!("devicerequired\n")),
            ("notice", json!({"deviceblocked":null})),
            ("notice", json!({"devicerequired":null})),
            ("notice", json!("placeholder")),
            ("notice", json!("Unsupported")),
            ("notice", json!("placeholders\n")),
            ("notice", json!({"unsupported":null})),
            ("notice", json!("Timeout")),
            ("notice", json!("incomplete\n")),
            ("notice", json!({"timeout":null})),
            ("notice", json!({"incomplete":null})),
            ("notice", json!("EXPIRED")),
            ("notice", json!("unknown")),
            ("notice", json!(1)),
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
