use super::*;

impl Course {
    // All three ranges and all forests belong to the same randomized run.
    fn noise(&self, index: i32) -> f64 {
        let n = (f64::from(index) * 78.233 + self.seed).sin() * 43758.5453;
        n - n.floor()
    }
}

impl Frame {
    fn ground(&self, x: f64) -> f64 {
        let section = (x / 1120.).floor();
        let u = x - section * 1120.;
        let Some(keys) = self
            .hills
            .as_ref()
            .and_then(|h| h.get((section as i64 - i64::from(self.first_hill)) as usize))
        else {
            return section * 316. + u * 0.282;
        };
        let mut j = 1;
        while j < 5 && keys[j].x < u {
            j += 1
        }
        let (a, b) = (keys[j - 1], keys[j]);
        let len = b.x - a.x;
        let t = (u - a.x) / len;
        section * 316.
            + a.y
            + (b.y - a.y) * t * t * (3. - 2. * t)
            + len * t * (1. - t) * (a.m * (1. - t) - b.m * t)
    }
    fn cable(&self, o: Item, x: f64) -> f64 {
        let spans = (o.length / 125.).ceil();
        let u = ((x - o.x) / o.length).clamp(0., 1.) * spans;
        let i = (spans - 1.).min(u.floor());
        let t = u - i;
        let a = o.x + o.length * i / spans;
        let b = o.x + o.length * (i + 1.) / spans;
        self.ground(a) * (1. - t) + self.ground(b) * t - 31. + 20. * t * (1. - t)
    }
}

fn gradient(y: f64, end: f64, stops: &[(f32, u32, f64)]) -> Paint<'static> {
    let stops = stops
        .iter()
        .map(|&(at, c, a)| GradientStop::new(at, color(c, a)))
        .collect();
    let shader = LinearGradient::new(
        Point::from_xy(0., y as f32),
        Point::from_xy(0., end as f32),
        stops,
        SpreadMode::Pad,
        Transform::identity(),
    )
    .unwrap();
    Paint {
        shader,
        ..Default::default()
    }
}

impl Canvas {
    fn mountains(&mut self, c: &Course, w: f64, h: f64, reduced: bool) {
        let dusk = (1. - (c.time * 0.072).cos()) / 2.;
        let drift = (c.camera - 0.282 * c.distance) * 0.06;
        self.rect(
            0.,
            0.,
            w,
            h,
            gradient(
                0.,
                h * 0.77,
                &[
                    (0., 0x514780, 1.),
                    (0.34, 0xc37998, 1.),
                    (0.61, 0xffb180, 1.),
                    (0.9, 0xffe1a0, 1.),
                    (1., 0xffcf96, 1.),
                ],
            ),
        );
        self.rect(0., 0., w, h, paint(0x182452, 227. * dusk / 255.));
        let sx = w * 0.69;
        let sy = h * (0.335 + 0.054 * dusk) - drift;
        let r = (h * 0.102).min(w * 0.074);
        let center = Point::from_xy(sx as f32, sy as f32);
        if let Some(shader) = RadialGradient::new(
            center,
            0.,
            center,
            (r * 3.9) as f32,
            vec![
                // Qt interpolates premultiplied stops. Keep RGB constant
                // through a fade to transparent here and in the mist.
                GradientStop::new(0., color(0xffecab, 140. / 255.)),
                GradientStop::new(1., color(0xffecab, 0.)),
            ],
            SpreadMode::Pad,
            Transform::identity(),
        ) {
            self.rect(
                0.,
                0.,
                w,
                h,
                Paint {
                    shader,
                    ..Default::default()
                },
            )
        }
        if let Some(path) = PathBuilder::from_circle(sx as f32, sy as f32, r as f32) {
            self.pm.fill_path(
                &path,
                &Paint {
                    anti_alias: true,
                    ..paint(0xfff4cc, 1.)
                },
                FillRule::Winding,
                self.tr,
                None,
            )
        }
        for i in 1..94 {
            self.rect(
                (c.noise(i) * w).round(),
                (c.noise(400 + i) * h * 0.41).round(),
                1.,
                1.,
                paint(0xfceaff, (255. * dusk).trunc() / 255.),
            )
        }
        for (l, rate) in [0.024, 0.062, 0.125].into_iter().enumerate() {
            let layer = l as f64;
            let shift = c.distance * rate;
            let span = w * (0.36 + layer * 0.115);
            let base = h * (0.62 + layer * 0.073) - drift * (1. + layer);
            for i in (shift / span) as i32 - 1..=((w + shift) / span) as i32 + 1 {
                let ix = 30 * l as i32 + i;
                let x = (i as f64 + 0.19 + 0.38 * c.noise(ix + 180)) * span - shift;
                let rise = h * (0.16 + 0.2 * c.noise(ix + 81) + layer * 0.025);
                let peak = base - rise;
                let half = span * 0.94;
                let mut ridge: Vec<_> = (-32i32..=32)
                    .map(|j| {
                        let n = j.abs();
                        let t = n as f64 / 32.;
                        let mut y = peak
                            + rise
                                * (t + 0.042 * (n as f64 * 0.77).sin()
                                    + 0.04 * c.noise(ix * 83 + n));
                        if j < 0 {
                            y += 0.075 * rise * (n as f64 * 0.53).sin()
                        }
                        (x + half * j as f64 / 32., if j == 0 { peak } else { y })
                    })
                    .collect();
                let s = if x < sx { 1. } else { -1. };
                let mut face: Vec<_> = (0..=32)
                    .map(|j| ridge[if s > 0. { 32 + j } else { 32 - j }])
                    .collect();
                let mut cap = ridge[25..=40].to_vec();
                ridge.extend([(x + half, h), (x - half, h)]);
                self.polygon(&ridge, [0xd09399, 0xa16e90, 0x65547e][l]);
                face.extend([
                    (x - s * 0.16 * half, base),
                    (x, peak + rise * 0.53),
                    (x - s * half * 0.18, peak + rise * 0.56),
                    (x - s * half * 0.06, peak + rise * 0.33),
                ]);
                self.polygon(&face, [0xefaa93, 0xc7818c, 0x89638c][l]);
                cap.extend([
                    (x + half * 0.09, peak + rise * 0.19),
                    (x + half * 0.035, peak + rise * 0.13),
                    (x - half * 0.06, peak + rise * 0.225),
                    (x - half * 0.16, peak + rise * 0.24),
                ]);
                self.polygon(&cap, [0xffdcc0, 0xffc9b1, 0xd8a2b3][l]);
            }
            self.rect(
                0.,
                base - h * 0.26,
                w,
                h * 0.36,
                gradient(
                    base - h * 0.26,
                    base + h * 0.10,
                    &[(0., 0xffd4aa, 0.), (1., 0xffd4aa, 134. / 255.)],
                ),
            )
        }
        for front in [false, true] {
            let shift = c.distance * if front { 0.38 } else { 0.22 };
            let col = if front { 0x38385c } else { 0x635077 };
            let rim = |x: f64| {
                h * if front { 0.693 } else { 0.55 }
                    + h * 0.058 * ((x + shift) / 48. + if front { 2. } else { 0. }).sin()
                    + 7. * ((x + shift) / 95.).cos()
                    - drift * if front { 3. } else { 2. }
            };
            let mut ridge = vec![(0., h)];
            for x in (0..=w as i32 + 3).step_by(3) {
                ridge.push((x as f64, rim(x as f64)))
            }
            ridge.push((w, h));
            self.polygon(&ridge, col);
            for i in (shift / 5.) as i32 - 2..((w + shift) / 5.).ceil() as i32 + 2 {
                let x = i as f64 * 5. - shift;
                self.pine(
                    x,
                    rim(x) + 3.,
                    (if front { 25. } else { 11. }) * (0.27 + c.noise(i + 900)),
                    col,
                )
            }
            if !front {
                let mut x = 266. - shift % 650.;
                while x < w + 46. {
                    if x > -46. {
                        self.chalet(x, rim(x));
                        self.smoke(x, rim(x), if reduced { 0. } else { c.time })
                    }
                    x += 650.
                }
                for v in c.views() {
                    let y = rim(v.x + 32.) - 3.;
                    self.px(v.x, y, 64., 3., 0xa288a2);
                    if let Some(pm) = landmark(v.id) {
                        self.sprite(&pm, v.x, y - 34.)
                    }
                }
            }
        }
        self.rect(0., 0., w, h, paint(0x1b2956, 95. * dusk / 255.));
        if !reduced {
            for k in 0..4 {
                let x = w + 30. - (c.distance * 0.055 + c.time * 5. + w * 0.62) % (w + 110.)
                    + k as f64 * 10.;
                let y = h * 0.24 + 4. * (k as f64 * 2. + c.time * 0.4).sin();
                let wing = 1.6 * (c.time * 4. + k as f64).sin();
                if let Some(path) =
                    Self::path(&[(x - 3., y - wing), (x, y + 1.), (x + 3., y - wing)])
                {
                    self.stroke(&path, 0.7, paint(0x46345a, 173. / 255.))
                }
            }
            for i in 0..38 {
                let x = w - (i as f64 * 73. + c.distance * (0.1 + 0.04 * (i % 4) as f64)) % w;
                let y = (i as f64 * 31. + c.time * (7 + i % 9) as f64) % h;
                self.rect(x.round(), y.round(), 1., 1., paint(0xfffaff, 149. / 255.))
            }
        }
    }

    pub(super) fn snow(&mut self, d: &Display, c: &Course, w: f64, h: f64) {
        // Qt enables antialiasing only for the expanded ski scene.
        self.anti_alias = true;
        self.mountains(c, w, h, d.reduced);
        let f = &d.frame;
        let base = f.ground(c.distance);
        let z = c.lens.clamp(0.25, 1.);
        let hx = w * 0.235;
        self.at(hx, h * 0.607 + (base - c.camera) * z);
        self.scale(z, z);
        let lo = -hx / z - 5.;
        let hi = (w - hx) / z + 5.;
        let surface = |x: f64| f.ground(c.distance + x) - base;
        for i in
            ((c.distance + lo) / 73.).floor() as i32..((c.distance + hi) / 73.).ceil() as i32 + 1
        {
            let x = i as f64 * 73. - c.distance + c.noise(i + 44) * 31.;
            if c.noise(88 + i) > 0.46 {
                self.pine(x, surface(x) + 3., 44. + c.noise(i * 3) * 47., 0x272c4b);
                self.pine(
                    x + 17.,
                    surface(x + 17.) + 2.,
                    23. + c.noise(i + 92) * 31.,
                    0x323455,
                )
            }
        }
        let mut edge = vec![];
        let mut x = lo;
        while x <= hi + 3. {
            edge.push((x, surface(x)));
            x += 3.
        }
        let mut fill = edge.clone();
        fill.extend([(hi + 3., h / z + 280.), (lo, h / z + 280.)]);
        self.fill(
            &fill,
            gradient(
                -34.,
                151.,
                &[(0., 0xa4a8d1, 1.), (0.46, 0x777fab, 1.), (1., 0x494c77, 1.)],
            ),
        );
        for (depth, col) in [(37., 0xa5aed5), (16., 0xc7cfee), (6., 0xebecff)] {
            let mut stripe = edge.clone();
            stripe.extend(edge.iter().rev().map(|&(x, y)| {
                (
                    x,
                    y + depth * (0.84 + 0.16 * ((c.distance + x) * 0.036).cos()),
                )
            }));
            self.polygon(&stripe, col)
        }
        self.line(&edge, 2.4, 0xfff7ec);
        for &o in c.items() {
            let x = o.x - c.distance;
            if x > hi + 24. || x + o.length < lo - 10. {
                continue;
            }
            match o.kind {
                7 => {
                    let n = ((o.length / 125.).ceil() as i32).clamp(1, 8) * 12;
                    let mut cord = vec![];
                    for i in 0..=n {
                        let u = o.length * i as f64 / n as f64;
                        let px = x + u;
                        let y = f.cable(o, o.x + u) - base;
                        cord.push((px, y));
                        if i % 12 == 0 {
                            self.line(&[(px, y - 10.), (px, y + 33.)], 2.8, 0x573e57);
                            self.polygon(
                                &[(px, y - 10.), (px + 12., y - 7.), (px, y - 3.)],
                                0xff6c70,
                            )
                        } else if i % 2 == 0 {
                            self.polygon(
                                &[(px - 3., y), (px + 3., y), (px, y + 7.)],
                                if i % 4 == 0 { 0xffc079 } else { 0xec7466 },
                            )
                        }
                    }
                    self.line(&cord, 3., 0x422a4b);
                    self.line(&cord, 1., 0xffc079)
                }
                10 => {
                    let lip: Vec<_> = (0..=24)
                        .step_by(2)
                        .map(|j| {
                            let j = j as f64;
                            let u = x - 24. + j;
                            (u, surface(u) - 11. * j * j / 576.)
                        })
                        .collect();
                    let mut ramp = lip.clone();
                    ramp.extend([(x, surface(x) + 3.), (x - 24., surface(x - 24.) + 3.)]);
                    self.polygon(&ramp, 0x477391);
                    self.line(&lip, 2.4, FROST);
                    let y = surface(x) - 11.;
                    self.line(&[(x, y), (x, y - 14.)], 2.4, FROST);
                    self.polygon(&[(x, y - 14.), (x + 10., y - 11.), (x, y - 8.)], 0xfd5963)
                }
                _ => {
                    let save = self.tr;
                    self.at(x, surface(x) - o.y);
                    if matches!(o.kind, 8 | 9) {
                        self.rotate(((surface(x + 2.) - surface(x - 2.)) / 4.).atan())
                    }
                    self.item(o.kind, c.time, 0.);
                    self.tr = save;
                }
            }
        }
        if !c.airborne && !d.reduced {
            let force = 1. + if c.boost > 0. { 0.6 } else { 0. } + c.landing * 5.;
            for i in 0..24 {
                let u = (c.time * 2.7 + i as f64 * 0.23) % 1.;
                let x = -9. - u * (20 + i % 14) as f64 * force;
                let y = c
                    .rail
                    .map_or_else(|| surface(x), |o| f.cable(o, c.distance + x) - base);
                self.px(
                    x,
                    y - 2. - (u * PI).sin() * (i % 9) as f64 * force,
                    2.,
                    2.,
                    if c.rail.is_some() || c.boost > 0. {
                        GOLD
                    } else if i % 2 == 1 {
                        FROST
                    } else {
                        ICE
                    },
                )
            }
        }
        if !d.reduced {
            self.sparks(d, c)
        }
        self.at(0., -c.height - 12.);
        if c.boost > 0. {
            self.ring(0., 21., 1.6, GOLD, c.boost / c.boost_duration)
        }
        if c.shield {
            self.ring(0., 19., 1.5, MINT, 1.);
            self.sparkle(13., -14., 1., MINT)
        }
        self.rotate(if c.over { 0.86 } else { c.pitch - c.rotation });
        self.at(0., 10.);
        self.scale(1., 1. - 0.16 * (c.landing / 0.23 * PI).sin());
        self.actor(
            if c.over {
                Face::Dizzy
            } else if c.airborne {
                Face::Surprise
            } else {
                Face::Smile
            },
            true,
            c.time,
            0.,
            0.07 - c.pitch * 0.6,
            1.,
        )
    }
}

#[test]
fn seeded_mountains_and_forest_belts_resize_together() {
    // At distance zero, seed 1.25 puts the first peak at (43.96, 72.21)
    // or (54.28, 69.76) scene units. Both forests have a pine at x = 155.
    let c = Course {
        seed: 1.25,
        ..Default::default()
    };
    for (width, height, peak_x, peak_y, rear_y, front_y) in [
        (596, 472, 88, 144, 235, 247),
        (735, 456, 108, 139, 227, 237),
    ] {
        let mut p = Canvas::new(width, height, 2.);
        p.anti_alias = true;
        p.mountains(&c, f64::from((width + 1) / 2), f64::from(height) / 2., true);
        let rgb = |x, y| {
            let px = p.pm.pixel(x, y).unwrap();
            u32::from_be_bytes([0, px.red(), px.green(), px.blue()])
        };
        // Sample inside each silhouette, away from antialiased edge pixels.
        for (x, y, col) in [
            (peak_x, peak_y, 0xffdcc0),
            (310, rear_y, 0x635077),
            (310, front_y, 0x38385c),
        ] {
            assert_ne!(rgb(x, y - 2), col);
            assert_eq!(rgb(x, y + 7), col);
        }
    }
}
