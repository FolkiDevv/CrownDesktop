//! The scene uses the original 2× logical pixel grid. Terrain is interpolated
//! from the Go course's control points, never re-seeded in the renderer.
use super::{Course, Display, Frame, Item};
use slint::{Image, Rgba8Pixel, SharedPixelBuffer};
use std::{
    f64::consts::{PI, TAU},
    sync::OnceLock,
};
use tiny_skia::*;

const FROST: u32 = 0xecfaff;
const ICE: u32 = 0x94cced;
const MINT: u32 = 0x88ffed;
const GOLD: u32 = 0xffe38b;
type XY = (f64, f64);
macro_rules! art {
    ($name:literal) => {{
        static IMAGE: OnceLock<Pixmap> = OnceLock::new();
        IMAGE.get_or_init(|| {
            Pixmap::decode_png(include_bytes!(concat!(
                "../../../../res/crown/runner/",
                $name,
                ".png"
            )))
            .expect("bundled runner art")
        })
    }};
}
#[path = "intro.rs"]
mod intro;
#[path = "snow.rs"]
mod snow;
pub(super) use intro::splash;

pub(super) fn landmark(id: usize) -> Option<Pixmap> {
    if id >= 122 {
        return None;
    }
    art!("atlas").clone_rect(IntRect::from_xywh(
        (id % 12) as i32 * 64,
        (id / 12) as i32 * 36,
        64,
        36,
    )?)
}
pub(super) fn image(pm: &Pixmap) -> Image {
    let pixels =
        SharedPixelBuffer::<Rgba8Pixel>::clone_from_slice(pm.data(), pm.width(), pm.height());
    Image::from_rgba8_premultiplied(pixels)
}
fn color(rgb: u32, a: f64) -> Color {
    Color::from_rgba8(
        (rgb >> 16) as u8,
        (rgb >> 8) as u8,
        rgb as u8,
        (255. * a).round() as u8,
    )
}
fn paint(col: u32, a: f64) -> Paint<'static> {
    Paint {
        shader: Shader::SolidColor(color(col, a)),
        anti_alias: false,
        ..Default::default()
    }
}
#[derive(Clone)]
struct Canvas {
    pm: Pixmap,
    tr: Transform,
    anti_alias: bool,
    light_backdrop: bool,
}
impl Canvas {
    fn new(w: i32, h: i32, scale: f32) -> Self {
        Self {
            pm: Pixmap::new(w as u32, h as u32).unwrap(),
            tr: Transform::from_scale(scale, scale),
            anti_alias: false,
            light_backdrop: false,
        }
    }
    fn at(&mut self, x: f64, y: f64) {
        self.tr = self.tr.pre_translate(x as f32, y as f32)
    }
    fn rotate(&mut self, r: f64) {
        self.tr = self.tr.pre_rotate(r.to_degrees() as f32)
    }
    fn scale(&mut self, x: f64, y: f64) {
        self.tr = self.tr.pre_scale(x as f32, y as f32)
    }
    fn rect(&mut self, x: f64, y: f64, w: f64, h: f64, mut p: Paint) {
        p.anti_alias = self.anti_alias;
        if let Some(r) = Rect::from_xywh(x as f32, y as f32, w as f32, h as f32) {
            self.pm.fill_rect(r, &p, self.tr, None)
        }
    }
    fn px(&mut self, x: f64, y: f64, w: f64, h: f64, col: u32) {
        self.rect(x.round(), y.round(), w, h, paint(col, 1.))
    }
    fn sprite(&mut self, pm: &Pixmap, x: f64, y: f64) {
        self.blit(pm, x, y, 1.)
    }
    fn blit(&mut self, pm: &Pixmap, x: f64, y: f64, a: f32) {
        self.pm.draw_pixmap(
            x.round() as i32,
            y.round() as i32,
            pm.as_ref(),
            &PixmapPaint {
                opacity: a,
                ..Default::default()
            },
            self.tr,
            None,
        )
    }
    fn path(points: &[XY]) -> Option<Path> {
        let mut b = PathBuilder::new();
        for (i, &(x, y)) in points.iter().enumerate() {
            if i == 0 {
                b.move_to(x as f32, y as f32)
            } else {
                b.line_to(x as f32, y as f32)
            }
        }
        b.finish()
    }
    fn polygon(&mut self, points: &[XY], col: u32) {
        self.fill(points, paint(col, 1.))
    }
    fn fill(&mut self, points: &[XY], mut p: Paint) {
        p.anti_alias = self.anti_alias;
        if let Some(path) = Self::path(points) {
            self.pm
                .fill_path(&path, &p, FillRule::EvenOdd, self.tr, None)
        }
    }
    fn stroke(&mut self, path: &Path, width: f32, mut p: Paint) {
        p.anti_alias = self.anti_alias;
        self.pm.stroke_path(
            path,
            &p,
            &Stroke {
                width,
                line_cap: LineCap::Square,
                line_join: LineJoin::Bevel,
                ..Default::default()
            },
            self.tr,
            None,
        )
    }
    fn line(&mut self, points: &[XY], width: f32, col: u32) {
        if let Some(path) = Self::path(points) {
            self.stroke(&path, width, paint(col, 1.))
        }
    }
    fn ring(&mut self, y: f64, r: f64, width: f32, col: u32, part: f64) {
        // QPainter measures the boost arc in sixteenths of a degree.
        let sweep = (part * 5760.).round() / 5760.;
        let path = if sweep >= 1. {
            PathBuilder::from_circle(0., y as f32, r as f32)
        } else {
            let points: Vec<_> = (0..=72)
                .map(|i| {
                    let a = TAU * f64::from(i) / 72. * sweep;
                    (a.sin() * r, y - a.cos() * r)
                })
                .collect();
            Self::path(&points)
        };
        if let Some(path) = path {
            self.stroke(&path, width, paint(col, 1.))
        }
    }
    fn sparkle(&mut self, x: f64, y: f64, r: f64, col: u32) {
        self.px(x - r, y, 2. * r + 1., 1., col);
        self.px(x, y - r, 1., 2. * r + 1., col)
    }
    fn pine(&mut self, x: f64, y: f64, h: f64, col: u32) {
        self.rect(x - h * 0.02, y - h * 0.5, h * 0.04, h * 0.5, paint(col, 1.));
        for j in 0..5 {
            let tip = y - h * (1. - 0.13 * j as f64);
            let w = h * (0.085 + 0.031 * j as f64);
            self.polygon(
                &[(x, tip), (x + w, tip + h * 0.39), (x - w, tip + h * 0.39)],
                col,
            )
        }
    }
    fn chalet(&mut self, x: f64, y: f64) {
        self.px(x - 10., y - 12., 21., 12., 0x603653);
        self.px(x - 9., y - 9., 11., 9., 0x98485c);
        self.px(x + 6., y - 19., 3., 9., 0x604263);
        for j in 0..10 {
            let w = (1.34 * j as f64).round();
            let top = y - 21. + j as f64;
            self.px(x - w, top, w * 2. + 1., 2., 0x483050);
            self.px(x - w, top, (w + 1.).min(4.), 2., FROST);
            self.px(x + w - 2., top, 4., 2., ICE)
        }
        self.px(x - 12., y - 11., 26., 2., ICE);
        for dx in [-7., -2., 5.] {
            self.px(x + dx, y - 7., 3., 4., 0xffcc7c)
        }
        self.px(x - 1., y - 16., 3., 3., 0xffedab);
    }
    fn smoke(&mut self, x: f64, y: f64, t: f64) {
        for k in 0..4 {
            let u = (k as f64 * 0.25 + t * 0.34) % 1.;
            self.rect(
                (x + 6. - u * 8.).round(),
                (y - 21. - 12. * u).round(),
                4.,
                2.,
                paint(FROST, 0.5 * (1. - u)),
            )
        }
    }
    fn item(&mut self, kind: u8, t: f64, r: f64) {
        match kind {
            0 => self.sprite(art!("gem"), -3., -3.),
            1 => {
                self.sprite(art!("guard"), -4., -4.);
                self.sparkle(5., -5., 1., MINT)
            }
            2 => self.sprite(art!("spikes"), -7., -7.),
            3 => {
                for i in (0..(2. * r - 13.) as i32).step_by(14) {
                    self.sprite(art!("spikes"), i as f64 - r, -7.)
                }
                self.sprite(art!("spikes"), r - 14., -7.)
            }
            4 => self.sprite(art!("crate"), -5., -11.),
            5 => self.sprite(
                if (t * 17.).sin() > 0. {
                    art!("batWing")
                } else {
                    art!("batFold")
                },
                -7.,
                -3.,
            ),
            8 => {
                let tr = self.tr;
                self.at(-8., -12.);
                self.scale(16. / 11., 1.3);
                self.sprite(art!("rock"), 0., 0.);
                self.tr = tr;
            }
            9 => {
                self.px(-8., -6., 16., 7., 0x6d3543);
                self.px(-8., -6., 15., 2., 0xb96353);
                self.px(4., -5., 4., 5., 0xffb06b);
                self.px(5., -4., 2., 3., 0x974d46);
                self.px(-9., -7., 16., 2., FROST)
            }
            _ => {}
        }
    }
    fn sparks(&mut self, d: &Display, c: &Course) {
        for &(at, height, shield) in &d.bursts {
            let age = c.time - at;
            for i in 0..8 {
                let a = i as f64 * PI / 4.;
                let x = age * (31. * a.cos() - if d.frame.winter { c.speed * 0.54 } else { 0. });
                let y = age * (31. * a.sin() - 14. + 32.5 * age) - height;
                self.px(
                    x,
                    y,
                    if age < 0.16 { 2. } else { 1. },
                    1.,
                    if i % 2 == 0 {
                        FROST
                    } else if shield {
                        MINT
                    } else {
                        GOLD
                    },
                )
            }
        }
    }
}

#[derive(Clone, Copy, PartialEq)]
enum Face {
    Smile,
    Blink,
    Wink,
    Sleep,
    Surprise,
    Dizzy,
}

impl Canvas {
    fn actor(&mut self, face: Face, ski: bool, time: f64, step: f64, bank: f64, edge: f64) {
        let save = self.tr;
        if ski {
            for s in [-1., 1.] {
                self.at(s * 5. * (1. - edge), s * 1.5 * edge);
                self.rotate((1. - edge) * PI * 0.5);
                self.scale(0.38 + 0.62 * edge, 1.);
                let col = if s < 0. { 0x2994ac } else { 0x5de5e0 };
                self.px(-15., 0., 29., 2., col);
                self.px(13., -1., 3., 2., col);
                self.px(15., -2., 2., 2., col);
                self.px(3., 0., 9., 1., FROST);
                self.tr = save;
            }
            self.rotate(bank);
            for x in [-9., 9.] {
                for i in 0..13 {
                    self.px(x - i as f64 * 0.77, -11. + i as f64, 1., 1., ICE)
                }
                self.px(x - 10., -1., 4., 1., 0x2ca6bb);
                self.px(x - 2., -12., 4., 4., 0x248b91);
                self.px(x - 1., -12., 3., 2., MINT)
            }
        }
        self.at(-10., -21.);
        self.sprite(art!("crown"), 0., 0.);
        if ski {
            self.px(2., 16., 16., 1., 0xffb657);
            self.sprite(art!("hat"), 0., -3.);
            let pompom = (time * 22.).sin().round();
            if self.light_backdrop {
                self.px(2., 3., 13., 1., ICE);
                self.px(-3., pompom - 1., 6., 6., ICE);
            }
            self.px(-2., pompom, 4., 4., FROST)
        }
        let ink = 0x39182b;
        let rose = 0xd24a78;
        self.px(5., 19., 3., 2. - step, rose);
        self.px(13., 19., 3., 1. + step, rose);
        for x in [7., 14.] {
            if face == Face::Dizzy {
                for i in [0., 1., 2.] {
                    self.px(x + i, 10. + i, 1., 1., ink);
                    self.px(x + i, 12. - i, 1., 1., ink)
                }
            } else if matches!(face, Face::Sleep | Face::Blink) || (face == Face::Wink && x == 14.)
            {
                self.px(x, 12., 2., 1., ink)
            } else {
                self.px(x, 10., 2., 3., ink);
                self.px(x, 10., 1., 1., FROST)
            }
            self.px(if x == 7. { 5. } else { 15. }, 13., 2., 1., rose);
        }
        if face == Face::Surprise {
            self.px(10., 12., 2., 2., ink)
        } else {
            self.px(10., 13., 3., 1., ink);
            if face != Face::Sleep {
                let y = if face == Face::Dizzy { 14. } else { 12. };
                self.px(10., y, 1., 1., ink);
                self.px(12., y, 1., 1., ink)
            }
        }
        self.tr = save;
    }

    fn mascot(&mut self, d: &Display, width: i32) {
        if d.intro.is_some() {
            return;
        }
        let c = d.frame.course.as_ref();
        let winter = d.frame.winter;
        let t = if c.is_none() && !d.reduced {
            d.idle % 16.
        } else {
            0.
        };
        let mut x = 23.;
        let mut y = 40. - c.map_or(0., |c| c.height);
        let mut angle = 0.;
        let mut stretch = 1.;
        let mut facing = 1.;
        let mut step = c.map_or(0., |c| {
            if c.height == 0. {
                (c.time * 9.).floor() % 2.
            } else {
                0.
            }
        });
        let sleep = c.is_none() && !d.connected && !d.hover;
        let mut face = if c.is_some_and(|c| c.over) {
            Face::Dizzy
        } else if sleep {
            Face::Sleep
        } else if t % 4. > 3.84 {
            Face::Blink
        } else {
            Face::Smile
        };
        if c.is_none() && !d.reduced {
            if sleep {
                stretch = 1. - 0.06 * (1. + (2. * t).sin());
                for i in [0., 1.] {
                    let u = (t + i) % 2.;
                    self.sprite(art!("sleep"), x + 10. + u * 4., 20. - 7. * u)
                }
            } else if d.greeting > 0. {
                let u = 1. - d.greeting / 1.35;
                face = Face::Wink;
                angle = -PI / 20.;
                y -= 6. * (PI * u).sin();
                self.sprite(art!("heart"), x + 10. + (u * 6.).sin() * 2., 18. - u * 17.)
            } else if t > 3.5 && t < 4.8 {
                let u = (t - 3.5) / 1.3;
                let j = ((u - 0.18) / 0.64).clamp(0., 1.);
                stretch -= 0.24 * (PI * u.min(1. - u).min(0.18) / 0.18).sin();
                angle = TAU * j;
                y -= 60. * j * (1. - j);
                face = Face::Surprise;
            } else if !winter && t > 9. && t < 12. {
                let u = (t - 9.) / 3.;
                facing = if u < 0.5 { 1. } else { -1. };
                step = (u * 12.).floor() % 2.;
                x += (width / 2 - 36).clamp(0, 17) as f64 * (PI * u).sin();
                y -= (u * PI * 6.).sin().abs() * 4.;
                self.sprite(
                    if (30. * t).sin() > 0. {
                        art!("butterfly")
                    } else {
                        art!("fold")
                    },
                    x - 3. + ((0.5 - u) * 10.).clamp(-1., 1.) * 11.,
                    9. + (t * 7.).sin() * 3.,
                )
            } else {
                y -= 1. + (t * 3.).sin()
            }
        }
        self.rect(x.round() - 7., 39., 14., 1., paint(0x39182b, 100. / 255.));
        let save = self.tr;
        self.at(x.round(), (y - 10. * stretch).round());
        if c.is_some_and(|c| c.shield) {
            self.ring(-1., 14., 1., MINT, 1.);
            self.sparkle(-10., -11., 1., MINT)
        }
        self.rotate(angle);
        self.scale(facing / stretch, stretch);
        self.at(0., if winter { 7. } else { 10. });
        if winter {
            self.scale(0.88, 0.88)
        }
        if sleep && winter {
            // The sleeping skier is rasterized at 4× before the breathing
            // transform. Scaling individual pixels instead shifts the face.
            let mut sprite = Self::new(160, 128, 4.);
            sprite.at(20., 28.);
            sprite.actor(face, true, d.idle, 0., 0.06, 1.);
            self.at(-20., -28.);
            self.scale(0.25, 0.25);
            self.sprite(&sprite.pm, 0., 0.);
        } else {
            self.actor(face, winter, d.idle, step, 0.06, 1.);
        }
        self.tr = save;
    }

    fn house(w: i32) -> XY {
        (w as f64 - 40., 41. + 2. * ((w - 63) as f64 / 24.).sin())
    }

    fn village(&mut self, d: &Display, w: i32) {
        for i in 0..w {
            let x = i as f64;
            let y = (33. + 6. * (x * 0.05).sin() + 3. * (x * 0.152).sin()).round();
            self.px(x, y, 1., 47. - y, if d.dark { 0x34304b } else { 0xdacfe6 })
        }
        for i in (3..w).step_by(14) {
            self.pine(
                i as f64,
                43.,
                (9 + i * 7 % 11) as f64,
                if d.dark { 0x47436a } else { 0xaa9fc3 },
            )
        }
        if w > 205 {
            let house = Self::house(w);
            self.chalet(house.0, house.1)
        }
        for i in 0..w {
            let x = i as f64;
            let y = (39. + 2. * ((x - 23.) / 24.).sin()).round();
            self.px(x, y, 1., 47. - y, if d.dark { 0x696898 } else { 0x95b9de });
            self.px(x, y, 1., 3., FROST)
        }
    }

    fn village_foreground(&mut self, d: &Display, w: i32) {
        if w > 205 {
            let house = Self::house(w);
            self.smoke(house.0, house.1, d.idle)
        }
        if !d.reduced {
            for i in 0..20 {
                self.px(
                    (i as f64 * 73. + d.idle * 3.) % w as f64,
                    14. + (i as f64 * 19. + d.idle * 6.) % 26.,
                    1.,
                    1.,
                    if d.dark { ICE } else { FROST },
                )
            }
        }
        if w > 190 {
            for i in 0..3 {
                self.sprite(
                    art!("gem"),
                    46. + i as f64 * 11.,
                    if i == 1 { 22. } else { 26. },
                )
            }
        }
    }

    fn castle(&mut self, d: &Display, w: i32) {
        let c = d.frame.course.as_ref();
        let dist = c.map_or(0., |c| c.distance);
        let [wall, stone, top, brick, light] = if d.dark {
            [0x302028, 0x4c2b3c, 0x825064, 0x65384a, 0xffc087]
        } else {
            [0xefdae4, 0xd6a6b8, 0xa05a77, 0xbc819a, 0xfffae5]
        };
        for i in (-((dist * 0.09) as i32 % 44)..w).step_by(44) {
            let x = i as f64;
            self.px(x, 36., 44., 4., wall);
            for j in 0..4 {
                self.px(x + 11. * j as f64, 34., 6., 2., wall)
            }
            self.px(x + 6., 30., 12., 10., wall);
            self.px(x + 8., 28., 8., 2., wall);
            for j in 0..3 {
                self.px(x + 30. + j as f64 * 4., 28., 2., 3., wall)
            }
            self.px(x + 30., 30., 10., 10., wall)
        }
        let base = w as f64 - 35. - (dist * 0.62).round();
        for (dx, h) in [(0., 22.), (-12., 13.), (12., 15.)] {
            let x = base + dx;
            let y = 40. - h;
            self.px(x, y, 13., h, stone);
            self.px(x + 10., y, 3., h, brick);
            self.px(x - 1., y, 15., 2., top);
            for j in 0..4 {
                self.px(x - 1. + 4. * j as f64, y - 2., 3., 2., top)
            }
            self.px(x + 5., y + 5., 2., 4., light);
            self.px(x + 1., y + 11., 3., 1., brick);
            if dx == 0. && c.is_none() {
                self.px(x + 4., y - 12., 1., 12., top);
                self.px(x - 3., y - 12., 7., 5., 0xcb5d83);
                self.px(x - 7., y - 11., 4., 2., 0xcb5d83);
                self.px(x - 7., y - 8., 4., 2., 0xcb5d83);
                self.px(x, y - 11., 2., 2., light)
            }
        }
        self.px(base + 3., 35., 7., 5., wall);
        self.px(base + 4., 34., 5., 1., wall);
        for i in (-(dist as i32 % 16)..w).step_by(16) {
            let x = i as f64;
            self.px(x, 41., 16., 6., stone);
            self.px(x, 41., 1., 3., brick);
            self.px(x + 8., 45., 1., 2., brick);
            self.px(x + 1., 42., 6., 1., brick);
            self.px(x + 11., 45., 3., 1., brick)
        }
        self.px(0., 40., w as f64, 1., top);
        self.px(0., 44., w as f64, 1., wall);
        for i in (4..w).step_by(29) {
            self.sparkle(
                i as f64,
                (6 + (i - 4) * 17 % 19) as f64,
                if i % 3 == 1 { 1. } else { 0. },
                top,
            )
        }
        if let Some(c) = c {
            for v in c.views() {
                if let Some(pm) = landmark(v.id) {
                    self.blit(&pm, v.x, 4., if d.dark { 0.62 } else { 0.7 })
                }
            }
            for o in c.items() {
                let save = self.tr;
                self.at(
                    (23. + (o.x - c.time) * c.speed).round(),
                    (40. - o.y).round(),
                );
                self.item(o.kind, c.time, (c.speed * 0.28).round());
                self.tr = save;
            }
        } else if w > 210 {
            self.sprite(art!("spikes"), w as f64 * 0.71, 33.)
        }
    }

    fn castle_gems(&mut self, d: &Display, w: i32) {
        if w > 177 {
            for i in [-1., 0., 1.] {
                self.sprite(
                    art!("gem"),
                    (w / 4) as f64 + i * 12. - 3.,
                    18. + i * i * 5. + (d.idle * 3. + i).sin().round(),
                )
            }
        }
    }
}

// One background per window. Home's resting track is 94 px tall and its
// column tops out at 960 px: at most 360,960 bytes of RGBA. Never retain a
// transient expanded size, an intro frame or a course.
pub(super) struct IdleBackdrop {
    winter: bool,
    dark: bool,
    canvas: Canvas,
}

pub(super) fn draw(d: &mut Display) -> Image {
    image(&render(d))
}

fn render(d: &mut Display) -> Pixmap {
    let w = (d.width + 1) / 2;
    let idle = d.frame.course.is_none() && d.intro.is_none() && d.height == 94 && d.width <= 960;
    let mut p = if idle
        && let Some(base) = &d.backdrop
        && base.canvas.pm.width() == d.width as u32
        && base.dark == d.dark
        && base.winter == d.frame.winter
    {
        base.canvas.clone()
    } else {
        d.backdrop = None;
        let mut p = Canvas::new(d.width, d.height, 2.);
        p.pm.fill(color(if d.dark { 0x191113 } else { 0xa2b9dc }, 1.));
        if let Some(c) = &d.frame.course
            && d.frame.winter
        {
            p.snow(d, c, w as f64, d.height as f64 * 0.5);
            return p.pm;
        }
        if d.frame.winter {
            p.village(d, w)
        } else {
            p.castle(d, w)
        }
        if idle {
            d.backdrop = Some(IdleBackdrop {
                winter: d.frame.winter,
                dark: d.dark,
                canvas: p.clone(),
            });
        }
        p
    };

    // Preserve painter order: the winter gems cover falling snow.
    if d.frame.winter {
        p.village_foreground(d, w);
    } else if d.frame.course.is_none() {
        p.castle_gems(d, w);
    }
    p.mascot(d, w);
    if let Some(c) = &d.frame.course
        && !d.reduced
    {
        p.at(23., 40.);
        p.sparks(d, c)
    }
    p.pm
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::game::Key;

    fn rgb(pm: &Pixmap, x: u32, y: u32) -> u32 {
        let p = pm.pixel(x, y).unwrap();
        assert_eq!(p.alpha(), 255);
        u32::from_be_bytes([0, p.red(), p.green(), p.blue()])
    }

    // Independent of the cache key and hit/miss paths. Always paint every
    // layer, in the same order as the original idle renderer.
    fn repaint_idle(d: &Display) -> Pixmap {
        assert!(d.frame.course.is_none());
        let w = (d.width + 1) / 2;
        let mut p = Canvas::new(d.width, d.height, 2.);
        p.pm.fill(color(if d.dark { 0x191113 } else { 0xa2b9dc }, 1.));
        if d.frame.winter {
            p.village(d, w);
            p.village_foreground(d, w);
        } else {
            p.castle(d, w);
            p.castle_gems(d, w);
        }
        p.mascot(d, w);
        p.pm
    }

    #[test]
    fn idle_backdrop_matches_full_repaint_across_themes_and_motion() {
        let mut d = Display {
            height: 94,
            ..Default::default()
        };
        // Odd/even pairs may share a logical width but not a pixel buffer.
        // Include both sides of the house, spikes and gem thresholds.
        for width in [
            354, 355, 380, 381, 410, 411, 420, 421, 436, 596, 735, 736, 960,
        ] {
            d.width = width;
            for (winter, dark) in [(true, false), (true, true), (false, true), (false, false)] {
                d.frame.winter = winter;
                d.dark = dark;
                for (time, connected, hover, greeting, reduced) in [
                    (0., false, false, 0., false),
                    (1.71, false, false, 0., false),
                    (3.97, true, false, 0., false),
                    (8.35, false, true, 0.53, false),
                    (10.8, true, false, 0., false),
                    (16.25, false, true, 0., true),
                ] {
                    d.idle = time;
                    d.connected = connected;
                    d.hover = hover;
                    d.greeting = greeting;
                    d.reduced = reduced;
                    let actual = render(&mut d);
                    assert!(actual == repaint_idle(&d), "{width} {winter} {dark} {time}");
                    let cached = d.backdrop.as_ref().unwrap();
                    assert_eq!((cached.winter, cached.dark), (winter, dark));
                    assert_eq!(cached.canvas.pm.width(), width as u32);
                }
            }
        }
    }

    #[test]
    fn backdrop_is_released_outside_the_idle_track() {
        let mut d = Display {
            width: 596,
            height: 94,
            ..Default::default()
        };
        render(&mut d);
        assert!(d.backdrop.is_some());
        d.frame.course = Some(Course::default());
        render(&mut d);
        assert!(d.backdrop.is_none());
        d.frame.course = None;
        for (width, height, intro) in [(961, 94, false), (436, 403, false), (596, 94, true)] {
            d.resize(596, 94);
            d.intro = None;
            assert!(render(&mut d) == repaint_idle(&d));
            assert!(d.backdrop.is_some());
            d.resize(width, height);
            d.intro = intro.then(std::time::Instant::now);
            assert!(render(&mut d) == repaint_idle(&d));
            assert!(d.backdrop.is_none());
        }
    }

    #[test]
    fn idle_uses_pixel_art_in_both_seasons() {
        for dark in [false, true] {
            let mut d = Display {
                width: 735,
                height: 94,
                dark,
                reduced: true,
                ..Default::default()
            };
            let castle = render(&mut d);
            let sky = if dark { 0x191113 } else { 0xa2b9dc };
            assert_eq!(rgb(&castle, 100, 2), sky);
            assert_eq!(
                rgb(&castle, 734, 80),
                if dark { 0x825064 } else { 0xa05a77 }
            );
            d.frame.winter = true;
            let village = render(&mut d);
            let (hill, pine) = if dark {
                (0x34304b, 0x47436a)
            } else {
                (0xdacfe6, 0xaa9fc3)
            };
            // No blended fringe on the 2× idle pines.
            for x in 180..480 {
                for y in 46..72 {
                    assert!([sky, hill, pine].contains(&rgb(&village, x, y)));
                }
            }
            assert_eq!(
                rgb(&village, 734, 93),
                if dark { 0x696898 } else { 0x95b9de }
            );
        }
    }

    #[test]
    fn ski_camera_and_bands_follow_the_same_paused_course_on_resize() {
        // A flat section isolates the lens, snow bands and camera from the random hills.
        let mut d = Display {
            reduced: true,
            frame: Frame {
                winter: true,
                paused: true,
                course: Some(Course {
                    seed: 1.25,
                    lens: 0.8,
                    ..Default::default()
                }),
                hills: Some(vec![std::array::from_fn(|i| Key {
                    x: 224. * i as f64,
                    y: 0.,
                    m: 0.,
                })]),
                ..Default::default()
            },
            ..Default::default()
        };
        for (width, height) in [(596, 472), (735, 456)] {
            d.width = width;
            d.height = height;
            let pm = render(&mut d);
            let w = f64::from((width + 1) / 2);
            let y = (f64::from(height) * 0.607).floor() as u32;
            let x = (w * 0.47 + 80.).round() as u32;
            for (dy, col) in [(0, 0xfff7ec), (4, 0xebecff), (13, 0xc7cfee), (30, 0xa5aed5)] {
                assert_eq!(rgb(&pm, x, y + dy), col);
            }
            assert_eq!(
                rgb(&pm, (w * 1.38) as u32, (f64::from(height) * 0.335) as u32),
                0xfff4cc
            );
        }
    }
}
