use super::*;

fn unit(t: f64) -> f64 {
    t.clamp(0., 1.)
}
fn ease(t: f64) -> f64 {
    let t = unit(t);
    t * t * (3. - 2. * t)
}
fn mix(a: f64, b: f64, u: f64) -> f64 {
    a + (b - a) * u
}

impl Canvas {
    fn sparkle_with_opacity(&mut self, x: f64, y: f64, r: f64, col: u32, opacity: f64) {
        self.rect(
            (x - r).round(),
            y.round(),
            2. * r + 1.,
            1.,
            paint(col, opacity),
        );
        self.rect(
            x.round(),
            (y - r).round(),
            1.,
            2. * r + 1.,
            paint(col, opacity),
        )
    }
}

fn snow_powder(dark: bool) -> &'static Pixmap {
    let powder = art!("powder");
    if dark {
        return powder;
    }
    static BLUE: OnceLock<Pixmap> = OnceLock::new();
    BLUE.get_or_init(|| {
        let mut tinted = powder.clone();
        let bounds =
            Rect::from_xywh(0., 0., powder.width() as f32, powder.height() as f32).unwrap();
        let mut tint = paint(0x3986c4, 150. / 255.);
        tint.blend_mode = BlendMode::SourceAtop;
        tinted.fill_rect(bounds, &tint, Transform::identity(), None);
        tinted
    })
}

pub(in crate::game) fn splash(d: &Display, width: i32, height: i32, t: f32) -> Image {
    image(&render_splash(d, width, height, f64::from(t)))
}

// Both controls report logical window coordinates. Translate into the
// splash before rounding, checking bounds or choosing a fallback.
fn anchors(d: &Display, w: f64, h: f64) -> (XY, XY) {
    let fallback = ((w * 0.32).trunc(), (h * 0.86).trunc());
    let Some(origin) = d.origin else {
        return ((w - 90., 104.), fallback);
    };
    let (x, y) = d.splash_origin;
    let launch = (d.launch.0 - x, d.launch.1 - y);
    let start = if launch.0 > 0. && launch.1 > 0. {
        (f64::from(launch.0).round(), f64::from(launch.1).round())
    } else {
        (w - 90., 104.)
    };
    let mut end = (
        f64::from(origin.0 - x).round() + 46.,
        f64::from(origin.1 - y).round() + 80.,
    );
    if !(0. ..w).contains(&end.0) || !(0. ..h).contains(&end.1) {
        end = fallback
    }
    (start, end)
}

fn render_splash(d: &Display, width: i32, height: i32, t: f64) -> Pixmap {
    let (w, h) = (width as f64, height as f64);
    let mut p = Canvas::new(width, height, 1.);
    let (start, end) = anchors(d, w, h);
    let size = unit(w / 570.);
    if d.frame.holiday {
        p.light_backdrop = !d.dark;
        let left = 54f64.max((w * 0.39).min(start.0 - w * 0.24));
        let right = (w - 68.).min((w * 0.7).max(end.0 + w * 0.28));
        let top = if start.1 < end.1 - 160. { start.1 } else { 90. };
        let path = |v: f64| {
            let y = mix(top, end.1, ease((v - 0.065) / 0.835));
            let x = if v < 0.36 {
                mix(start.0, left, ease((v - 0.065) / 0.295))
            } else if v < 0.60 {
                mix(left, right, ease((v - 0.36) / 0.24))
            } else {
                mix(right, end.0, ease((v - 0.6) / 0.3))
            };
            (x, y)
        };
        let (ice, snow) = if d.dark {
            (0xb0dafa, 0xf5fbff)
        } else {
            (0x5087bb, 0x85b8de)
        };
        for i in 0..56 {
            let v = t - i as f64 * 0.003;
            if v <= 0.065 || v > 0.9 {
                continue;
            }
            let (x, y) = path(v);
            let (x, y) = (x.round(), y.round());
            let a = (1. - i as f64 / 56.) * 0.62;
            p.rect(x - 3., y - 2., 6., 3., paint(ice, a));
            p.rect(x + 2., y + 5., 6., 3., paint(snow, a))
        }
        for (at, dir, count, span, life) in [
            (0.125, 1., 23, 86., 0.17),
            (0.36, -1., 50, 175., 0.26),
            (0.60, 1., 50, 175., 0.26),
            (0.90, -1., 32, 93., 0.145),
        ] {
            for i in 0..count {
                let born = at - 0.044 + (i % 11) as f64 * 0.007;
                let u = (t - born) / life;
                if !(0. ..=1.).contains(&u) {
                    continue;
                }
                let (x, y) = path(born);
                let r = (2 + i % 6) as f64;
                p.rect(
                    (x + dir * span * size * u * (0.13 + (i * 53 % 103) as f64 / 100.)).round(),
                    (y - span * size * u * (0.3 + (i * 43 % 106) as f64 / 100.)
                        + span * size * u * u * 1.35)
                        .round(),
                    r,
                    r,
                    paint(if i % 3 == 0 { ice } else { snow }, (1. - u).powf(0.75)),
                )
            }
        }
        let bank = |at: f64| (-(t - at).powi(2) / 0.003).exp();
        let facing = if (0.36..0.6).contains(&t) { 1. } else { -1. };
        let (x, y) = path(t);
        let (ax, ay) = path(t - 0.01);
        let (bx, by) = path(t + 0.01);
        let edge = ease((t - 0.36).abs().min((t - 0.6).abs()) / 0.055);
        let angle = (by - ay).atan2((bx - ax).abs())
            * 0.48
            * edge
            * ease((t - 0.065) / 0.05)
            * (1. - ease((t - 0.805) / 0.095));
        let scale = 2.
            + size
                * (1.3 * (PI * unit((t - 0.065) / 0.835)).sin() + 0.8 * (bank(0.36) + bank(0.60)));
        let tr = p.tr;
        p.at(x, y);
        p.scale(facing, 1.);
        p.rotate(angle);
        p.scale(scale, scale);
        p.actor(
            if t > 0.73 {
                Face::Wink
            } else if t > 0.42 && t < 0.62 {
                Face::Surprise
            } else {
                Face::Smile
            },
            true,
            t,
            0.,
            0.06 * edge - angle * 0.48 + facing * 0.33 * (bank(0.36) - bank(0.6)),
            edge,
        );
        p.tr = tr;
        let mid = path(0.36);
        for i in 0..17 {
            let age = t - 0.36 - 0.015 * (i % 7) as f64;
            if !(0. ..=0.4).contains(&age) {
                continue;
            }
            let depth = unit(age / 0.19).powi(2);
            let a = i as f64 * 2.4;
            let r = 0.19 + (i * 17 % 31) as f64 / 100.;
            let x = mix(mid.0, w * (0.45 + a.cos() * r), depth);
            let y = mix(mid.1, h * (0.5 + a.sin() * r), depth) + (age - 0.2).max(0.).powi(2) * 310.;
            let z = ((1. + depth * if i % 4 == 0 { (4 + i % 3) as f64 } else { 3. }) * size)
                .round()
                .max(1.);
            let opacity = (1. - ease((age - 0.19) / 0.21)) * 0.87;
            if i % 4 == 0 {
                p.at(x.round(), y.round());
                p.scale(z, z);
                p.blit(snow_powder(d.dark), -6., -5., opacity as f32);
                p.tr = tr
            } else {
                p.sparkle_with_opacity(x, y, z, snow, opacity)
            }
        }
    } else {
        let arc = |u: f64| {
            (
                mix(start.0, end.0, u),
                mix(start.1, end.1, u * u) - 125. * u * (1. - u),
            )
        };
        for i in 1..=19 {
            let a = t - i as f64 * 0.016;
            if !(0.09..=0.82).contains(&a) {
                continue;
            }
            let (x, y) = arc((a - 0.09) / 0.73);
            p.sparkle_with_opacity(
                x + (i as f64 * 12.).sin() * 13.,
                y - 18. + (i as f64 * 3.).sin() * 11.,
                (1 + i % 4) as f64,
                if i % 2 == 1 { GOLD } else { 0xff8ead },
                1. - f64::from(i) / 20.,
            )
        }
        let u = unit((t - 0.09) / 0.73);
        let bounce = (PI * unit((t - 0.82) / 0.18)).sin();
        let scale = 2. + 1.7 * size * (PI * u).sin();
        let (x, y) = arc(u);
        p.at(x, y);
        if t > 0.82 {
            p.sparkle(26., -28., (8. * bounce).round(), GOLD)
        }
        p.at(0., -10. * scale - 13. * bounce);
        p.rotate(-TAU * ease(u));
        p.scale(scale, scale);
        p.at(0., 10.);
        p.actor(
            if t > 0.68 {
                Face::Wink
            } else if t > 0.23 {
                Face::Surprise
            } else {
                Face::Smile
            },
            false,
            t,
            0.,
            0.,
            1.,
        );
    }
    p.pm
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn intro_uses_splash_coordinates_before_rounding_and_bounds_checks() {
        let mut d = Display {
            width: 635,
            splash_origin: (50.75, 40.75),
            launch: (742., 138.),
            origin: Some((273.75, 566.75)),
            ..Default::default()
        };
        // The target fits locally even though its window y exceeds 640.
        assert_eq!(anchors(&d, 880., 640.), ((691., 97.), (269., 606.)));
        d.launch.1 = 32.;
        d.origin = Some((273.75, 620.));
        assert_eq!(anchors(&d, 880., 640.), ((790., 104.), (281., 550.)));
    }

    #[test]
    fn intro_uses_one_layout_even_when_the_overlay_precedes_paint() {
        for paint_first in [false, true] {
            for (x, y) in [(0., 0.), (50., 20.), (50.75, 40.75)] {
                let mut d = Display::default();
                for (width, scroll) in [(635, 0.), (635, 30.), (436, 44.), (635, 0.)] {
                    if paint_first {
                        d.resize(width, 94);
                    }
                    d.sample_intro(
                        (x, y),
                        (x + 692., y + 124. - scroll),
                        Some((x + 223., y + 546. - scroll)),
                    );
                    let expected = (
                        (692., 124. - f64::from(scroll)),
                        (269., 626. - f64::from(scroll)),
                    );
                    assert_eq!(anchors(&d, 880., 640.), expected);
                    if !paint_first {
                        d.resize(width, 94);
                        assert_eq!(anchors(&d, 880., 640.), expected);
                    }
                }
                // A missing or hidden track must not reuse the previous landing.
                d.sample_intro((x, y), (x + 692., y + 124.), None);
                assert_eq!(anchors(&d, 880., 640.), ((790., 104.), (281., 550.)));
            }
        }
    }

    #[test]
    fn only_the_light_ski_intro_outlines_the_hat_and_pompom() {
        for (w, h) in [(360, 480), (980, 680)] {
            let mut d = Display::default();
            d.frame.holiday = true;
            // Before the trail begins, only the hat outline should change.
            let light = render_splash(&d, w, h, 0.);
            d.dark = true;
            let dark = render_splash(&d, w, h, 0.);
            let mut brim = false;
            let mut pompom = false;
            for (i, (&a, &b)) in light.pixels().iter().zip(dark.pixels()).enumerate() {
                if a != b {
                    assert_eq!(
                        [a.red(), a.green(), a.blue(), a.alpha()],
                        [148, 204, 237, 255]
                    );
                    let dx = i as i32 % w - (w - 90);
                    brim |= dx < 10;
                    pompom |= dx > 20;
                }
            }
            assert!(brim && pompom);

            d.frame.holiday = false;
            let leap = render_splash(&d, w, h, 0.4);
            d.dark = false;
            assert_eq!(leap.data(), render_splash(&d, w, h, 0.4).data());
            assert!(leap.pixels().iter().any(|p| (1..128).contains(&p.alpha())));
        }
    }

    #[test]
    fn powder_tint_preserves_the_original_silhouette() {
        let light = snow_powder(false);
        let dark = snow_powder(true);
        assert_eq!(dark.data(), art!("powder").data());
        assert_ne!(light.data(), dark.data());
        for (a, b) in light.pixels().iter().zip(dark.pixels()) {
            assert_eq!(a.alpha(), b.alpha());
        }
    }
}
