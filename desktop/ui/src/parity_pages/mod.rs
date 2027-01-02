//! Grouping is a view over the committed Go list. An extra row can name
//! a country, but only a real, currently selectable row can issue a command.
mod batch;
pub(crate) use batch::dismiss_batch;
mod cards;
mod experience;
mod hotkeys;
pub(crate) use cards::valid_card;
pub(crate) use experience::valid_experience;
pub(crate) use hotkeys::valid_hotkey;
pub(crate) mod parameters;
mod protection;
pub(crate) mod removal;
mod report;
mod routes;
pub(crate) use routes::valid_selection;
mod updates;
pub(crate) use updates::valid_update;

use crate::ui::{CrownWindow, PageRow, PagesBridge, ServerRow};
use serde::Deserialize;
use serde_json::Value;
use slint::{ComponentHandle, Model, ModelRc, SharedString, VecModel};
use std::collections::HashMap;
use std::rc::Rc;
use std::sync::OnceLock;
use std::time::{SystemTime, UNIX_EPOCH};

#[derive(Default, Deserialize)]
#[serde(default)]
struct Pages {
    cards: cards::Cards,
    repair_stage: String,
    repair_vpn: String,
    repair_proxy: String,
    repair_firewall: String,
    source_id: i64,
    can_toggle: bool,
    disabled: bool,
    auto: String,
    route: String,
    editable: bool,
    port: i32,
    refresh_hours: Option<i32>,
    // Optional decoration must not discard the other page settings on a bad packet.
    #[serde(skip)]
    sections: Vec<Section>,
    #[serde(skip)]
    subscription_connect: bool,
}

#[derive(Deserialize)]
struct Section {
    kind: String,
    #[serde(default)]
    name: String,
    plan: Option<Value>,
    #[serde(default)]
    whitelist: i32,
    #[serde(default)]
    countries: Vec<Country>,
    #[serde(default)]
    members: Vec<String>,
}

#[derive(Deserialize)]
struct Country {
    code: String,
    #[serde(default)]
    selector: String,
    members: Vec<String>,
}

const GROUP_LIMIT: usize = 2048;

pub(crate) fn card_handle(id: &str) -> bool {
    cards::handle(id)
}

// A missing layout is intentional for large catalogs. Rejected decoration
// must not turn a malformed group into a wider set of actions.
fn flat_connect(p: &Pages, data: Option<&Value>, live_catalog: bool, has_personal: bool) -> bool {
    live_catalog
        && p.subscription_connect
        && cards::valid_revision(&p.cards.revision)
        && data.is_some_and(|v| {
            let omitted = v.get("flat_personal").is_none() && v.get("flat_own").is_none();
            v.get("sections").is_none()
                && v.get("indexed_sections").is_none()
                && (has_personal || omitted)
        })
}

// Both encodings address the complete commit, including selectors and
// unavailable rows. Bind the grants to handles so recycling a list delegate
// cannot transfer a personal menu to a different server at the same index.
fn flat_personal(
    p: &Pages,
    data: &Value,
    servers: &ModelRc<ServerRow>,
    catalog: &[crate::protocol::Server],
) -> Option<Vec<SharedString>> {
    let count = data["own"].as_u64()?;
    let len = catalog.len();
    if !(1..=32_768).contains(&len)
        || servers.row_count() != len
        || count == 0
        || count > len as u64
        || !cards::valid_revision(&p.cards.revision)
        || data.get("sections").is_some()
        || data.get("indexed_sections").is_some()
    {
        return None;
    }
    let mask = data.get("flat_personal");
    let runs = data.get("flat_own");
    if mask.is_some() == runs.is_some() {
        return None;
    }
    let mut personal = vec![SharedString::new(); len];
    let mut found = 0;
    let mut grant = |index: usize| {
        // get also rejects nonzero padding in the last nibble.
        let row = catalog.get(index)?;
        let item = servers.row_data(index)?;
        if row.availability != crate::protocol::Availability::Available
            || !item.fixed
            || !cards::handle(&row.id)
            || row.id != item.id.as_str()
            || row.selected != item.selected
            || row.selectable != item.selectable
            || !(row.selected || row.selectable)
        {
            return None;
        }
        personal[index] = item.id;
        found += 1;
        Some(())
    };
    if let Some(mask) = mask {
        let mask = mask.as_str()?;
        if mask.len() != len.div_ceil(4) {
            return None;
        }
        for (i, byte) in mask.bytes().enumerate() {
            let mut bits = match byte {
                b'0'..=b'9' => byte - b'0',
                b'a'..=b'f' => byte - b'a' + 10,
                _ => return None,
            };
            while bits != 0 {
                grant(4 * i + bits.trailing_zeros() as usize)?;
                bits &= bits - 1;
            }
        }
    } else {
        // The fallback uses maximal half-open runs. Requiring a gap bounds
        // the total number of visits to the size of the committed catalog.
        let mut next = 0;
        for pair in runs?.as_array()? {
            let [start, end] = pair.as_array()?.as_slice() else {
                return None;
            };
            let start = usize::try_from(start.as_u64()?).ok()?;
            let end = usize::try_from(end.as_u64()?).ok()?;
            if start < next || start >= end || end > len {
                return None;
            }
            for index in start..end {
                grant(index)?;
            }
            next = end + 1;
        }
    }
    (found == count).then_some(personal)
}

fn decode_pages(data: Option<&Value>, servers: &ModelRc<ServerRow>) -> Pages {
    let Some(data) = data else {
        return Pages::default();
    };
    let Ok(mut pages) = Pages::deserialize(data) else {
        return Pages::default();
    };
    pages.sections = decode_sections(data, servers).unwrap_or_default();
    pages.subscription_connect = data["subscription_connect"].as_bool() == Some(true);
    pages
}

fn decode_sections(data: &Value, servers: &ModelRc<ServerRow>) -> Option<Vec<Section>> {
    if servers.row_count() > GROUP_LIMIT {
        return None;
    }
    let (mut sections, indexed) = match (data.get("sections"), data.get("indexed_sections")) {
        (Some(v), None) => (v.clone(), false),
        (None, Some(v)) => (v.clone(), true),
        _ => return None,
    };
    // Positions refer to this commit's complete flat model, including Auto,
    // selectors and unavailable rows. Only the existing layout consumes IDs.
    let resolve = |members: &mut Value| {
        if indexed {
            for member in members.as_array_mut()? {
                let index = usize::try_from(member.as_u64()?).ok()?;
                if index >= servers.row_count() {
                    return None;
                }
                *member = Value::String(servers.row_data(index)?.id.to_string());
            }
        }
        Some(())
    };
    for section in sections.as_array_mut()? {
        let section = section.as_object_mut()?;
        if let Some(members) = section.get_mut("members") {
            resolve(members)?;
        }
        if let Some(countries) = section.get_mut("countries") {
            for country in countries.as_array_mut()? {
                resolve(country.as_object_mut()?.get_mut("members")?)?;
            }
        }
    }
    serde_json::from_value(sections).ok()
}

// English and Russian CLDR labels from core/crown/desktop/catalog/countries.go.
// Keep the two labels so a language change does not lose expanded rows.
fn labels(code: &str) -> (&str, &str) {
    type Names = (&'static str, &'static str);
    static LABELS: OnceLock<HashMap<&'static str, Names>> = OnceLock::new();
    if code.is_empty() {
        return ("Other", "Другие");
    }
    let table = LABELS.get_or_init(|| {
        include_str!("countries.tsv")
            .lines()
            .filter_map(|line| {
                let (iso, names) = line.split_once('\t')?;
                Some((iso, names.split_once('\t')?))
            })
            .collect()
    });
    match table.get(code) {
        Some(&names) => names,
        None => (code, code),
    }
}

fn setting(name: &str, value: i32) -> Option<String> {
    let json = match (name, value) {
        ("port", 2080..=2095) => serde_json::json!({"port":value}),
        ("refresh_hours", 0 | 1 | 6 | 12 | 24) => serde_json::json!({"refresh_hours":value}),
        _ => return None,
    };
    Some(format!("pages:{json}"))
}

fn source_change(confirmed: &str, current: &str, restore: bool, disabled: bool) -> Option<String> {
    let nonce = confirmed.parse::<i64>().ok()?;
    if nonce <= 0 || current != confirmed || restore != disabled {
        return None;
    }
    let key = if restore {
        "restore_source"
    } else {
        "disable_source"
    };
    let value = serde_json::json!({(key):nonce});
    Some(format!("pages:{value}"))
}

// Search display indices, including rows not instantiated by the ListView.
// In grouped mode the display order can change on each expand or collapse.
fn server_target(
    servers: &ModelRc<ServerRow>,
    rows: &ModelRc<PageRow>,
    editable: Option<&ModelRc<SharedString>>,
    current: i32,
    delta: i32,
) -> i32 {
    let grouped = rows.row_count() != 0;
    let count = if grouped {
        rows.row_count()
    } else {
        servers.row_count()
    } as i32;
    if !(0..count).contains(&current) || delta == 0 {
        return -1;
    }
    let step = delta.signum();
    let start = current.saturating_add(delta).clamp(0, count - 1);
    let enabled = |i: i32| {
        // A selected row cannot be selected again. Its personal menu can
        // still receive focus when the current snapshot permits edits.
        let selectable = |s: &ServerRow| s.selectable && !s.id.is_empty();
        let menu = |s: &ServerRow| s.selected && s.fixed && cards::handle(s.id.as_str());
        if !grouped {
            let Some(server) = servers.row_data(i as usize) else {
                return false;
            };
            return selectable(&server)
                || (menu(&server)
                    && editable.is_some_and(|ids| {
                        ids.row_count() == servers.row_count()
                            && ids.row_data(i as usize).is_some_and(|id| id == server.id)
                    }));
        }
        let Some(row) = rows.row_data(i as usize) else {
            return false;
        };
        if row.item < 0 {
            // A country without a selector opens its children. Headings are skipped.
            return row.kind == "country" && row.count > 0 && !row.key.is_empty();
        }
        let Some(server) = servers.row_data(row.item as usize) else {
            return false;
        };
        if (row.kind == "country" || row.personal) && row.key != server.id {
            return false;
        }
        selectable(&server)
            || (editable.is_some() && row.kind == "server" && row.personal && menu(&server))
    };
    let mut i = start;
    while (0..count).contains(&i) {
        if enabled(i) {
            return i;
        }
        i += step;
    }
    // A disabled boundary may still have a reachable row on this page.
    i = start;
    while i != current {
        i -= step;
        if enabled(i) {
            return i;
        }
    }
    -1
}

fn update_stamp(plan: &Value) -> Option<u64> {
    // The absolute date remains authoritative for older coordinators.
    if plan["updated"].as_str()?.is_empty() {
        return None;
    }
    plan["updated_unix"]
        .as_u64()
        .filter(|s| (1..=253_402_300_799).contains(s))
}

fn update_age(stamp: u64, now: u64) -> Option<u64> {
    // Qt also reports "just now" if the device clock has moved backwards.
    let age = now.saturating_sub(stamp);
    (age < 86_400).then_some(age)
}

fn update_delay(stamps: &[u64], now: u64) -> i32 {
    stamps
        .iter()
        .filter_map(|&stamp| update_age(stamp, now))
        .map(|age| {
            let unit = if age < 3600 { 60 } else { 3600 };
            unit - age % unit
        })
        .min()
        .unwrap_or_default() as i32
}

fn updated_label(date: &str, stamp: &str, now: &str, ru: bool) -> String {
    let age = stamp
        .parse()
        .ok()
        .and_then(|s| update_age(s, now.parse().ok()?));
    let prefix = if ru { "Обновлено" } else { "Updated" };
    match age {
        Some(0..=59) => {
            let just_now = if ru { "только что" } else { "just now" };
            format!("{prefix} {just_now}")
        }
        Some(s @ 60..=3599) => {
            let suffix = if ru { "мин назад" } else { "min ago" };
            format!("{prefix} {} {suffix}", s / 60)
        }
        Some(s) => {
            let suffix = if ru { "ч назад" } else { "h ago" };
            format!("{prefix} {} {suffix}", s / 3600)
        }
        None => format!("{prefix} {} UTC", date.trim_end_matches(" UTC")),
    }
}

pub fn install(window: &CrownWindow) {
    window
        .global::<PagesBridge>()
        .on_updated_label(|date, stamp, now, ru| updated_label(&date, &stamp, &now, ru).into());
    let weak = window.as_weak();
    window
        .global::<PagesBridge>()
        .on_server_target(move |current, delta| {
            weak.upgrade().map_or(-1, |window| {
                let bridge = window.global::<PagesBridge>();
                let owners = bridge.get_flat_personal();
                let editable = bridge.get_card_edit()
                    && cards::valid_revision(bridge.get_card_revision().as_str());
                server_target(
                    &window.get_servers(),
                    &bridge.get_rows(),
                    editable.then_some(&owners),
                    current,
                    delta,
                )
            })
        });
    report::install(window);
    cards::install(window);
    batch::install(window);
    experience::install(window);
    hotkeys::install(window);
    let weak = window.as_weak();
    window
        .global::<PagesBridge>()
        .on_confirm_source(move |id, restore| {
            let Some(window) = weak.upgrade() else { return };
            let bridge = window.global::<PagesBridge>();
            if bridge.get_can_toggle()
                && !window.get_source().provider.is_empty()
                && let Some(message) =
                    source_change(&id, &bridge.get_source_id(), restore, bridge.get_disabled())
            {
                window.invoke_command(message.into());
            }
        });
    let weak = window.as_weak();
    window
        .global::<PagesBridge>()
        .on_setting(move |name, value| {
            if let Some(window) = weak.upgrade()
                && window.global::<PagesBridge>().get_editable()
                && let Some(message) = setting(&name, value)
            {
                window.invoke_command(message.into());
            }
        });
}

fn plural(n: usize, forms: [&str; 3]) -> &str {
    match (n % 100, n % 10) {
        (11..=14, _) => forms[2],
        (_, 1) => forms[0],
        (_, 2..=4) => forms[1],
        _ => forms[2],
    }
}

fn server_count(n: usize, ru: bool) -> String {
    if ru {
        format!("{n} {}", plural(n, ["сервер", "сервера", "серверов"]))
    } else {
        format!("{n} {}", if n == 1 { "server" } else { "servers" })
    }
}

fn section_count(n: usize, countries: usize, whitelist: i32, ru: bool) -> String {
    let count = server_count(n, ru);
    let mut description = if countries == 0 {
        count
    } else if ru {
        format!(
            "{count} в {countries} {}",
            plural(countries, ["стране", "странах", "странах"])
        )
    } else {
        format!(
            "{count} in {countries} {}",
            if countries == 1 {
                "country"
            } else {
                "countries"
            }
        )
    };
    if whitelist > 0 {
        description.push_str(&if ru {
            format!(" · {whitelist} для белых списков")
        } else {
            format!(" · {whitelist} for whitelists")
        });
    }
    description
}

fn entry(index: usize, kind: &str) -> PageRow {
    PageRow {
        item: index as i32,
        kind: kind.into(),
        ..Default::default()
    }
}

struct Layout {
    rows: Vec<PageRow>,
    children: HashMap<SharedString, Vec<PageRow>>,
}

fn layout_with_catalog(
    p: &Pages,
    servers: &ModelRc<ServerRow>,
    previous: &ModelRc<PageRow>,
    ru: bool,
    catalog: &[crate::protocol::Server],
) -> Option<Layout> {
    if p.sections.is_empty() || servers.row_count() > GROUP_LIMIT {
        return None;
    }
    let mut by_id: HashMap<String, usize> = servers
        .iter()
        .enumerate()
        .map(|(i, r)| (r.id.to_string(), i))
        .collect();
    if by_id.len() != servers.row_count() || by_id.contains_key("") {
        return None;
    }
    let mut rows = vec![];
    let mut children = HashMap::new();
    if !p.auto.is_empty() {
        rows.push(entry(by_id.remove(&p.auto)?, "auto"));
    }
    let expanded: HashMap<_, _> = previous
        .iter()
        .filter(|r| r.kind == "country")
        .map(|r| (r.key, r.expanded))
        .collect();
    for section in &p.sections {
        if !matches!(section.kind.as_str(), "subscription" | "own" | "whitelist")
            || section.name.chars().any(char::is_control)
        {
            return None;
        }
        let mut countries: Vec<_> = section
            .countries
            .iter()
            .map(|c| (c, labels(&c.code)))
            .collect();
        countries.sort_by_key(|&(c, (en, russian))| {
            (c.code.is_empty(), if ru { russian } else { en })
        });
        let count = section.members.len()
            + countries.iter().map(|(c, _)| c.members.len()).sum::<usize>();
        let country_count = countries.iter().filter(|(c, _)| !c.code.is_empty()).count();
        let plan = section.plan.as_ref().unwrap_or(&Value::Null);
        let lang = if ru {
            crate::view::Lang::Ru
        } else {
            crate::view::Lang::En
        };
        let quota =
            crate::client::HomeDetails::from_pages(Some(&serde_json::json!({"plan":plan})), lang);
        rows.push(PageRow {
            key: plan["card"].as_str().unwrap_or_default().into(),
            remaining: quota.share.unwrap_or(-1.),
            usage: quota.usage.into(),
            notice: quota.notice.into(),
            updated: plan["updated"].as_str().unwrap_or_default().into(),
            updated_unix: update_stamp(plan)
                .map_or_else(SharedString::new, |s| s.to_string().into()),
            expires: quota.expires.into(),
            kind: section.kind.as_str().into(),
            title: section.name.as_str().into(),
            count: count as i32,
            countries: country_count as i32,
            description: section_count(count, country_count, section.whitelist, ru).into(),
            whitelist: section.whitelist,
            item: -1,
            ..Default::default()
        });
        let offer = |index: usize, id: &str, item: &ServerRow| {
            p.subscription_connect
                && cards::valid_revision(&p.cards.revision)
                && catalog.get(index).is_some_and(|server| {
                    server.availability == crate::protocol::Availability::Available
                        && server.id == id
                        && cards::handle(id)
                        && server.selected == item.selected
                        && (server.selected || (server.selectable && item.selectable))
                })
        };
        for (country, (english, russian)) in countries {
            if !country.code.is_empty()
                && (country.code.len() != 2
                    || !country.code.bytes().all(|c| c.is_ascii_uppercase()))
            {
                return None;
            }
            let mut members = vec![];
            let mut active = false;
            for id in &country.members {
                let index = by_id.remove(id)?;
                let item = servers.row_data(index)?;
                active |= item.selected;
                let mut child = entry(index, "child");
                child.subscription_connect = section.kind == "subscription"
                    && offer(index, id, &item);
                members.push(child);
            }
            let item = if country.selector.is_empty() {
                -1
            } else {
                by_id.remove(&country.selector)? as i32
            };
            let key: SharedString = if item < 0 {
                country.members.first()?.as_str()
            } else {
                country.selector.as_str()
            }
            .into();
            for child in &mut members {
                child.key = key.clone();
            }
            let open = expanded.get(&key).copied().unwrap_or(active);
            rows.push(PageRow {
                kind: "country".into(),
                item,
                key: key.clone(),
                // As in server_label, keep the badge readable without an emoji font.
                code: country.code.as_str().into(),
                title: english.into(),
                russian: russian.into(),
                expanded: open,
                count: members.len() as i32,
                description: server_count(members.len(), ru).into(),
                ..Default::default()
            });
            if open {
                rows.extend(members.iter().cloned())
            }
            children.insert(key, members);
        }
        for id in &section.members {
            let index = by_id.remove(id)?;
            let mut row = entry(index, "server");
            row.personal = section.kind == "own"
                || (section.kind == "whitelist" && p.cards.personal.contains(id));
            if row.personal {
                row.key = id.as_str().into();
            }
            row.subscription_connect = section.kind == "whitelist"
                && !row.personal
                && offer(index, id, &servers.row_data(index)?);
            rows.push(row);
        }
    }
    // Never hide an unsupported profile, a new selector, or a record without decoration.
    if !by_id.is_empty() {
        rows.push(PageRow {
            kind: "other".into(),
            item: -1,
            ..Default::default()
        });
        let mut rest: Vec<_> = by_id.into_values().collect();
        rest.sort_unstable();
        rows.extend(rest.into_iter().map(|i| entry(i, "server")));
    }
    Some(Layout { rows, children })
}

fn toggle(model: &VecModel<PageRow>, children: &HashMap<SharedString, Vec<PageRow>>, index: usize) {
    let Some(mut row) = model.row_data(index) else {
        return;
    };
    if row.kind != "country" {
        return;
    }
    let Some(items) = children.get(&row.key) else {
        return;
    };
    row.expanded = !row.expanded;
    if row.expanded {
        for (i, item) in items.iter().enumerate() {
            model.insert(index + i + 1, item.clone());
        }
    } else {
        for _ in items {
            model.remove(index + 1);
        }
    }
    model.set_row_data(index, row);
}

// Preserve the focused delegate when a refresh only changes its data.
// Check all row kinds before notifying the view about any changed position.
fn grouped_model(previous: &ModelRc<PageRow>, rows: Vec<PageRow>) -> ModelRc<PageRow> {
    if let Some(model) = previous.as_any().downcast_ref::<VecModel<PageRow>>()
        && model.row_count() == rows.len()
    {
        let mut dirty = Vec::new();
        for (i, old) in model.iter().enumerate() {
            if old.kind != rows[i].kind {
                return Rc::new(VecModel::from(rows)).into();
            }
            if old != rows[i] {
                dirty.push(i);
            }
        }
        for i in dirty {
            model.set_row_data(i, rows[i].clone());
        }
        return previous.clone();
    }
    Rc::new(VecModel::from(rows)).into()
}

// A reference without flags retains the same immutable catalog. Cache only the
// two positions, and compare both opaque handles before using those positions.
fn running_pick(
    hint: &Value,
    pages: &Pages,
    rows: &[crate::protocol::Server],
    cached: Option<(i32, i32)>,
) -> Option<(i32, i32)> {
    use crate::protocol::Availability;
    let selector = hint["selector"].as_str()?;
    let member = hint["member"].as_str()?;
    if hint.as_object()?.len() != 2
        || !cards::handle(selector)
        || !cards::handle(member)
        || selector == member
    {
        return None;
    }
    let position = |id: &str, previous: Option<i32>| {
        if let Some(i) = previous.and_then(|n| usize::try_from(n).ok())
            && rows.get(i).is_some_and(|row| row.id == id)
        {
            return Some(i);
        }
        let mut matches = rows.iter().enumerate().filter(|(_, row)| row.id == id);
        let (index, _) = matches.next()?;
        matches.next().is_none().then_some(index)
    };
    let i = position(selector, cached.map(|p| p.0))?;
    let j = position(member, cached.map(|p| p.1))?;
    if !rows[i].selected || rows[j].selected || rows[j].availability != Availability::Available {
        return None;
    }
    // A flat catalog has no country membership lists. Go already validates
    // membership. A grouped catalog must also agree with the displayed group.
    match rows[i].availability {
        Availability::Auto if selector == pages.auto => {}
        Availability::Country if selector != pages.auto => {
            if !pages.sections.is_empty()
                && !pages.sections.iter().any(|section| {
                    section.kind == "subscription"
                        && section.countries.iter().any(|country| {
                            country.selector == selector
                                && !country.code.is_empty()
                                && country.members.iter().any(|id| id == member)
                        })
                })
            {
                return None;
            }
        }
        _ => return None,
    }
    Some((i as i32, j as i32))
}

pub fn update(
    window: &CrownWindow,
    data: Option<&Value>,
    live: Option<&crate::protocol::State>,
    retained: bool,
) {
    let bridge = window.global::<PagesBridge>();
    updates::update(&bridge, data.and_then(|v| v.get("updates")));
    hotkeys::update(&bridge, data.and_then(|v| v.get("hotkeys")));
    experience::update(&bridge, data.and_then(|v| v.get("experience")));
    protection::update(window, data.and_then(|v| v.get("protection")));
    routes::update(window, data.and_then(|v| v.get("routing")));
    if window.get_repair().report.is_empty() {
        bridge.set_saved(Default::default());
    }
    let servers = window.get_servers();
    let p = decode_pages(data, &servers);
    bridge.set_card_method(window.get_settings().method);
    bridge.set_source_id(if p.source_id > 0 {
        p.source_id.to_string().into()
    } else {
        SharedString::new()
    });
    bridge.set_stage(p.repair_stage.as_str().into());
    bridge.set_vpn(p.repair_vpn.as_str().into());
    bridge.set_proxy(p.repair_proxy.as_str().into());
    bridge.set_firewall(p.repair_firewall.as_str().into());
    report::update(window, data.and_then(|v| v.get("repair_details")));
    bridge.invoke_observe();
    bridge.set_disabled(p.disabled);
    bridge.set_can_toggle(p.can_toggle && p.source_id > 0);
    bridge.set_auto_id(p.auto.as_str().into());
    bridge.set_default_route(p.route == "proxy");
    bridge.set_editable(p.editable);
    bridge.set_port(p.port);
    bridge.set_hours(p.refresh_hours.unwrap_or(-1));
    let previous = bridge.get_rows();
    let catalog = live
        .filter(|s| {
            matches!(
                s.phase,
                crate::protocol::Phase::Ready | crate::protocol::Phase::Failed
            ) && s.servers.len() == servers.row_count()
        })
        .map_or(&[][..], |s| &s.servers[..]);
    let personal = data.and_then(|v| flat_personal(&p, v, &servers, catalog));
    let connect = flat_connect(&p, data, !catalog.is_empty(), personal.is_some());
    bridge.set_flat_connect(connect);
    if let Some(ids) = personal {
        bridge.set_flat_personal(Rc::new(VecModel::from(ids)).into());
    } else if bridge.get_flat_personal().row_count() != 0 {
        bridge.set_flat_personal(Default::default());
    }
    let mut grouped = layout_with_catalog(
        &p,
        &servers,
        &previous,
        window.get_language_index() == 0,
        catalog,
    );
    let hint = data.and_then(|v| v.get("running_pick"));
    let invalid_groups = grouped.is_none()
        && data.is_some_and(|v| v.get("sections").is_some() || v.get("indexed_sections").is_some());
    let connected = live.filter(|s| {
        !invalid_groups
            && s.phase == crate::protocol::Phase::Connected
            && s.error != "path_unconfirmed"
            && s.servers.len() == servers.row_count()
    });
    let cached = retained.then(|| (bridge.get_running_selector(), bridge.get_running_member()));
    let (selector, member) = connected
        .and_then(|s| running_pick(hint?, &p, &s.servers, cached))
        .unwrap_or((-1, -1));
    bridge.set_running_selector(selector);
    bridge.set_running_member(member);
    bridge.set_legacy_auto(connected.is_some() && hint.is_none());
    batch::update(
        window,
        data.and_then(|v| v.get("cards")?.get("batch")),
        &p.cards.revision,
        grouped.as_mut().map_or(&mut [], |g| g.rows.as_mut_slice()),
    );
    cards::update(&bridge, &p.cards, data, window.get_language_index() == 0);
    let Some(Layout { rows, children }) = grouped else {
        bridge.set_update_delay(0);
        bridge.on_tick_updates(|| {});
        if previous.row_count() > 0 {
            bridge.set_rows(Default::default());
            bridge.on_toggle(|_| {});
        }
        return;
    };
    // Clock ticks touch only the heading text. Leave the focused model and
    // the expanded countries alone, even at minute, hour and day boundaries.
    let stamps: Vec<_> = p
        .sections
        .iter()
        .filter_map(|section| update_stamp(section.plan.as_ref()?))
        .collect();
    let weak = window.as_weak();
    bridge.on_tick_updates(move || {
        let Some(window) = weak.upgrade() else { return };
        let bridge = window.global::<PagesBridge>();
        if let Ok(now) = SystemTime::now().duration_since(UNIX_EPOCH) {
            let now = now.as_secs();
            bridge.set_update_clock(now.to_string().into());
            bridge.set_update_delay(update_delay(&stamps, now));
        } else {
            bridge.set_update_clock(SharedString::new());
            bridge.set_update_delay(0);
        }
    });
    if window.get_server_times_visible() {
        bridge.invoke_tick_updates();
    }
    let model = grouped_model(&previous, rows);
    if model != previous {
        bridge.set_rows(model.clone());
    }
    // Always install the current children, even when only collapsed groups changed.
    bridge.on_toggle(move |index| {
        if let Some(rows) = model.as_any().downcast_ref::<VecModel<PageRow>>() {
            toggle(rows, &children, index as usize);
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn layout(
        p: &Pages,
        servers: &ModelRc<ServerRow>,
        previous: &ModelRc<PageRow>,
        ru: bool,
    ) -> Option<Layout> {
        layout_with_catalog(p, servers, previous, ru, &[])
    }

    fn list() -> ModelRc<ServerRow> {
        Rc::new(VecModel::from(
            ["auto", "de", "a", "b", "unsupported", "mine", "other"]
                .map(|id| ServerRow {
                    id: id.into(),
                    name: "Repeated display name".into(),
                    selectable: id != "unsupported" && id != "b",
                    selected: id == "b",
                    ..Default::default()
                })
                .to_vec(),
        ))
        .into()
    }

    #[test]
    fn flat_navigation_skips_disabled_rows_and_stops_at_boundaries() {
        let rows = list();
        let target = |i, delta| server_target(&rows, &Default::default(), None, i, delta);
        assert_eq!(target(0, 7), 6);
        assert_eq!(target(6, -7), 0);
        assert_eq!(target(2, 1), 5);
        assert_eq!(target(5, -1), 2);
        assert_eq!(target(0, 3), 5);
        assert_eq!(target(6, -2), 2);
        assert_eq!(target(7, 1), -1);
        assert_eq!(
            server_target(&Default::default(), &Default::default(), None, 0, 1),
            -1
        );
        for i in [0, 6] {
            let mut item = rows.row_data(i).unwrap();
            item.selectable = false;
            rows.set_row_data(i, item);
        }
        assert_eq!(target(1, 7), 5);
        assert_eq!(target(5, -7), 1);
    }

    fn pages() -> Pages {
        let data = json!({
            "auto":"auto", "port":2080, "route":"proxy", "editable":true, "refresh_hours":0,
            "sections":[
                {"kind":"subscription","name":"One","countries":[
                    {"code":"","members":["other"]},
                    {"code":"DE","selector":"de","members":["a","b"]}
                ]},
                {"kind":"own","members":["mine"]}
            ]
        });
        decode_pages(Some(&data), &list())
    }

    #[test]
    fn flat_connect_requires_intentional_omission_and_current_offer() {
        let eligible = |data: &Value, live| {
            let p = decode_pages(Some(data), &Default::default());
            flat_connect(&p, Some(data), live, false)
        };
        let mut data = json!({"cards":{"revision":"11"}});
        assert!(!eligible(&data, true));
        data["subscription_connect"] = json!(true);
        assert!(eligible(&data, true));
        assert!(!eligible(&data, false));
        for key in ["sections", "indexed_sections"] {
            let mut bad = data.clone();
            bad[key] = Value::Null;
            assert!(!eligible(&bad, true));
            bad[key] = json!([]);
            assert!(!eligible(&bad, true));
        }
        data["cards"]["revision"] = json!("0");
        assert!(!eligible(&data, true));
    }

    fn personal_fixture() -> (ModelRc<ServerRow>, Vec<crate::protocol::Server>) {
        use crate::protocol::{Availability, Server};
        let catalog: Vec<_> = (0..5)
            .map(|i| Server {
                id: format!("{:016x}", i + 1),
                name: "Repeated".into(),
                availability: if i == 0 {
                    Availability::Auto
                } else {
                    Availability::Available
                },
                selected: i == 4,
                selectable: i != 4,
            })
            .collect();
        let servers: ModelRc<ServerRow> = Rc::new(VecModel::from(
            catalog
                .iter()
                .map(|s| ServerRow {
                    id: s.id.as_str().into(),
                    fixed: s.availability == Availability::Available,
                    selected: s.selected,
                    selectable: s.selectable,
                    ..Default::default()
                })
                .collect::<Vec<_>>(),
        ))
        .into();
        (servers, catalog)
    }

    #[test]
    fn selected_personal_menu_is_a_bound_navigation_target() {
        let (servers, _) = personal_fixture();
        let selected = servers.row_data(4).unwrap();
        let mut ids = vec![SharedString::new(); 5];
        ids[4] = selected.id.clone();
        let owners: ModelRc<_> = Rc::new(VecModel::from(ids)).into();
        let flat = ModelRc::default();
        let end = || server_target(&servers, &flat, Some(&owners), 0, 5);
        assert_eq!(end(), 4);
        assert_eq!(server_target(&servers, &flat, Some(&owners), 3, 1), 4);
        assert_eq!(server_target(&servers, &flat, None, 0, 5), 3);
        owners.set_row_data(4, servers.row_data(3).unwrap().id);
        assert_eq!(end(), 3);
        owners.set_row_data(4, selected.id.clone());
        let mut selector = selected.clone();
        selector.fixed = false;
        servers.set_row_data(4, selector);
        assert_eq!(end(), 3);
        servers.set_row_data(4, selected);

        let data = json!({"indexed_sections":[{"kind":"own","members":[4,3]}]});
        let p = decode_pages(Some(&data), &servers);
        let rows = layout(&p, &servers, &flat, false).unwrap().rows;
        let grouped: ModelRc<_> = Rc::new(VecModel::from(rows)).into();
        let home = || server_target(&servers, &grouped, Some(&owners), 2, -6);
        assert_eq!(home(), 1);
        assert_eq!(server_target(&servers, &grouped, None, 2, -6), 2);
        let mut row = grouped.row_data(1).unwrap();
        row.personal = false;
        grouped.set_row_data(1, row.clone());
        assert_eq!(home(), 2);
        row.personal = true;
        row.key = servers.row_data(3).unwrap().id;
        grouped.set_row_data(1, row);
        assert_eq!(home(), 2);
    }

    #[test]
    fn selected_personal_menu_at_catalog_limit() {
        let mut rows = Vec::new();
        let mut grants = Vec::new();
        for index in 0..32_768 {
            let id: SharedString = format!("{index:016x}").as_str().into();
            grants.push(id.clone());
            rows.push(ServerRow {
                id,
                selected: index == 32_767,
                selectable: index != 32_767,
                fixed: true,
                ..Default::default()
            });
        }
        let servers = Rc::new(VecModel::from(rows)).into();
        let owners = Rc::new(VecModel::from(grants)).into();
        let flat = ModelRc::default();
        let jump = |i, delta| server_target(&servers, &flat, Some(&owners), i, delta);
        assert_eq!(jump(0, 32_768), 32_767);
        assert_eq!(jump(32_760, 7), 32_767);
        assert_eq!(jump(32_767, -1), 32_766);
    }

    #[test]
    fn flat_own_ranges_match_the_mask_or_disable_flat_actions() {
        let (servers, mut catalog) = personal_fixture();
        let data = json!({
            "cards":{"revision":"11"}, "own":3, "subscription_connect":true,
            "flat_own":[[1,2],[3,5]]
        });
        let decode = |v: &Value, live: &[crate::protocol::Server]| {
            let p = decode_pages(Some(v), &servers);
            let ids = flat_personal(&p, v, &servers, live);
            let connect = flat_connect(&p, Some(v), true, ids.is_some());
            assert_eq!(connect, ids.is_some());
            ids
        };
        let mut mask = data.clone();
        mask.as_object_mut().unwrap().remove("flat_own");
        mask["flat_personal"] = json!("a1");
        let ids = decode(&data, &catalog).unwrap();
        assert_eq!(ids, decode(&mask, &catalog).unwrap());
        for ranges in [
            json!(null),
            json!("13"),
            json!([]),
            json!([1, 4]),
            json!([[1, 4, 5]]),
            json!([[1, 4], null]),
            json!([[1, 4], [4, 4]]),
            json!([[1, 2], [2, 4]]),
            json!([[1, 3], [2, 3]]),
            json!([[3, 5], [1, 2]]),
            json!([[3, 1]]),
            json!([[3, 6]]),
            json!([[0, 3]]),
            json!([[1, 5]]),
            json!([[1, 3]]),
            json!([[1, 4.0]]),
            json!([["1", 4]]),
            json!([[-1, 2]]),
            json!([[1, u64::MAX]]),
        ] {
            let mut bad = data.clone();
            bad["flat_own"] = ranges;
            assert!(decode(&bad, &catalog).is_none());
        }
        for key in ["flat_personal", "sections", "indexed_sections", "own"] {
            let mut bad = data.clone();
            bad[key] = Value::Null;
            assert!(decode(&bad, &catalog).is_none());
        }
        let mut both = data.clone();
        both["flat_personal"] = json!("a1");
        assert!(decode(&both, &catalog).is_none());
        let mut bad = data.clone();
        bad["cards"]["revision"] = json!("0");
        assert!(decode(&bad, &catalog).is_none());
        catalog.swap(1, 2);
        assert!(decode(&data, &catalog).is_none());
    }

    #[test]
    fn flat_personal_binds_only_current_fixed_handles() {
        use crate::protocol::{Availability, Server};
        let (servers, mut catalog) = personal_fixture();
        let data = json!({"cards":{"revision":"11"},"own":3,"flat_personal":"a1"});
        let decode = |v: &Value, live: &[Server]| {
            flat_personal(&decode_pages(Some(v), &servers), v, &servers, live)
        };
        let ids = decode(&data, &catalog).unwrap();
        assert_eq!(ids.len(), 5);
        for (i, id) in ids.iter().enumerate() {
            if matches!(i, 1 | 3 | 4) {
                assert_eq!(id.as_str(), catalog[i].id.as_str());
            } else {
                assert!(id.is_empty());
            }
        }
        for mask in ["", "a", "a10", "A1", "g1", "a2", "b0", "a0", "é"] {
            let mut bad = data.clone();
            bad["flat_personal"] = json!(mask);
            assert!(decode(&bad, &catalog).is_none());
        }
        for key in ["sections", "indexed_sections", "own", "flat_personal"] {
            let mut bad = data.clone();
            bad[key] = Value::Null;
            assert!(decode(&bad, &catalog).is_none());
        }
        let mut bad = data.clone();
        bad["cards"]["revision"] = json!("01");
        assert!(decode(&bad, &catalog).is_none());
        assert!(decode(&data, &catalog[..4]).is_none());
        catalog.swap(1, 2);
        assert!(decode(&data, &catalog).is_none());
        catalog.swap(1, 2);
        catalog[1].availability = Availability::Country;
        assert!(decode(&data, &catalog).is_none());
        catalog[1].availability = Availability::Available;
        catalog[1].selectable = false;
        assert!(decode(&data, &catalog).is_none());
    }

    #[test]
    fn subscription_connect_requires_an_available_current_member_and_owner_offer() {
        use crate::protocol::{Availability, Server};
        let id = "0000000000000012";
        let servers: ModelRc<ServerRow> = Rc::new(VecModel::from(vec![ServerRow {
            id: id.into(),
            selectable: true,
            ..Default::default()
        }]))
        .into();
        let mut catalog = [Server {
            id: id.into(),
            name: "Node".into(),
            availability: Availability::Available,
            selected: false,
            selectable: true,
        }];
        let mut data = json!({
            "cards":{"revision":"11","prepare":true,"edit":true},
            "indexed_sections":[{"kind":"subscription","countries":[{"code":"DE","members":[0]}]}]
        });
        let offered = |data: &Value, catalog: &[Server]| {
            let pages = decode_pages(Some(data), &servers);
            assert_eq!(pages.cards.revision, "11");
            let view = layout_with_catalog(&pages, &servers, &Default::default(), true, catalog)
                .unwrap();
            let child = &view.children.values().next().unwrap()[0];
            assert!(!child.personal);
            child.subscription_connect
        };
        assert!(!offered(&data, &catalog));
        data["subscription_connect"] = json!("true");
        assert!(!offered(&data, &catalog));
        data["subscription_connect"] = json!(true);
        assert!(offered(&data, &catalog));
        assert!(!offered(&data, &[]));
        for kind in ["whitelist", "own"] {
            data["indexed_sections"][0]["kind"] = json!(kind);
            assert!(!offered(&data, &catalog));
        }
        let whitelist = |personal: bool, catalog: &[Server]| {
            let mut data = data.clone();
            data["indexed_sections"] = json!([{"kind":"whitelist","members":[0]}]);
            if personal {
                data["cards"]["personal"] = json!([id]);
            }
            let pages = decode_pages(Some(&data), &servers);
            let view = layout_with_catalog(&pages, &servers, &Default::default(), true, catalog)
                .unwrap();
            let row = &view.rows[1];
            assert_eq!(row.personal, personal);
            row.subscription_connect
        };
        assert!(whitelist(false, &catalog));
        assert!(!whitelist(true, &catalog));
        assert!(!whitelist(false, &[]));
        catalog[0].availability = Availability::Country;
        assert!(!whitelist(false, &catalog));
        catalog[0].availability = Availability::Available;
        data["indexed_sections"][0]["kind"] = json!("subscription");
        catalog[0].selectable = false;
        assert!(!offered(&data, &catalog));
        catalog[0].selectable = true;
        catalog[0].availability = Availability::Unsupported;
        assert!(!offered(&data, &catalog));
        catalog[0].availability = Availability::Available;
        catalog[0].id = "0000000000000013".into();
        assert!(!offered(&data, &catalog));
    }

    #[test]
    fn running_member_tracks_ids_even_when_names_match_and_selection_is_locked() {
        use crate::protocol::{Availability, Server};
        let auto = "0000000000000001";
        let de = "0000000000000002";
        let a = "0000000000000003";
        let b = "0000000000000004";
        let other = "0000000000000005";
        let row = |id: &str, availability, selected| Server {
            id: id.into(),
            name: "Repeated".into(),
            availability,
            selected,
            selectable: false,
        };
        let mut rows = [
            row(auto, Availability::Auto, false),
            row(de, Availability::Country, true),
            row(a, Availability::Available, false),
            row(b, Availability::Available, false),
            row(other, Availability::Available, false),
        ];
        let group = json!({"auto":auto, "sections":[{"kind":"subscription","countries":[
            {"code":"DE","selector":de,"members":[a,b]}, {"code":"NL","members":[other]}
        ]}]});
        let mut pages = decode_pages(Some(&group), &Default::default());
        let pick = |selector: &str, member: &str| json!({"selector":selector, "member":member});
        let cached = running_pick(&pick(de, a), &pages, &rows, None);
        assert_eq!(cached, Some((1, 2)));
        assert_eq!(running_pick(&pick(de, b), &pages, &rows, cached), Some((1, 3)));
        assert_eq!(running_pick(&pick(de, other), &pages, &rows, cached), None);
        assert_eq!(running_pick(&pick(auto, a), &pages, &rows, cached), None);
        pages.sections.clear();
        assert_eq!(running_pick(&pick(de, b), &pages, &rows, None), Some((1, 3)));
        rows[1].selected = false;
        rows[0].selected = true;
        assert_eq!(running_pick(&pick(auto, a), &pages, &rows, cached), Some((0, 2)));
        assert_eq!(running_pick(&pick(de, a), &pages, &rows, cached), None);
        rows[0].availability = Availability::Available;
        assert_eq!(running_pick(&pick(auto, a), &pages, &rows, cached), None);
    }

    #[test]
    fn malformed_running_pick_does_not_discard_other_page_settings() {
        use crate::protocol::{Availability, Server};
        let auto = "0000000000000001";
        let member = "0000000000000002";
        let mut rows = [auto, member].map(|id| Server {
            id: id.into(),
            name: "Server".into(),
            availability: if id == auto {
                Availability::Auto
            } else {
                Availability::Available
            },
            selected: id == auto,
            selectable: false,
        });
        for hint in [
            Value::Null,
            json!("unexpected"),
            json!({"selector":auto,"member":42}),
            json!({"selector":auto,"member":member,"name":"unexpected"}),
            json!({"selector":auto,"member":"0000000000000003"}),
            json!({"selector":auto,"member":auto}),
        ] {
            let data = json!({"auto":auto,"port":2080,"running_pick":hint});
            let pages = decode_pages(Some(&data), &Default::default());
            assert_eq!(pages.port, 2080);
            assert_eq!(running_pick(&hint, &pages, &rows, None), None);
        }
        let pages = decode_pages(Some(&json!({"auto":auto})), &Default::default());
        let hint = json!({"selector":auto,"member":member});
        rows[1].availability = Availability::Unsupported;
        assert_eq!(running_pick(&hint, &pages, &rows, None), None);
        rows[1].availability = Availability::Available;
        rows[1].id = "foreign".into();
        let bad = json!({"selector":auto,"member":"foreign"});
        assert_eq!(running_pick(&bad, &pages, &rows, None), None);
    }

    #[test]
    fn subscription_age_follows_qt_boundaries_and_stops_after_a_day() {
        let stamp = 2_208_988_800_u64;
        let date = "2040-01-01 00:00";
        for (elapsed, delay, en, ru) in [
            (0, 60, "just now", "только что"),
            (59, 1, "just now", "только что"),
            (60, 60, "1 min ago", "1 мин назад"),
            (3599, 1, "59 min ago", "59 мин назад"),
            (3600, 3600, "1 h ago", "1 ч назад"),
            (86_399, 1, "23 h ago", "23 ч назад"),
            (86_400, 0, "2040-01-01 00:00 UTC", "2040-01-01 00:00 UTC"),
        ] {
            let now = stamp + elapsed;
            assert_eq!(update_delay(&[stamp], now), delay);
            for (russian, expected) in [
                (true, format!("Обновлено {ru}")),
                (false, format!("Updated {en}")),
            ] {
                assert_eq!(
                    updated_label(date, &stamp.to_string(), &now.to_string(), russian),
                    expected
                );
            }
        }
        assert_eq!(update_delay(&[], stamp), 0);
        assert_eq!(
            update_delay(&[stamp - 3600, stamp - 58, stamp - 86_400], stamp),
            2
        );
        assert_eq!(update_age(stamp, stamp - 1), Some(0));
    }

    #[test]
    fn subscription_age_preserves_the_absolute_label_for_legacy_or_invalid_hints() {
        let date = "2040-01-01 00:00 UTC";
        let mut p = pages();
        let render = |pages: &Pages| {
            let layout = layout(pages, &list(), &Default::default(), false).unwrap();
            layout.rows[1].clone()
        };
        for bad in [Value::Null, json!(0), json!(-1), json!("42"), json!(u64::MAX)] {
            p.sections[0].plan = Some(json!({"updated":date,"updated_unix":bad}));
            let row = render(&p);
            assert!(row.updated_unix.is_empty());
            assert_eq!(
                updated_label(&row.updated, &row.updated_unix, "42", false),
                format!("Updated {date}")
            );
        }
        p.sections[0].plan = Some(json!({"updated":date,"updated_unix":2_208_988_800_u64}));
        let row = render(&p);
        assert_eq!(row.updated_unix, "2208988800");
        assert_eq!(
            updated_label(&row.updated, &row.updated_unix, "", true),
            format!("Обновлено {date}")
        );
        assert!(update_stamp(&json!({"updated_unix":42})).is_none());
    }

    #[test]
    fn indexed_sections_keep_all_servers_and_omit_zero_countries() {
        for count in [1002_usize, 1024, 1025, 2002, 2048, 2049] {
            let servers: ModelRc<ServerRow> = Rc::new(VecModel::from(
                (0..count)
                    .map(|i| ServerRow {
                        id: format!("{:016x}", i + 1).into(),
                        selected: i == 0,
                        selectable: i != 0 && i != count - 2,
                        ..Default::default()
                    })
                    .collect::<Vec<_>>(),
            ))
            .into();
            let members: Vec<_> = (0..count).collect();
            let data = json!({"indexed_sections":[{
                "kind":"subscription","name":"Alpine","plan":{"card":"1111111111111111"},
                "countries":[{"code":"","members":members}]
            }]});
            let p = decode_pages(Some(&data), &servers);
            if count > 2048 {
                assert!(layout(&p, &servers, &Default::default(), false).is_none());
                continue;
            }
            for ru in [false, true] {
                let Layout { rows, children } =
                    layout(&p, &servers, &Default::default(), ru).unwrap();
                assert_eq!(rows.len(), count + 2);
                assert_eq!(rows[0].key, "1111111111111111");
                assert_eq!(rows[0].countries, 0);
                assert_eq!(rows[0].count, count as i32);
                if count == 1002 {
                    let description = if ru {
                        "1002 сервера"
                    } else {
                        "1002 servers"
                    };
                    assert_eq!(rows[0].description, description);
                }
                assert!(rows[1].expanded);
                assert_eq!(rows[1].key, "0000000000000001");
                assert_eq!(rows[1].title, "Other");
                assert_eq!(rows[1].russian, "Другие");
                let model = Rc::new(VecModel::from(rows));
                let displayed = model.clone().into();
                let target = |i, delta| server_target(&servers, &displayed, None, i, delta);
                let last = count as i32 + 1;
                assert_eq!(target(1, 1), 3);
                assert_eq!(target(1, last), last);
                assert_eq!(target(last, -1), last - 2);
                assert_eq!(model.row_data(last as usize).unwrap().item, last - 2);
                toggle(&model, &children, 1);
                assert_eq!(model.row_count(), 2);
                assert_eq!(target(1, 1), 1);
                toggle(&model, &children, 1);
                assert_eq!(target(last, -last), 1);
            }
        }
    }

    fn indexed_pages() -> Value {
        json!({
            "auto":"auto", "port":2080, "route":"proxy", "editable":true, "refresh_hours":0,
            "indexed_sections":[
                {"kind":"subscription","name":"One","countries":[
                    {"code":"","members":[6]},
                    {"code":"DE","selector":"de","members":[2,3]}
                ]},
                {"kind":"own","members":[5]}
            ]
        })
    }

    #[test]
    fn indexed_sections_resolve_current_rows_and_keep_opaque_selectors() {
        let servers = list();
        let data = indexed_pages();
        let p = decode_pages(Some(&data), &servers);
        let initial = layout(&p, &servers, &Default::default(), true).unwrap();
        let legacy = layout(&pages(), &servers, &Default::default(), true).unwrap();
        assert!(initial.rows == legacy.rows);
        assert!(initial.children == legacy.children);
        let previous = grouped_model(&Default::default(), initial.rows);
        // Same positions after a catalog replacement now mean different handles.
        let a = servers.row_data(2).unwrap();
        let b = servers.row_data(3).unwrap();
        servers.set_row_data(2, b);
        servers.set_row_data(3, a);
        let p = decode_pages(Some(&data), &servers);
        assert_eq!(p.sections[0].countries[1].members, ["b", "a"]);
        assert_eq!(p.sections[1].members, ["mine"]);
        let rebuilt = layout(&p, &servers, &previous, false).unwrap();
        assert_eq!(rebuilt.rows[0].item, 0);
        assert_eq!(rebuilt.rows[2].key, "de");
        assert_eq!(rebuilt.rows[2].item, 1);
        assert_eq!(rebuilt.rows[5].key, "other");
        assert!(rebuilt.rows[7].personal);
        assert_eq!(rebuilt.rows.last().unwrap().item, 4);
        let displayed = grouped_model(&previous, rebuilt.rows);
        assert_eq!(server_target(&servers, &displayed, None, 2, 1), 4);
        assert_eq!(server_target(&servers, &displayed, None, 4, 1), 5);
        assert_eq!(server_target(&servers, &displayed, None, 2, 10), 7);
    }

    #[test]
    fn indexed_sections_fail_flat_without_resetting_settings() {
        let servers = list();
        let reject = |data: &Value| {
            let p = decode_pages(Some(data), &servers);
            assert_eq!(p.port, 2080);
            assert_eq!(p.route, "proxy");
            assert!(p.editable);
            assert_eq!(p.refresh_hours, Some(0));
            assert!(layout(&p, &servers, &Default::default(), false).is_none());
        };
        for bad in [
            json!(-1),
            json!(7),
            json!(u64::MAX),
            json!(2.0),
            json!(true),
            json!("2"),
            json!("a"),
            Value::Null,
            json!({}),
            json!([2]),
            json!(0),
            json!(1),
            json!(3),
            json!(5),
            json!(6),
        ] {
            let mut data = indexed_pages();
            data["indexed_sections"][0]["countries"][1]["members"][0] = bad;
            reject(&data);
        }
        let mut data = indexed_pages();
        data["indexed_sections"][1]["members"] = json!(["mine"]);
        reject(&data);
        let mut data = indexed_pages();
        data["indexed_sections"][0]["countries"][1]["selector"] = json!(1);
        reject(&data);
        let mut data = indexed_pages();
        data["sections"] = json!([{"kind":"own","members":["mine"]}]);
        reject(&data);
        data["indexed_sections"] = Value::Null;
        reject(&data);
        data.as_object_mut().unwrap().remove("indexed_sections");
        data["sections"][0]["members"] = json!([5]);
        reject(&data);

        // A duplicate or missing handle in the underlying list cannot be grouped.
        let mut unsupported = servers.row_data(4).unwrap();
        for id in ["a", ""] {
            unsupported.id = id.into();
            servers.set_row_data(4, unsupported.clone());
            reject(&indexed_pages());
        }
    }

    #[test]
    fn grouped_navigation_preserves_model_on_refresh_and_uses_current_children() {
        let servers = list();
        let mut p = pages();
        let initial = layout(&p, &servers, &Default::default(), true).unwrap();
        let model = grouped_model(&Default::default(), initial.rows);
        assert_eq!(model.row_data(3).unwrap().item, 2);
        p.sections[0].countries[1].members.swap(0, 1);
        let swapped = layout(&p, &servers, &model, true).unwrap();
        let refreshed = grouped_model(&model, swapped.rows);
        assert!(refreshed == model);
        assert_eq!(model.row_data(3).unwrap().item, 3);
        assert_eq!(model.row_data(4).unwrap().item, 2);
        assert_eq!(server_target(&servers, &model, None, 2, 1), 4);

        let visible = model.as_any().downcast_ref::<VecModel<PageRow>>().unwrap();
        toggle(visible, &swapped.children, 2);
        p.sections[0].countries[1].members.swap(0, 1);
        let collapsed = layout(&p, &servers, &model, true).unwrap();
        assert!(grouped_model(&model, collapsed.rows) == model);
        toggle(visible, &collapsed.children, 2);
        assert_eq!(model.row_data(3).unwrap().item, 2);
        assert_eq!(model.row_data(4).unwrap().item, 3);

        let mut incompatible: Vec<_> = model.iter().collect();
        incompatible[3].item = 3;
        incompatible[4].kind = "server".into();
        assert!(grouped_model(&model, incompatible) != model);
        assert_eq!(model.row_data(3).unwrap().item, 2);
        assert!(grouped_model(&model, Vec::new()) != model);
    }

    #[test]
    fn grouped_navigation_follows_expansion_and_country_roles() {
        let servers = list();
        let Layout { rows, children } =
            layout(&pages(), &servers, &Default::default(), true).unwrap();
        let model = Rc::new(VecModel::from(rows));
        let displayed = model.clone().into();
        let target = |i, delta| server_target(&servers, &displayed, None, i, delta);
        // Auto, heading, Germany, child, selected child, Other, heading, personal,
        // heading, unsupported. The last selectable item is the personal row.
        assert_eq!(target(0, 1), 2);
        assert_eq!(target(2, 1), 3);
        assert_eq!(target(3, 1), 5);
        assert_eq!(target(0, 4), 5);
        assert_eq!(target(7, -3), 3);
        assert_eq!(target(0, 10), 7);
        assert_eq!(target(7, -10), 0);
        assert_eq!(model.row_data(3).unwrap().key, "de");
        toggle(&model, &children, 3);
        assert_eq!(model.row_count(), 10);
        toggle(&model, &children, 2);
        assert_eq!(target(2, 1), 3);
        assert_eq!(target(3, 1), 5);
        toggle(&model, &children, 3);
        assert_eq!(target(3, 1), 4);
        assert_eq!(model.row_data(4).unwrap().kind, "child");
        assert_eq!(model.row_data(4).unwrap().key, "other");
        assert_eq!(target(4, -1), 3);
        assert_eq!(target(4, 1), 6);
    }

    #[test]
    fn grouped_navigation_rechecks_locked_and_missing_targets() {
        let servers = list();
        let layout = layout(&pages(), &servers, &Default::default(), false).unwrap();
        let displayed: ModelRc<_> = Rc::new(VecModel::from(layout.rows)).into();
        let target = |i, delta| server_target(&servers, &displayed, None, i, delta);
        assert_eq!(target(0, 1), 2);
        let mut country = servers.row_data(1).unwrap();
        country.selectable = false;
        servers.set_row_data(1, country.clone());
        assert_eq!(target(0, 1), 3);
        country.selectable = true;
        country.id = "replaced".into();
        servers.set_row_data(1, country);
        assert_eq!(target(0, 1), 3);
        let mut other = displayed.row_data(5).unwrap();
        other.key = SharedString::default();
        displayed.set_row_data(5, other);
        assert_eq!(target(3, 1), 7);
        assert_eq!(target(10, -1), -1);
    }

    #[test]
    fn country_labels_cover_the_table_and_preserve_unknown_codes() {
        for line in include_str!("countries.tsv").lines() {
            let mut fields = line.split('\t');
            let code = fields.next().unwrap();
            let names = (fields.next().unwrap(), fields.next().unwrap());
            assert_eq!(labels(code), names);
            assert!(fields.next().is_none());
        }
        assert_eq!(labels(""), ("Other", "Другие"));
        for code in ["ZZ", "de", "DE ", "Я"] {
            assert_eq!(labels(code), (code, code));
        }
    }

    #[test]
    fn country_order_is_localized_and_stable_with_other_last() {
        let servers = list();
        let data = json!({"sections":[{"kind":"subscription","countries":[
            {"code":"","members":["other"]},
            {"code":"GB","members":["mine"]},
            {"code":"DE","members":["de"]},
            {"code":"GB","members":["a"]},
            {"code":"ZZ","members":["b"]}
        ]}]});
        let mut p = decode_pages(Some(&data), &servers);
        for (ru, expected) in [
            (false, ["de", "mine", "a", "b", "other"]),
            (true, ["b", "mine", "a", "de", "other"]),
        ] {
            let shown = layout(&p, &servers, &Default::default(), ru).unwrap();
            let keys: Vec<_> = shown
                .rows
                .iter()
                .filter(|r| r.kind == "country")
                .map(|r| r.key.as_str())
                .collect();
            assert_eq!(keys, expected);
        }
        for code in ["de", "DE ", "Я"] {
            p.sections[0].countries[0].code = code.into();
            assert!(layout(&p, &servers, &Default::default(), true).is_none());
        }
    }

    #[test]
    fn catalog_rows_are_handles_not_display_names() {
        let p = pages();
        let servers = list();
        let Layout { rows, children } = layout(&p, &servers, &Default::default(), true).unwrap();
        assert_eq!(rows[0].item, 0);
        assert_eq!(rows[1].countries, 1, "Other is not a country");
        assert_eq!(rows[2].russian, "Германия");
        assert_eq!(rows[2].code, "DE");
        assert_eq!(rows[2].item, 1);
        assert!(
            rows[2].expanded,
            "show the current selection on first visit"
        );
        assert_eq!((rows[3].item, rows[4].item), (2, 3));
        assert_eq!(rows[5].item, -1, "Other has no country selector");
        assert_eq!(
            rows.last().unwrap().item,
            4,
            "keep unsupported profiles visible"
        );
        let model = Rc::new(VecModel::from(rows));
        toggle(&model, &children, 2);
        let previous = model.clone().into();
        let refreshed = layout(&p, &servers, &previous, false).unwrap();
        assert!(!refreshed.rows[2].expanded);
        assert_eq!(refreshed.rows[2].code, "DE");
        assert_eq!(refreshed.rows[3].title, "Other");
        assert!(refreshed.rows[3].code.is_empty());
        toggle(&model, &children, 3);
        assert_eq!(model.row_data(4).unwrap().item, 6);
        toggle(&model, &children, 2);
        assert_eq!(model.row_data(6).unwrap().item, 6);
    }

    #[test]
    fn server_expiry_line_uses_the_group_notice_and_language() {
        let mut p = pages();
        for (code, ru, label, warning) in [
            ("expired", true, "Истекла", "Срок подписки истёк."),
            ("expired", false, "Expired", "Subscription expired."),
            ("low", true, "Действует до", "Осталось мало трафика."),
            ("low", false, "Expires", "Traffic quota is running low."),
        ] {
            p.sections[0].plan = Some(json!({"notice":code,"expires":"2026-03-04 01:02"}));
            let shown = layout(&p, &list(), &Default::default(), ru).unwrap();
            assert_eq!(
                shown.rows[1].expires.as_str(),
                format!("{label} 2026-03-04 01:02 UTC")
            );
            assert_eq!(shown.rows[1].notice, warning);
            assert!(shown.rows[6].expires.is_empty());
        }
    }

    #[test]
    fn device_refusals_stay_on_their_subscription_heading() {
        use crate::catalog::ResultLabel;
        use crate::view::Lang;
        let mut p = pages();
        for (code, label) in [
            ("deviceblocked", ResultLabel::DeviceBlocked),
            ("devicerequired", ResultLabel::DeviceRequired),
        ] {
            p.sections[0].plan = Some(json!({"notice":code}));
            for lang in [Lang::En, Lang::Ru] {
                let shown = layout(&p, &list(), &Default::default(), lang == Lang::Ru).unwrap();
                assert_eq!(shown.rows[1].notice, label.plan_message(lang));
                assert!(shown.rows[6].notice.is_empty());
            }
        }
        p.sections[0].plan = Some(json!({"notice":"devicerequired\n"}));
        let shown = layout(&p, &list(), &Default::default(), false).unwrap();
        assert!(shown.rows[1].notice.is_empty());
    }

    #[test]
    fn quota_follows_its_group_even_with_duplicate_labels() {
        let mut p = pages();
        p.sections[0].plan = Some(
            json!({"used":750,"total":1000,"notice":"limit","updated":"2026-02-14 08:00 UTC"}),
        );
        p.sections[1].name = "One".into();
        let layout = layout(&p, &list(), &Default::default(), false).unwrap();
        assert_eq!(layout.rows[1].remaining, 0.25);
        assert!(layout.rows[1].notice.contains("device"));
        assert_eq!(layout.rows[1].updated, "2026-02-14 08:00 UTC");
        assert_eq!(layout.rows[6].remaining, -1.);
        assert!(layout.rows[6].notice.is_empty());
    }

    #[test]
    fn missing_or_inconsistent_layout_preserves_flat_browser() {
        let servers = list();
        let build = |p: &Pages| layout(p, &servers, &Default::default(), false);
        assert!(build(&Pages::default()).is_none());
        let mut p = pages();
        p.sections[1].members.push("a".into());
        assert!(build(&p).is_none());
        p.sections[1].members = vec!["unknown".into()];
        assert!(build(&p).is_none());
        p.sections[1].members = vec!["de".into()];
        assert!(build(&p).is_none());
    }

    #[test]
    fn source_confirmation_cannot_follow_navigation_or_reverse_direction() {
        let nonce = i64::MAX.to_string();
        assert_eq!(
            source_change(&nonce, &nonce, false, false).unwrap(),
            format!("pages:{{\"disable_source\":{nonce}}}")
        );
        assert_eq!(
            source_change("7", "7", true, true).unwrap(),
            "pages:{\"restore_source\":7}"
        );
        assert_eq!(source_change("7", "8", true, true), None);
        assert_eq!(source_change("7", "7", false, true), None);
        assert_eq!(source_change("0", "0", false, false), None);
        assert_eq!(source_change("1.0", "1.0", false, false), None);
    }

    #[test]
    fn section_counts_omit_zero_countries_and_keep_whitelists() {
        assert_eq!(section_count(1, 0, 0, false), "1 server");
        assert_eq!(section_count(1, 0, 0, true), "1 сервер");
        assert_eq!(section_count(3, 0, 2, false), "3 servers · 2 for whitelists");
        assert_eq!(section_count(3, 0, 2, true), "3 сервера · 2 для белых списков");
    }

    #[test]
    fn cards_use_qt_count_forms() {
        assert_eq!(section_count(21, 1, 0, false), "21 servers in 1 country");
        assert_eq!(
            section_count(12, 2, 4, false),
            "12 servers in 2 countries · 4 for whitelists"
        );
        assert_eq!(section_count(21, 1, 0, true), "21 сервер в 1 стране");
        assert_eq!(
            section_count(12, 2, 4, true),
            "12 серверов в 2 странах · 4 для белых списков"
        );
        assert_eq!(server_count(102, true), "102 сервера");
    }

    #[test]
    fn settings_only_send_supported_values() {
        for port in 2080..=2095 {
            assert_eq!(
                setting("port", port),
                Some(format!("pages:{{\"port\":{port}}}"))
            );
        }
        for h in [0, 1, 6, 12, 24] {
            assert_eq!(
                setting("refresh_hours", h),
                Some(format!("pages:{{\"refresh_hours\":{h}}}"))
            );
        }
        for (name, value) in [
            ("port", 2079),
            ("port", 2096),
            ("port", -1),
            ("refresh_hours", 2),
            ("restore_source", 1),
        ] {
            assert!(setting(name, value).is_none());
        }
    }
}
