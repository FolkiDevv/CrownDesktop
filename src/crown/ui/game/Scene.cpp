#include "Scene.h"
#include "src/crown/ui/theme/SimpleTheme.h"

#include <QPainter>
#include <QPainterPath>
#include <algorithm>
#include <array>
#include <cmath>
#include <QtMath>

namespace Crown::Ui::Runner {
    namespace {
        const QColor frost("#ecfaff"), ice("#94cced"), mint("#88ffed"), gold("#ffe38b");

        QImage art(const char *name) {
            return QImage(QStringLiteral(":/runner/") + name + ".png");
        }

        void pixel(QPainter &p, double x, double y, int w, int h, const QColor &c) {
            p.fillRect(qRound(x), qRound(y), w, h, c);
        }

        QPoint flake(int i, int width, double time) {
            return {qRound(std::fmod(i * 73 + time * 3, width)), 14 + qRound(std::fmod(i * 19 + time * 6, 26.))};
        }

        void polygon(QPainter &p, const QPolygonF &points, const QColor &c) {
            p.setPen(Qt::NoPen);
            p.setBrush(c);
            p.drawPolygon(points);
        }

        void pine(QPainter &p, double x, double y, double h, const QColor &shade) {
            p.fillRect(QRectF(x - h * .02, y - h * .5, h * .04, h * .5), shade);
            for (int j = 0; j < 5; ++j) {
                const double tip = y - h * (1 - .13 * j), w = h * (.085 + .031 * j);
                polygon(p, {{x, tip}, {x + w, tip + h * .39}, {x - w, tip + h * .39}}, shade);
            }
        }

        void chalet(QPainter &p, double x, double y) {
            pixel(p, x - 10, y - 12, 21, 12, "#603653");
            pixel(p, x - 9, y - 9, 11, 9, "#98485c");
            pixel(p, x + 6, y - 19, 3, 9, "#604263");
            for (int j = 0; j < 10; j++) {
                const int w = qRound(1.34 * j);
                pixel(p, x - w, y - 21 + j, w * 2 + 1, 2, "#483050");
                pixel(p, x - w, y - 21 + j, std::min(w + 1, 4), 2, frost);
                pixel(p, x + w - 2, y - 21 + j, 4, 2, ice);
            }
            pixel(p, x - 12, y - 11, 26, 2, ice);
            for (int wx : {-7, -2, 5}) pixel(p, x + wx, y - 7, 3, 4, "#ffcc7c");
            pixel(p, x - 1, y - 16, 3, 3, "#ffedab");
        }

        void smoke(QPainter &p, double x, double y, double t) {
            p.save();
            for (int k = 0; k < 4; k++) {
                const double u = std::fmod(k * .25 + t * .34, 1.);
                p.setOpacity(.5 * (1 - u));
                pixel(p, x + 6 - u * 8, y - 21 - 12 * u, 4, 2, frost);
            }
            p.restore();
        }

        void itemSprite(QPainter &p, Kind kind, double time, int radius = 0) {
            static const QImage spike = art("spikes"), crate = art("crate"), bat = art("batWing"), fold = art("batFold"),
                                guard = art("guard"), gem = art("gem"), rock = art("rock");
            switch (kind) {
                case Kind::Spike:
                    p.drawImage(-7, -7, spike);
                    break;
                case Kind::Wide:
                    for (int i = 0; i < 2 * radius - 13; i += 14) p.drawImage(i - radius, -7, spike);
                    p.drawImage(radius - 14, -7, spike);
                    break;
                case Kind::Crate:
                    p.drawImage(-5, -11, crate);
                    break;
                case Kind::Bat:
                    p.drawImage(-7, -3, std::sin(time * 17) > 0 ? bat : fold);
                    break;
                case Kind::Gem:
                    p.drawImage(-3, -3, gem);
                    break;
                case Kind::Shield:
                    p.drawImage(-4, -4, guard);
                    sparkle(p, 5, -5, mint);
                    break;
                case Kind::Rock:
                    p.drawImage(QRect(-8, -12, 16, 13), rock);
                    break;
                case Kind::Log:
                    pixel(p, -8, -6, 16, 7, "#6d3543");
                    pixel(p, -8, -6, 15, 2, "#b96353");
                    pixel(p, 4, -5, 4, 5, "#ffb06b");
                    pixel(p, 5, -4, 2, 3, "#974d46");
                    pixel(p, -9, -7, 16, 2, frost);
                    break;
                default:
                    break;
            }
        }

        void sparks(QPainter &p, const Course &course) {
            for (auto burst : course.bursts) {
                const double age = course.time - burst.at;
                for (int i = 0; i < 8; i++) {
                    const double x = age * (31 * std::cos(i * M_PI / 4) - (course.winter ? course.speed * .54 : 0));
                    const double y = age * (31 * std::sin(i * M_PI / 4) - 14 + 32.5 * age) - burst.height;
                    pixel(p, x, y, age < .16 ? 2 : 1, 1, i % 2 ? (burst.shield ? mint : gold) : frost);
                }
            }
        }
    }

    QImage landmark(int id) {
        static const QImage atlas = art("atlas");
        return atlas.copy(id % 12 * 64, id / 12 * 36, 64, 36);
    }

    void sparkle(QPainter &p, double x, double y, QColor c, int r) {
        pixel(p, x - r, y, 2 * r + 1, 1, c);
        pixel(p, x, y - r, 1, 2 * r + 1, c);
    }

    static void drawActor(QPainter &p, Face face, bool ski, int pompom, int step, double bank, double edge, bool lightBackdrop) {
        static const QImage crown = art("crown"), hat = art("hat");
        p.save();
        if (ski) {
            for (int s : {-1, 1}) {
                p.save();
                p.translate(s * 5 * (1 - edge), s * 1.5 * edge);
                p.rotate((1 - edge) * 90);
                p.scale(.38 + .62 * edge, 1);
                QColor c(s < 0 ? "#2994ac" : "#5de5e0");
                pixel(p, -15, 0, 29, 2, c);
                pixel(p, 13, -1, 3, 2, c);
                pixel(p, 15, -2, 2, 2, c);
                pixel(p, 3, 0, 9, 1, frost);
                p.restore();
            }
            p.rotate(qRadiansToDegrees(bank));
            for (int x : {-9, 9}) {
                for (int i = 0; i < 13; i++) pixel(p, x - i * .77, -11 + i, 1, 1, ice);
                pixel(p, x - 10, -1, 4, 1, "#2ca6bb");
                pixel(p, x - 2, -12, 4, 4, "#248b91");
                pixel(p, x - 1, -12, 3, 2, mint);
            }
        }
        p.translate(-10, -21);
        p.drawImage(0, 0, crown);
        if (ski) {
            pixel(p, 2, 16, 16, 1, "#ffb657");
            p.drawImage(0, -3, hat);
            if (lightBackdrop) {
                pixel(p, 2, 3, 13, 1, ice);
                pixel(p, -3, pompom - 1, 6, 6, ice);
            }
            pixel(p, -2, pompom, 4, 4, frost);
        }
        const QColor ink("#39182b"), rose("#d24a78");
        pixel(p, 5, 19, 3, 2 - step, rose);
        pixel(p, 13, 19, 3, 1 + step, rose);
        for (int x : {7, 14}) {
            if (face == Face::Dizzy) {
                for (int i = 0; i < 3; i++) {
                    pixel(p, x + i, 10 + i, 1, 1, ink);
                    pixel(p, x + i, 12 - i, 1, 1, ink);
                }
            } else if (face == Face::Blink || face == Face::Sleep || (face == Face::Wink && x == 14)) {
                pixel(p, x, 12, 2, 1, ink);
            } else {
                pixel(p, x, 10, 2, 3, ink);
                pixel(p, x, 10, 1, 1, frost);
            }
            pixel(p, x == 7 ? 5 : 15, 13, 2, 1, rose);
        }
        if (face == Face::Surprise)
            pixel(p, 10, 12, 2, 2, ink);
        else {
            pixel(p, 10, 13, 3, 1, ink);
            if (face != Face::Sleep) {
                const int y = face == Face::Dizzy ? 14 : 12;
                pixel(p, 10, y, 1, 1, ink);
                pixel(p, 12, y, 1, 1, ink);
            }
        }
        p.restore();
    }

    void actor(QPainter &p, Face face, bool ski, double time, int step, double bank, double edge, bool lightBackdrop) {
        const int pompom = ski ? qRound(std::sin(time * 22)) : 0;
        if (face == Face::Sleep && ski && !lightBackdrop && bank == .06 && edge == 1 && !step) {
            // Only the pompom moves within the sleeping skier. Keep the breathing transform live.
            static const auto frames = [] {
                std::array<QImage, 3> images;
                for (int y = -1; y <= 1; ++y) {
                    auto &image = images[y + 1];
                    image = QImage(40 * 4, 32 * 4, QImage::Format_ARGB32_Premultiplied);
                    image.fill(Qt::transparent);
                    QPainter sprite(&image);
                    sprite.scale(4, 4);
                    sprite.translate(20, 28);
                    drawActor(sprite, Face::Sleep, true, y, 0, .06, 1, false);
                }
                return images;
            }();
            p.drawImage(QRect(-20, -28, 40, 32), frames[pompom + 1]);
        } else {
            drawActor(p, face, ski, pompom, step, bank, edge, lightBackdrop);
        }
    }

    void Scene::castle(QPainter &p, int width) const {
        const double d = course ? course->distance : 0;
        const QColor distantWall(dark ? "#302028" : "#efdae4"), stone(dark ? "#4c2b3c" : "#d6a6b8"),
            top(dark ? "#825064" : "#a05a77"), brick(dark ? "#65384a" : "#bc819a"), light(dark ? "#ffc087" : "#fffae5");
        for (int x = -int(d * .09) % 44; x < width; x += 44) {
            pixel(p, x, 36, 44, 4, distantWall);
            for (int j = 0; j < 44; j += 11) pixel(p, x + j, 34, 6, 2, distantWall);
            pixel(p, x + 6, 30, 12, 10, distantWall);
            pixel(p, x + 8, 28, 8, 2, distantWall);
            for (int j = 0; j < 3; j++) pixel(p, x + 30 + j * 4, 28, 2, 3, distantWall);
            pixel(p, x + 30, 30, 10, 10, distantWall);
        }
        const int base = width - 35 - qRound(d * .62);
        for (int offset : {0, -12, 12}) {
            const int x = base + offset, h = offset == 0 ? 22 : offset < 0 ? 13 : 15, y = 40 - h;
            pixel(p, x, y, 13, h, stone);
            pixel(p, x + 10, y, 3, h, brick);
            pixel(p, x - 1, y, 15, 2, top);
            for (int j = 0; j < 4; j++) pixel(p, x - 1 + 4 * j, y - 2, 3, 2, top);
            pixel(p, x + 5, y + 5, 2, 4, light);
            pixel(p, x + 1, y + 11, 3, 1, brick);
            if (!offset && !course) {
                pixel(p, x + 4, y - 12, 1, 12, top);
                pixel(p, x - 3, y - 12, 7, 5, "#cb5d83");
                pixel(p, x - 7, y - 11, 4, 2, "#cb5d83");
                pixel(p, x - 7, y - 8, 4, 2, "#cb5d83");
                pixel(p, x, y - 11, 2, 2, light);
            }
        }
        pixel(p, base + 3, 35, 7, 5, distantWall);
        pixel(p, base + 4, 34, 5, 1, distantWall);
        for (int x = -int(d) % 16; x < width; x += 16) {
            pixel(p, x, 41, 16, 6, stone);
            pixel(p, x, 41, 1, 3, brick);
            pixel(p, x + 8, 45, 1, 2, brick);
            pixel(p, x + 1, 42, 6, 1, brick);
            pixel(p, x + 11, 45, 3, 1, brick);
        }
        pixel(p, 0, 40, width, 1, top);
        pixel(p, 0, 44, width, 1, distantWall);
        for (int x = 4; x < width; x += 29) sparkle(p, x, 6 + ((x - 4) * 17) % 19, top, x % 3 == 1 ? 1 : 0);
        if (!course) {
            static const QImage spikes = art("spikes");
            if (width > 210) p.drawImage(qRound(width * .71), 33, spikes);
            return;
        }
        p.save();
        p.setOpacity(dark ? .62 : .7);
        for (auto v : course->views) p.drawImage(qRound(v.x), 4, landmark(v.id));
        p.restore();
        for (const auto &o : course->items) {
            p.save();
            p.translate(qRound(23 + course->offset(o)), qRound(40 - o.y));
            itemSprite(p, o.kind, course->time, course->radius());
            p.restore();
        }
    }

    void Scene::village(QPainter &p, int width) const {
        for (int x = 0; x < width; x++) {
            int y = qRound(33 + 6 * std::sin(x * .05) + 3 * std::sin(x * .152));
            pixel(p, x, y, 1, 47 - y, dark ? "#34304b" : "#dacfe6");
        }
        for (int x = 3; x < width; x += 14) pine(p, x, 43, 9 + x * 7 % 11, dark ? "#47436a" : "#aa9fc3");
        if (width > 205) chalet(p, width - 40, 41 + 2 * std::sin((width - 63) / 24.));
        for (int x = 0; x < width; x++) {
            int y = qRound(39 + 2 * std::sin((x - 23) / 24.));
            pixel(p, x, y, 1, 47 - y, dark ? "#696898" : "#95b9de");
            pixel(p, x, y, 1, 3, frost);
        }
    }

    QRegion Scene::idleDamage(QRect field, bool winter, double previous, double now) {
        if (field.isEmpty()) return {};
        const int width = (field.width() + 1) / 2;
        // Scene coordinates are doubled. Include the mascot's entire jump and butterfly path.
        QRegion dirty(QRect(0, 0, 128, field.height()));
        if (winter) {
            if (width > 205) dirty += QRect(2 * (width - 42), 12, 24, 36); // chimney smoke
            // Snow spans the field but only needs a repaint when a flake moves or wraps.
            for (int i = 0; i < 20; ++i) {
                if (flake(i, width, previous) != flake(i, width, now)) {
                    dirty += QRect(0, 28, field.width(), 54);
                    break;
                }
            }
        } else if (width > 177) {
            dirty += QRect(2 * (width / 4 - 16), 32, 68, 36); // bobbing gems
        }
        return dirty.translated(field.topLeft()) & field;
    }

    void Scene::idleDetails(QPainter &p, int width) const {
        static const QImage gem = art("gem");
        if (!winter) {
            if (width > 177)
                for (int i = -1; i <= 1; ++i)
                    p.drawImage(width / 4 + i * 12 - 3, 18 + i * i * 5 + qRound(std::sin(idleTime * 3 + i)), gem);
            return;
        }
        if (width > 205) smoke(p, width - 40, 41 + 2 * std::sin((width - 63) / 24.), idleTime);
        if (!reduced) {
            QRect flakes[20];
            for (int i = 0; i < 20; ++i) flakes[i] = QRect(flake(i, width, idleTime), QSize(1, 1));
            p.setPen(Qt::NoPen);
            p.setBrush(dark ? ice : frost);
            p.drawRects(flakes, 20);
        }
        if (width > 190)
            for (int i = 0; i < 3; i++) p.drawImage(46 + i * 11, i == 1 ? 22 : 26, gem);
    }

    void Scene::mascot(QPainter &p, int width) const {
        if (intro) return;
        const double t = !course && !reduced ? std::fmod(idleTime, 16.) : 0.;
        double x = 23, y = 40 - (course ? course->height : 0), angle = 0, stretch = 1, facing = 1;
        int step = course && !course->height ? int(course->time * 9) % 2 : 0;
        const bool sleep = !course && asleep && !hover;
        Face face = course && course->over    ? Face::Dizzy
                    : sleep                   ? Face::Sleep
                    : std::fmod(t, 4.) > 3.84 ? Face::Blink
                                              : Face::Smile;
        if (!course && !reduced) {
            static const QImage z = art("sleep"), heart = art("heart"), wing = art("butterfly"), fold = art("fold");
            if (sleep) {
                stretch = 1 - .06 * (1 + std::sin(2 * t));
                for (int i = 0; i < 2; i++) {
                    const double u = std::fmod(t + i, 2.);
                    p.drawImage(qRound(x + 10 + u * 4), qRound(20 - u * 7), z);
                }
            } else if (greeting > 0) {
                const double u = 1 - greeting / 1.35;
                face = Face::Wink;
                angle = -9;
                y -= 6 * std::sin(M_PI * u);
                p.drawImage(qRound(x + 10 + std::sin(u * 6) * 2), qRound(18 - u * 17), heart);
            } else if (t > 3.5 && t < 4.8) {
                const double u = (t - 3.5) / 1.3, j = std::clamp((u - .18) / .64, 0., 1.);
                stretch -= .24 * std::sin(M_PI * std::min({u, 1 - u, .18}) / .18);
                angle = 360 * j;
                y -= 60 * j * (1 - j);
                face = Face::Surprise;
            } else if (!winter && t > 9 && t < 12) {
                const double u = (t - 9) / 3;
                facing = u < .5 ? 1 : -1;
                step = int(u * 12) % 2;
                x += std::clamp(width / 2 - 36, 0, 17) * std::sin(M_PI * u);
                y -= std::abs(std::sin(u * M_PI * 6)) * 4;
                p.drawImage(qRound(x - 3 + std::clamp((.5 - u) * 10, -1., 1.) * 11), qRound(9 + std::sin(t * 7) * 3),
                            std::sin(30 * t) > 0 ? wing : fold);
            } else
                y -= 1 + std::sin(t * 3);
        }
        pixel(p, x - 7, 39, 14, 1, QColor(57, 24, 43, 100));
        p.save();
        p.translate(qRound(x), qRound(y - 10 * stretch));
        if (course && course->shield) {
            p.setPen(QPen(mint, 1));
            p.setBrush(Qt::NoBrush);
            p.drawEllipse(QPointF(0, -1), 14, 14);
            sparkle(p, -10, -11, mint);
        }
        p.rotate(angle);
        p.scale(facing / stretch, stretch);
        p.translate(0, winter ? 7 : 10);
        if (winter) p.scale(.88, .88);
        actor(p, face, winter, idleTime, step, .06);
        p.restore();
    }

    void Scene::mountains(QPainter &p, int width, double h) const {
        const auto &c = *course;
        const double dusk = (1 - std::cos(c.time * .072)) / 2, drift = (c.camera - .282 * c.distance) * .06;
        QLinearGradient sky(0, 0, 0, h * .77);
        sky.setColorAt(0, "#514780");
        sky.setColorAt(.34, "#c37998");
        sky.setColorAt(.61, "#ffb180");
        sky.setColorAt(.9, "#ffe1a0");
        sky.setColorAt(1, "#ffcf96");
        const QRectF bounds(0, 0, width, h);
        p.fillRect(bounds, sky);
        p.fillRect(bounds, QColor(24, 36, 82, qRound(227 * dusk)));
        const double sx = width * .69, sy = h * (.335 + .054 * dusk) - drift, r = std::min(h * .102, width * .074);
        QRadialGradient glow(sx, sy, r * 3.9);
        glow.setColorAt(0, QColor(255, 236, 171, 140));
        glow.setColorAt(1, QColor(255, 217, 160, 0));
        p.fillRect(bounds, glow);
        p.setPen(Qt::NoPen);
        p.setBrush(QColor("#fff4cc"));
        p.drawEllipse(QPointF(sx, sy), r, r);
        for (int i = 1; i < 94; i++)
            pixel(p, c.noise(i) * width, c.noise(400 + i) * h * .41, 1, 1, QColor(252, 234, 255, int(255 * dusk)));

        const QColor light[]{"#efaa93", "#c7818c", "#89638c"}, shade[]{"#d09399", "#a16e90", "#65547e"},
            cap[]{"#ffdcc0", "#ffc9b1", "#d8a2b3"};
        const double rates[]{.024, .062, .125};
        for (int layer = 0; layer < 3; layer++) {
            const double shift = c.distance * rates[layer], span = width * (.36 + layer * .115);
            const double base = h * (.62 + layer * .073) - drift * (1 + layer);
            for (int i = int(shift / span) - 1; i <= (width + shift) / span + 1; i++) {
                const int ix = 30 * layer + i;
                const double x = (i + .19 + .38 * c.noise(ix + 180)) * span - shift;
                const double rise = h * (.16 + .2 * c.noise(ix + 81) + layer * .025), peak = base - rise, half = span * .94;
                QPolygonF ridge{{x, peak}};
                for (int j = 1; j <= 32; j++) {
                    const double t = j / 32., y = peak + rise * (t + .042 * std::sin(j * .77) + .04 * c.noise(ix * 83 + j));
                    ridge.append({x + half * t, y});
                    ridge.prepend({x - half * t, y + .075 * rise * std::sin(j * .53)});
                }
                const double s = x < sx ? 1 : -1;
                QPolygonF face, snowcap;
                for (int j = 0; j <= 32; ++j) face.append(ridge[32 + int(s) * j]);
                for (int j = 25; j <= 40; ++j) snowcap.append(ridge[j]);
                ridge << QPointF(x + half, h) << QPointF(x - half, h);
                polygon(p, ridge, shade[layer]);
                face << QPointF(x - s * .16 * half, base) << QPointF(x, peak + rise * .53)
                     << QPointF(x - s * half * .18, peak + rise * .56) << QPointF(x - s * half * .06, peak + rise * .33);
                polygon(p, face, light[layer]);
                snowcap << QPointF(x + half * .09, peak + rise * .19) << QPointF(x + half * .035, peak + rise * .13)
                        << QPointF(x - half * .06, peak + rise * .225) << QPointF(x - half * .16, peak + rise * .24);
                polygon(p, snowcap, cap[layer]);
            }
            QLinearGradient mist(0, base - h * .26, 0, base + h * .10);
            mist.setColorAt(0, QColor(255, 207, 156, 0));
            mist.setColorAt(1, QColor(255, 212, 170, 134));
            p.fillRect(QRectF(0, base - h * .26, width, h * .36), mist);
        }

        for (int layer = 0; layer < 2; ++layer) {
            const double shift = c.distance * (layer ? .38 : .22);
            const QColor color(layer ? "#38385c" : "#635077");
            auto rim = [&](double x) {
                return h * (layer ? .693 : .55) + h * .058 * std::sin((x + shift) / 48 + layer * 2) +
                       7 * std::cos((x + shift) / 95) - drift * (layer + 2);
            };
            QPolygonF ridge{{0, h}};
            for (int x = 0; x <= width + 3; x += 3) ridge.append({double(x), rim(x)});
            ridge.append({double(width), h});
            polygon(p, ridge, color);
            for (int i = int(shift / 5) - 2; i < (width + shift) / 5 + 2; ++i) {
                double x = i * 5 - shift;
                pine(p, x, rim(x) + 3, (layer ? 25 : 11) * (.27 + c.noise(i + 900)), color);
            }
            if (!layer) {
                for (double x = 266 - std::fmod(shift, 650.); x < width + 46; x += 650)
                    if (x > -46) {
                        chalet(p, x, rim(x));
                        smoke(p, x, rim(x), reduced ? 0 : c.time);
                    }
                for (auto v : c.views) {
                    const double y = rim(v.x + 32) - 3;
                    pixel(p, v.x, y, 64, 3, "#a288a2");
                    p.drawImage(qRound(v.x), qRound(y) - 34, landmark(v.id));
                }
            }
        }
        p.fillRect(bounds, QColor(27, 41, 86, qRound(95 * dusk)));
        if (!reduced) {
            for (int k = 0; k < 4; k++) {
                const double x = width + 30 - std::fmod(c.distance * .055 + c.time * 5 + width * .62, width + 110.) + k * 10;
                const double y = h * .24 + 4 * std::sin(k * 2 + c.time * .4), wing = 1.6 * std::sin(c.time * 4 + k);
                p.setPen(QPen(QColor(70, 52, 90, 173), .7));
                p.drawPolyline(QPolygonF{{x - 3, y - wing}, {x, y + 1}, {x + 3, y - wing}});
            }
            for (int i = 0; i < 38; i++)
                pixel(p, width - std::fmod(i * 73 + c.distance * (.1 + .04 * (i % 4)), width),
                      std::fmod(i * 31 + c.time * (7 + i % 9), h), 1, 1, QColor(255, 250, 255, 149));
        }
    }

    void Scene::snow(QPainter &p, int width, double h) const {
        const auto &c = *course;
        p.setRenderHint(QPainter::Antialiasing);
        mountains(p, width, h);
        const double base = c.ground(c.distance), z = c.lens, hx = width * .235;
        p.translate(hx, h * .607 + (base - c.camera) * z);
        p.scale(z, z);
        const double lo = -hx / z - 5, hi = (width - hx) / z + 5;
        auto surface = [&](double x) { return c.ground(c.distance + x) - base; };
        for (int i = int(std::floor((c.distance + lo) / 73)); i < (c.distance + hi) / 73 + 1; ++i) {
            double x = i * 73 - c.distance + c.noise(i + 44) * 31;
            if (c.noise(88 + i) > .46) {
                pine(p, x, surface(x) + 3, 44 + c.noise(i * 3) * 47, "#272c4b");
                pine(p, x + 17, surface(x + 17) + 2, 23 + c.noise(i + 92) * 31, "#323455");
            }
        }
        QPolygonF edge;
        for (double x = lo; x <= hi + 3; x += 3) edge.append({x, surface(x)});
        auto fill = edge;
        fill << QPointF(hi + 3, h / z + 280) << QPointF(lo, h / z + 280);
        QLinearGradient wash(0, -34, 0, 151);
        wash.setColorAt(0, "#a4a8d1");
        wash.setColorAt(.46, "#777fab");
        wash.setColorAt(1, "#494c77");
        p.setPen(Qt::NoPen);
        p.setBrush(wash);
        p.drawPolygon(fill);
        for (int depth : {37, 16, 6}) {
            auto stripe = edge;
            for (auto it = edge.crbegin(); it != edge.crend(); ++it)
                stripe.append(*it + QPointF(0, depth * (.84 + .16 * std::cos((c.distance + it->x()) * .036))));
            polygon(p, stripe, depth == 37 ? "#a5aed5" : depth == 16 ? "#c7cfee" : "#ebecff");
        }
        p.setPen(QPen(QColor("#fff7ec"), 2.4));
        p.drawPolyline(edge);

        for (const auto &o : c.items) {
            const double x = c.offset(o);
            if (x > hi + 24 || x + o.length < lo - 10) continue;
            if (o.kind == Kind::Rail) {
                QPolygonF cord;
                const int n = int(std::ceil(o.length / 125)) * 12;
                for (int i = 0; i <= n; ++i) {
                    const double u = o.length * i / n, px = x + u, y = c.cable(o, o.x + u) - base;
                    cord.append({px, y});
                    if (i % 12 == 0) {
                        p.setPen(QPen(QColor("#573e57"), 2.8));
                        p.drawLine(QPointF(px, y - 10), QPointF(px, y + 33));
                        polygon(p, {{px, y - 10}, {px + 12, y - 7}, {px, y - 3}}, "#ff6c70");
                    } else if (i % 2 == 0)
                        polygon(p, {{px - 3, y}, {px + 3, y}, {px, y + 7}}, i % 4 ? "#ec7466" : "#ffc079");
                }
                p.setPen(QPen(QColor("#422a4b"), 3));
                p.drawPolyline(cord);
                p.setPen(QPen(QColor("#ffc079"), 1));
                p.drawPolyline(cord);
            } else if (o.kind == Kind::Ramp) {
                QPolygonF lip;
                for (int j = 0; j <= 24; j += 2) lip.append({x - 24 + j, surface(x - 24 + j) - 11 * j * j / 576.});
                auto ramp = lip;
                ramp << QPointF(x, surface(x) + 3) << QPointF(x - 24, surface(x - 24) + 3);
                polygon(p, ramp, "#477391");
                p.setPen(QPen(frost, 2.4));
                p.drawPolyline(lip);
                double y = surface(x) - 11;
                p.drawLine(QPointF(x, y), QPointF(x, y - 14));
                polygon(p, {{x, y - 14}, {x + 10, y - 11}, {x, y - 8}}, "#fd5963");
            } else {
                p.save();
                p.translate(x, surface(x) - o.y);
                if (o.kind == Kind::Rock || o.kind == Kind::Log) p.rotate(qRadiansToDegrees(std::atan(c.slope(o.x))));
                itemSprite(p, o.kind, c.time);
                p.restore();
            }
        }
        if (!c.airborne && !reduced) {
            const double force = 1 + (c.boost ? .6 : 0) + c.landing * 5;
            for (int i = 0; i < 24; i++) {
                const double u = std::fmod(c.time * 2.7 + i * .23, 1.), x = -9 - u * (20 + i % 14) * force;
                const double y = c.rail ? c.cable(*c.rail, c.distance + x) - base : surface(x);
                pixel(p, x, y - 2 - std::sin(u * M_PI) * (i % 9) * force, 2, 2,
                      c.rail || c.boost ? gold
                      : i % 2           ? frost
                                        : ice);
            }
        }
        if (!reduced) sparks(p, c);
        p.translate(0, -c.height - 12);
        p.setBrush(Qt::NoBrush);
        if (c.boost) {
            p.setPen(QPen(gold, 1.6));
            p.drawArc(QRectF(-21, -21, 42, 42), 90 * 16, -qRound(360 * 16 * c.boost / c.boostDuration));
        }
        if (c.shield) {
            p.setPen(QPen(mint, 1.5));
            p.drawEllipse(QPointF(0, 0), 19, 19);
            sparkle(p, 13, -14, mint);
        }
        p.rotate(qRadiansToDegrees(c.over ? .86 : c.pitch - c.rotation));
        p.translate(0, 10);
        p.scale(1, 1 - .16 * std::sin(c.landing / .23 * M_PI));
        actor(p, c.over ? Face::Dizzy : c.airborne ? Face::Surprise : Face::Smile, true, c.time, 0, .07 - c.pitch * .6);
    }

    void Scene::draw(QPainter &p, QSize size, IdleBackdrop &backdrop) const {
        if (size.isEmpty()) return;
        p.save();
        const int width = (size.width() + 1) / 2;
        if (!course) {
            // The season is fixed for the lifetime of the owning Game.
            const qreal dpr = p.device()->devicePixelRatioF();
            const QSize pixels(qCeil(size.width() * dpr), qCeil(size.height() * dpr));
            auto &image = backdrop.image;
            if (image.size() != pixels || image.devicePixelRatio() != dpr || backdrop.dark != dark) {
                backdrop.dark = dark;
                image = QImage(pixels, QImage::Format_RGB32);
                image.setDevicePixelRatio(dpr);
                image.fill(Colors().surface);
                QPainter layer(&image);
                QPainterPath clip;
                clip.addRoundedRect(QRectF(QPointF(), size), 8, 8);
                layer.setClipPath(clip);
                layer.scale(2, 2);
                if (!dark) layer.fillRect(0, 0, width, 47, QColor(LightSky));
                if (winter)
                    village(layer, width);
                else
                    castle(layer, width);
            }
            p.drawImage(0, 0, image);
        }
        p.scale(2, 2);
        if (winter && course)
            snow(p, width, size.height() * .5);
        else {
            if (!course)
                idleDetails(p, width);
            else {
                if (!dark) p.fillRect(0, 0, width, 47, QColor(LightSky));
                castle(p, width);
            }
            mascot(p, width);
            if (course && !reduced) {
                p.translate(23, 40);
                sparks(p, *course);
            }
        }
        p.restore();
    }
}
