//! Home game. Only Go advances a run and stores outcomes. This module owns
//! the viewport, gestures, frame pacing, one-shot effects and local artwork.
mod activity;
mod audio;
mod places;
mod scene;

use crate::ui::{CrownWindow, GameBridge};
use serde::Deserialize;
use serde_json::{Value, json};
use slint::{ComponentHandle, SharedString, VecModel};
use std::{
    cell::RefCell,
    rc::Rc,
    time::{Duration, Instant},
};

#[derive(Default, Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Frame {
    winter: bool,
    holiday: bool,
    intro: bool,
    paused: bool,
    sample: bool,
    save_failed: bool,
    best: i32,
    volume: i32,
    muted: bool,
    visits: Option<Vec<usize>>,
    course: Option<Course>,
    first_hill: i32,
    hills: Option<Vec<[Key; 6]>>,
}
#[derive(Clone, Copy, Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Key {
    x: f64,
    y: f64,
    m: f64,
}
#[derive(Clone, Copy, Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Item {
    kind: u8,
    x: f64,
    y: f64,
    length: f64,
}
#[derive(Deserialize)]
struct View {
    #[serde(rename = "ID")]
    id: usize,
    #[serde(rename = "X")]
    x: f64,
    #[serde(rename = "Seen")]
    seen: bool,
}
#[derive(Default, Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Course {
    over: bool,
    shield: bool,
    airborne: bool,
    time: f64,
    distance: f64,
    height: f64,
    speed: f64,
    pitch: f64,
    rotation: f64,
    camera: f64,
    lens: f64,
    landing: f64,
    boost: f64,
    boost_duration: f64,
    score: i32,
    flips: i32,
    streak: i32,
    pending: i32,
    reward: i32,
    notice: String,
    rail: Option<Item>,
    items: Option<Vec<Item>>,
    views: Option<Vec<View>>,
    sounds: Option<Vec<usize>>,
    seed: f64,
}

impl Course {
    fn items(&self) -> &[Item] {
        self.items.as_deref().unwrap_or_default()
    }
    fn views(&self) -> &[View] {
        self.views.as_deref().unwrap_or_default()
    }
    fn hint(&self, winter: bool, paused: bool, width: i32, ru: bool) -> String {
        let tr = |en: &str, rus: &str| if ru { rus.to_owned() } else { en.to_owned() };
        if paused {
            return tr("Paused", "Пауза");
        }
        if winter {
            let turns = (self.rotation / std::f64::consts::TAU + 0.12) as i32;
            if turns > 0 {
                return format!("{} ×{turns}", tr("Flip", "Сальто"));
            }
            if self.pending > 0 {
                return format!(
                    "{} · {} × {}",
                    tr("Combo", "Комбо"),
                    self.pending,
                    self.streak
                );
            }
            match self.notice.as_str() {
                "ramp" => return tr("Ramp", "Трамплин"),
                "combo" => return format!("{} +{}", tr("Combo", "Комбо"), self.reward),
                "smash" => return tr("Smashed +3", "Разбито +3"),
                "landing" => return tr("Land on your skis", "Приземлитесь на лыжи"),
                "collision" => return tr("Collision", "Столкновение"),
                "protected" => return tr("Shield", "Щит"),
                "lost" => return tr("Shield broken", "Щит разбит"),
                _ => {}
            }
            if self.time < 2.1 {
                return tr("Jump before the rock", "Прыжок перед камнем");
            }
            if self.time < 8.
                && self.items().iter().any(|o| {
                    o.kind == 7 && o.x > self.distance && o.x - self.distance < self.speed * 1.35
                })
            {
                return if self.rail.is_some() {
                    tr("Jump to the second cable", "Прыжок на второй трос")
                } else {
                    tr("Jump onto the cable", "Прыгните на трос")
                };
            }
        } else if !self.over && self.time < 15. {
            for item in self.items() {
                if !(-0.08..=1.38).contains(&(item.x - self.time)) {
                    continue;
                }
                match item.kind {
                    5 => return tr("Run under the bat", "Бегите под летучей мышью"),
                    3 => return tr("Jump again in the air", "Прыгните ещё раз в воздухе"),
                    4 => return tr("Jump over the crate", "Перепрыгните ящик"),
                    2 => return tr("Click or press Space to jump", "Клик или пробел — прыжок"),
                    _ => {}
                }
            }
        }
        for v in self.views() {
            if v.seen && (v.x + 32. - f64::from(width / 4)).abs() < f64::from(width) * 0.09 {
                return places::name(v.id, ru);
            }
        }
        if self.boost > 0. {
            tr("Smash rocks", "Разбивайте камни")
        } else if self.shield {
            tr("Shield", "Щит")
        } else {
            String::new()
        }
    }
}

#[derive(Default)]
struct Display {
    frame: Frame,
    backdrop: Option<scene::IdleBackdrop>,
    width: i32,
    height: i32,
    dark: bool,
    connected: bool,
    hover: bool,
    ru: bool,
    reduced: bool,
    origin: Option<(f32, f32)>,
    launch: (f32, f32),
    splash_origin: (f32, f32),
    idle: f64,
    greeting: f64,
    last: Option<Instant>,
    intro: Option<Instant>,
    requested: Option<Instant>,
    scene_pending: bool,
    shown: bool,
    activity: activity::Activity,
    bursts: Vec<(f64, f64, bool)>,
    audio: audio::Audio,
    article: Option<String>,
}
fn send(w: &CrownWindow, data: Value) {
    w.invoke_command(format!("game:{data}").into())
}
fn dismisses_intro(action: &str, focused: bool) -> bool {
    match action {
        "show" => false,
        "pause" | "release" => focused,
        _ => true,
    }
}

#[test]
fn initial_focus_bookkeeping_keeps_intro() {
    assert!(!dismisses_intro("show", true));
    for action in ["pause", "release"] {
        assert!(!dismisses_intro(action, false));
        assert!(dismisses_intro(action, true));
    }
    for action in ["skip", "press", "reset"] {
        assert!(dismisses_intro(action, false));
        assert!(dismisses_intro(action, true));
    }
}

struct DrawPlan {
    repaint: bool,
    tick: bool,
}

impl Display {
    fn prepare_draw(&mut self, width: i32, height: i32, can_tick: bool, now: Instant) -> DrawPlan {
        let resized = self.resize(width, height);
        let tick = self.activity.can_advance(can_tick)
            && self
                .requested
                .is_none_or(|at| now.duration_since(at) > Duration::from_millis(250));
        if tick {
            self.requested = Some(now);
        }
        let pending = std::mem::take(&mut self.scene_pending);
        DrawPlan {
            repaint: resized || pending,
            tick,
        }
    }

    fn resize(&mut self, width: i32, height: i32) -> bool {
        let resized = (self.width, self.height) != (width, height);
        self.width = width.clamp(1, 4096);
        self.height = height.clamp(1, 2160);
        resized
    }

    fn sample_intro(&mut self, splash: (f32, f32), launch: (f32, f32), track: Option<(f32, f32)>) {
        self.splash_origin = splash;
        self.launch = launch;
        self.origin = track;
    }

    // Like Qt's update(), combine running frames that arrive between two
    // paints. Only defer rasterization: sound, bursts and controls still
    // process every packet. A stopped clock cannot flush a pending scene.
    fn stage_scene(&mut self, frame: Frame) {
        self.scene_pending = !frame.paused && frame.course.as_ref().is_some_and(|c| !c.over);
        self.frame = frame;
    }

    fn paint(&mut self, g: &GameBridge) {
        self.scene_pending = false;
        if self.width > 0 && self.height > 0 {
            g.set_scene(scene::draw(self));
            if let Some(c) = &self.frame.course {
                g.set_hint(
                    c.hint(self.frame.winter, self.frame.paused, self.width, self.ru)
                        .into(),
                )
            }
        }
    }
    fn receive(&mut self, w: &CrownWindow, f: Frame) {
        let g = w.global::<GameBridge>();
        self.requested = None;
        self.shown = true;
        if f.intro && w.get_intro_allowed() && !g.get_reduced() {
            self.intro = Some(Instant::now());
            g.set_intro(true)
        }
        g.set_winter(f.winter);
        g.set_paused(f.paused);
        g.set_best(f.best);
        g.set_save_failed(f.save_failed);
        let volume = if f.muted { 0 } else { f.volume.clamp(1, 100) };
        g.set_volume(volume);
        g.set_visited(f.visits.as_ref().map_or(0, Vec::len) as i32);
        let active = w.get_game_active() && g.get_panel() == 0;
        if active && f.sample {
            self.audio.play(1, volume)
        }
        g.set_playing(f.course.is_some());
        g.set_over(f.course.as_ref().is_some_and(|c| c.over));
        if let Some(c) = &f.course {
            if self
                .frame
                .course
                .as_ref()
                .is_none_or(|old| old.over && !c.over)
            {
                self.bursts.clear()
            }
            self.bursts.retain(|(at, _, _)| c.time - *at <= 0.36);
            g.set_points(c.score);
            g.set_distance((c.distance / 10.) as i32);
            g.set_flips(c.flips);
            let pace = format!("{:.1}×", (c.speed * 10. / 83.).floor() / 10.);
            g.set_pace(
                if self.ru {
                    pace.replace('.', ",")
                } else {
                    pace
                }
                .into(),
            );
            for &sound in c.sounds.as_deref().unwrap_or_default() {
                if self.activity.can_advance(active) {
                    self.audio.play(sound, volume);
                }
                if !g.get_reduced() && (1..=3).contains(&sound) {
                    self.bursts.push((c.time, c.height + 10., sound != 1))
                }
            }
        } else {
            self.bursts.clear();
        }
        self.stage_scene(f);
        if !self.scene_pending {
            self.paint(&g);
        }
    }
    fn skip(&mut self, g: &GameBridge) {
        self.intro = None;
        g.set_intro(false);
        g.set_splash(Default::default());
    }
    fn input(&mut self, w: &CrownWindow, action: &str, arg: i32) {
        let g = w.global::<GameBridge>();
        // Focus bookkeeping can pause or release input on the initial map.
        // The window handler sends an explicit skip on actual deactivation.
        if self.intro.is_some() && dismisses_intro(action, w.get_window_focused()) {
            self.skip(&g)
        }
        if !self.activity.accept(
            action,
            w.get_game_active() && g.get_panel() == 0,
            g.get_running(),
        ) {
            return;
        }
        match action {
            "skip" => self.paint(&g),
            "show" => {
                if !self.shown {
                    self.shown = true;
                    send(w, json!({"op":"show"}))
                }
            }
            "pause" | "press" => send(w, json!({"op":action})),
            "reset" => {
                self.idle = 0.;
                self.greeting = 0.;
                send(w, json!({"op":"reset"}))
            }
            "volume" => send(w, json!({"op":"volume","level":arg.clamp(0,100)})),
            "release" | "mute" | "sample" => send(w, json!({"op":action})),
            "leaderboard" if g.get_ranked() => w.invoke_command("leaderboard".into()),
            "album" => places::album(self, &g, arg != 0),
            "article" => places::article(self, &g, arg as usize),
            "open" => {
                if let Some(url) = self.article.take() {
                    places::open(&url)
                }
                g.set_article(Default::default())
            }
            _ => {}
        }
    }
}

pub fn install(window: &CrownWindow) {
    let g = window.global::<GameBridge>();
    let display = Rc::new(RefCell::new(Display::default()));
    let weak = window.as_weak();
    let d = display.clone();
    g.on_motion(move |reduced| {
        if let Some(w) = weak.upgrade() {
            w.global::<crate::ui::Simple>().set_reduced_motion(reduced);
            let mut d = d.borrow_mut();
            d.reduced = reduced;
            let game = w.global::<GameBridge>();
            if reduced {
                d.idle = 0.;
                d.greeting = 0.;
                d.bursts.clear();
                d.skip(&game);
            }
            // The idle timer stops when motion is reduced. Replace the last
            // animated frame now without advancing a run or requesting a tick.
            if w.get_game_active() && game.get_panel() == 0 {
                d.paint(&game);
            }
        }
    });
    let weak = window.as_weak();
    let d = display.clone();
    g.on_input(move |action, arg| {
        if let Some(w) = weak.upgrade() {
            d.borrow_mut().input(&w, &action, arg)
        }
    });
    g.on_valid_nickname(|name| places::valid_name(&name));
    let weak = window.as_weak();
    g.on_rename(move |name| {
        let Some(w) = weak.upgrade() else {
            return false;
        };
        let g = w.global::<GameBridge>();
        if !w.get_game_active()
            || g.get_panel() != 2
            || !g.get_ranked()
            || g.get_board_state() != "ready"
            || !places::valid_name(&name)
        {
            return false;
        }
        w.invoke_command(format!("gamename:{name}").into());
        true
    });
    let weak = window.as_weak();
    let d = display.clone();
    g.on_receive(move |data| {
        if let Some(w) = weak.upgrade()
            && let Ok(f) = serde_json::from_str::<Frame>(&data)
        {
            d.borrow_mut().receive(&w, f)
        }
    });
    let weak = window.as_weak();
    let d = display.clone();
    g.on_draw(move |width, height, dark, connected, hover, ru, can_tick| {
        let Some(w) = weak.upgrade() else { return };
        let g = w.global::<GameBridge>();
        let mut d = d.borrow_mut();
        let now = Instant::now();
        let dt = d
            .last
            .replace(now)
            .map_or(0., |last| now.duration_since(last).as_secs_f64().min(0.12));
        let can_tick = can_tick && w.get_game_active() && g.get_panel() == 0;
        let plan = d.prepare_draw(width, height, can_tick, now);
        d.dark = dark;
        d.connected = connected;
        d.ru = ru;
        if !d.shown {
            d.input(&w, "show", 0)
        }
        if g.get_running() {
            if plan.tick {
                send(&w, json!({"op":"tick","width":d.width}))
            }
            if !plan.repaint {
                return;
            }
        } else if !g.get_playing() && !g.get_reduced() {
            d.idle += dt;
            d.greeting = if hover && !d.hover {
                1.35
            } else {
                (d.greeting - dt).max(0.)
            };
        }
        d.hover = hover;
        d.paint(&g);
    });
    let weak = window.as_weak();
    g.on_overlay(move |width, height, x, y| {
        let Some(w) = weak.upgrade() else { return };
        let g = w.global::<GameBridge>();
        let mut d = display.borrow_mut();
        if let Some(start) = d.intro {
            let track = g.get_intro_track();
            d.sample_intro(
                (x, y),
                (g.get_start_x(), g.get_start_y()),
                (track.valid && w.get_game_active()).then_some((track.x, track.y)),
            );
            let t = start.elapsed().as_secs_f32() / if d.frame.holiday { 1.85 } else { 1.5 };
            if t >= 1. || g.get_reduced() {
                d.skip(&g);
                d.paint(&g)
            } else if width > 0 && height > 0 {
                g.set_splash(scene::splash(&d, width.min(4096), height.min(2160), t))
            }
        }
    });
}

pub fn pause(window: &CrownWindow) {
    window
        .global::<GameBridge>()
        .invoke_input("pause".into(), 0)
}
pub fn update(window: &CrownWindow, data: &Value) {
    window
        .global::<GameBridge>()
        .invoke_receive(data.to_string().into())
}

// Slint's anonymous Leader model uses its fields in alphabetical order:
// fraction, mine, name, place, score. Use strings for exact display of scores.
type Leader = (f32, bool, SharedString, i32, SharedString);

// Keep display values as decimal strings, including ranks beyond Slint's int range.
#[derive(Default, Debug, PartialEq)]
struct BoardStats {
    rank: String,
    best: String,
    gap: String,
}

#[derive(Default)]
struct Leaderboard<'a> {
    state: &'static str,
    nickname: &'a str,
    joined: bool,
    summary: String,
    stats: BoardStats,
    leaders: Vec<Leader>,
}

fn leaderboard(value: &Value, ru: bool) -> Leaderboard<'_> {
    // Only the enabled projection can grant access. A queued board may still
    // accompany a busy update, and must not outlive the ready state.
    let mut view = Leaderboard {
        state: "off",
        ..Default::default()
    };
    if value["mode"] != "enabled" || value["runner"] != true {
        return view;
    }
    let b = &value["board"];
    view.state = match value["board_state"].as_str() {
        Some("ready") if b.is_object() => "ready",
        Some("busy") => "busy",
        Some("idle") => "idle",
        Some("failed" | "ready") => "failed",
        _ => return view,
    };
    if view.state != "ready" {
        view.summary = match (view.state, ru) {
            ("failed", true) => "Рейтинг недоступен. Рекорд хранится на этом устройстве.",
            ("failed", false) => {
                "Leaderboard unavailable. Your local best is saved on this device."
            }
            (_, true) => "Загрузка результатов…",
            (_, false) => "Loading results…",
        }
        .into();
        return view;
    }

    view.nickname = b["name"].as_str().unwrap_or_default();
    let rank = b["rank"].as_u64().unwrap_or_default();
    let best = b["best"].as_u64().unwrap_or_default();
    view.joined = rank > 0;
    let first = b["top"][0]["score"].as_u64().filter(|n| *n > 0);
    let mut previous = None;
    let mut place = 0;
    for (i, row) in b["top"]
        .as_array()
        .into_iter()
        .flatten()
        .take(10)
        .enumerate()
    {
        let score = row["score"].as_u64().unwrap_or_default();
        if previous != Some(score) {
            place = i as i32 + 1;
            previous = Some(score)
        }
        let fraction = first.map_or(0., |n| score.min(n) as f32 / n as f32);
        // Equal scores share a place. Only the server's row index identifies us.
        view.leaders.push((
            fraction,
            rank == i as u64 + 1,
            row["name"].as_str().unwrap_or_default().into(),
            place,
            score.to_string().into(),
        ));
    }
    let stat = |n: u64| {
        if n == 0 {
            "—".to_owned()
        } else {
            n.to_string()
        }
    };
    let gap = first
        .map(|n| n.saturating_sub(best).to_string())
        .unwrap_or_else(|| "—".into());
    let (rank, best) = (stat(rank), stat(best));
    view.summary = if ru {
        format!("Ваше место {rank}   ·   Ваш рекорд {best}   ·   До первого места {gap}")
    } else {
        format!("Your rank {rank}   ·   Your best {best}   ·   Points to first {gap}")
    };
    view.stats = BoardStats { rank, best, gap };
    view
}

pub fn telemetry(window: &CrownWindow, data: Option<&Value>) {
    let g = window.global::<GameBridge>();
    let view = leaderboard(
        data.unwrap_or(&Value::Null),
        window.get_language_index() == 0,
    );
    let ranked = view.state != "off";
    g.set_ranked(ranked);
    if !ranked && g.get_panel() == 2 {
        g.set_panel(0)
    }
    g.set_board_state(view.state.into());
    g.set_nickname(view.nickname.into());
    g.set_joined(view.joined);
    g.set_summary(view.summary.into());
    g.set_stats((
        view.stats.best.into(),
        view.stats.gap.into(),
        view.stats.rank.into(),
    ));
    g.set_leaders(Rc::new(VecModel::from(view.leaders)).into());
}

#[cfg(test)]
mod leaderboard_tests {
    use super::*;

    fn ready() -> Value {
        json!({"mode":"enabled","runner":true,"board_state":"ready","board":{
            "rank":2, "best":20, "name":"Игрок_2", "top":[
                {"score":20,"name":"ЖЖЖЖЖЖЖЖЖЖЖЖЖЖЖЖ"},
                {"score":20,"name":"Игрок_2"},
                {"score":10,"name":"Run_3"}
            ]
        }})
    }

    #[test]
    fn ties_share_places_but_highlight_only_the_exact_row() {
        let data = ready();
        let view = leaderboard(&data, true);
        assert!(view.joined);
        assert_eq!(
            view.summary,
            "Ваше место 2   ·   Ваш рекорд 20   ·   До первого места 0"
        );
        assert_eq!(view.leaders.len(), 3);
        assert_eq!(
            view.leaders[0],
            (
                1.,
                false,
                SharedString::from("ЖЖЖЖЖЖЖЖЖЖЖЖЖЖЖЖ"),
                1,
                SharedString::from("20")
            )
        );
        assert_eq!(
            view.leaders[1],
            (
                1.,
                true,
                SharedString::from("Игрок_2"),
                1,
                SharedString::from("20")
            )
        );
        assert_eq!(
            view.leaders[2],
            (
                0.5,
                false,
                SharedString::from("Run_3"),
                3,
                SharedString::from("10")
            )
        );
    }

    #[test]
    fn missing_stats_invite_a_run_and_distinguish_zero_gap_from_no_leader() {
        let mut data = ready();
        data["board"]["rank"] = json!(0);
        data["board"]["best"] = json!(0);
        let view = leaderboard(&data, false);
        assert!(!view.joined && view.leaders.iter().all(|row| !row.1));
        assert_eq!(
            view.summary,
            "Your rank —   ·   Your best —   ·   Points to first 20"
        );
        data["board"] = json!({"top":[]});
        let empty = leaderboard(&data, true);
        assert!(!empty.joined && empty.leaders.is_empty());
        assert_eq!(
            empty.summary,
            "Ваше место —   ·   Ваш рекорд —   ·   До первого места —"
        );
    }

    #[test]
    fn large_rank_is_exact_in_the_column_and_accessible_summary() {
        let mut data = ready();
        data["board"]["rank"] = json!(i64::MAX);
        let view = leaderboard(&data, false);
        assert_eq!(view.stats.rank, "9223372036854775807");
        assert_eq!(view.stats.best, "20");
        assert_eq!(view.stats.gap, "0");
        assert_eq!(
            view.summary,
            "Your rank 9223372036854775807   ·   Your best 20   ·   Points to first 0"
        );
    }

    #[test]
    fn stale_boards_never_survive_withdrawal_or_a_pending_request() {
        for (field, replacement, expected) in [
            ("runner", json!(false), "off"),
            ("mode", json!("unavailable"), "off"),
            ("mode", Value::Null, "off"),
            ("board_state", json!("off"), "off"),
            ("board_state", json!("busy"), "busy"),
            ("board_state", json!("failed"), "failed"),
            ("board", Value::Null, "failed"),
        ] {
            let mut data = ready();
            data[field] = replacement;
            let view = leaderboard(&data, false);
            assert_eq!(view.state, expected);
            assert_eq!(view.stats, BoardStats::default());
            assert!(view.nickname.is_empty() && view.leaders.is_empty() && !view.joined);
            assert_eq!(view.summary.is_empty(), expected == "off");
            assert!(!view.summary.contains("Your rank"));
        }
    }
}

#[cfg(test)]
mod draw_tests {
    use super::*;

    fn running_frame(score: i32) -> Frame {
        Frame {
            winter: true,
            course: Some(Course {
                score,
                ..Default::default()
            }),
            ..Default::default()
        }
    }

    #[test]
    fn running_frames_share_one_paint_without_consuming_a_tick() {
        let now = Instant::now();
        let mut d = Display::default();
        d.resize(735, 462);
        assert!(d.activity.accept("press", true, false));
        for score in 0..3 {
            d.stage_scene(running_frame(score));
            assert!(d.scene_pending);
        }
        let next = d.prepare_draw(735, 462, true, now);
        assert!(next.repaint && next.tick);
        assert_eq!(d.frame.course.as_ref().unwrap().score, 2);
        let repeat = d.prepare_draw(735, 462, true, now);
        assert!(!repeat.repaint && !repeat.tick);
        d.stage_scene(running_frame(3));
        let resized = d.prepare_draw(596, 403, false, now);
        assert!(resized.repaint && !resized.tick);
        assert!(!d.prepare_draw(596, 403, false, now).repaint);
    }

    #[test]
    fn stopped_frames_replace_pending_paint_before_the_timer_stops() {
        let mut d = Display::default();
        d.resize(735, 462);
        let mut paused = running_frame(1);
        paused.paused = true;
        let mut finished = running_frame(2);
        finished.course.as_mut().unwrap().over = true;
        for stop in [paused, finished, Frame::default()] {
            d.stage_scene(running_frame(0));
            assert!(d.scene_pending);
            d.stage_scene(stop);
            assert!(!d.scene_pending);
            let stale = d.prepare_draw(735, 462, false, Instant::now());
            assert!(!stale.repaint && !stale.tick);
        }
    }

    #[test]
    fn album_return_resizes_before_or_after_pause_without_advancing() {
        let now = Instant::now();
        for pause_received in [false, true] {
            let mut display = Display::default();
            display.resize(456, 94);
            assert!(display.activity.accept("press", true, false));
            assert!(display.activity.accept("release", true, false));
            assert!(display.activity.accept("pause", false, !pause_received));
            assert!(display.activity.accept("release", false, !pause_received));

            // The restored field has no focus. An old running frame and the
            // subsequent paused responses must all use the ski dimensions.
            let restored = display.prepare_draw(436, 403, false, now);
            assert!(restored.repaint && !restored.tick);
            assert_eq!((display.width, display.height), (436, 403));
            for _ in 0..2 {
                let repeated = display.prepare_draw(436, 403, false, now);
                assert!(!repeated.repaint && !repeated.tick);
            }
            // Even restored focus and a late running frame cannot resume.
            let wider = display.prepare_draw(596, 482, true, now);
            assert!(wider.repaint && !wider.tick);
            assert!(display.requested.is_none());
            assert!(display.activity.accept("press", true, false));
            assert!(display.prepare_draw(596, 482, true, now).tick);
        }
    }

    #[test]
    fn resizing_does_not_consume_or_bypass_a_tick() {
        let mut display = Display::default();
        assert!(display.activity.accept("press", true, false));
        let now = Instant::now();
        let hidden = display.prepare_draw(436, 403, false, now);
        assert!(hidden.repaint && !hidden.tick);
        assert!(display.requested.is_none());
        let live = display.prepare_draw(436, 403, true, now);
        assert!(!live.repaint && live.tick);
        let busy = display.prepare_draw(424, 403, true, now);
        assert!(busy.repaint && !busy.tick);
        let later = now + Duration::from_millis(251);
        let obscured = display.prepare_draw(436, 403, false, later);
        assert!(obscured.repaint && !obscured.tick);
        assert_eq!(display.requested, Some(now));
        assert!(display.prepare_draw(436, 403, true, later).tick);
    }
}
