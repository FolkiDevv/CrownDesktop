#include "Game.h"
#include "Scene.h"
#include "src/crown/ui/theme/SimpleTheme.h"

#include <QApplication>
#include <QKeyEvent>
#include <QPainter>
#include <QtMath>

namespace Crown::Ui::Runner {
    namespace {

        double unit(double t) {
            return std::clamp(t, 0., 1.);
        }
        double ease(double t) {
            t = unit(t);
            return t * t * (3 - 2 * t);
        }
        double mix(double a, double b, double u) {
            return a + (b - a) * u;
        }

        const QImage &snowPowder(bool dark) {
            static const QImage powder(":/runner/powder.png");
            if (dark || powder.isNull()) return powder;
            static const QImage bluePowder = [] {
                QImage image = powder.convertToFormat(QImage::Format_ARGB32_Premultiplied);
                QPainter tint(&image);
                tint.setCompositionMode(QPainter::CompositionMode_SourceAtop);
                tint.fillRect(image.rect(), QColor(57, 134, 196, 150));
                tint.end();
                return image;
            }();
            return bluePowder;
        }

        class Splash final : public QWidget {
        public:
            Splash(QWidget *host, QPoint from, QPoint to, bool festive)
                : QWidget(host), start(from), end(to), christmas(festive) {
                setAttribute(Qt::WA_TransparentForMouseEvents);
                setAttribute(Qt::WA_DeleteOnClose);
                setObjectName("runnerIntro");
                setGeometry(host->rect());
                qApp->installEventFilter(this);
                connect(&timer, &QTimer::timeout, this, [this] {
                    if (clock.elapsed() >= duration())
                        close();
                    else
                        update();
                });
                timer.setTimerType(Qt::PreciseTimer);
                clock.start();
                timer.start(16);
                show();
                raise();
            }

        protected:
            bool eventFilter(QObject *watched, QEvent *event) override {
                if (watched == parentWidget() &&
                    (event->type() == QEvent::Hide ||
                     (event->type() == QEvent::WindowStateChange && parentWidget()->isMinimized()))) {
                    close();
                    return false;
                }
                if (!isVisible()) return false;
                if (event->type() == QEvent::KeyPress && static_cast<QKeyEvent *>(event)->key() == Qt::Key_Escape) {
                    close();
                    return true;
                }
                if (event->type() == QEvent::MouseButtonPress ||
                    (watched == parentWidget() &&
                     (event->type() == QEvent::WindowDeactivate || event->type() == QEvent::Resize)))
                    close();
                return false; // The original click belongs to the underlying control.
            }
            void paintEvent(QPaintEvent *) override {
                QPainter p(this);
                const double t = unit(clock.elapsed() / double(duration()));
                if (christmas)
                    downhill(p, t);
                else
                    leap(p, t);
            }

        private:
            int duration() const { return christmas ? 1850 : 1500; }
            void leap(QPainter &p, double t) {
                auto arc = [this](double u) {
                    return QPointF(mix(start.x(), end.x(), u), mix(start.y(), end.y(), u * u) - 125 * u * (1 - u));
                };
                for (int i = 1; i <= 19; i++) {
                    const double a = t - i * .016;
                    if (a < .09 || a > .82) continue;
                    const auto v = arc((a - .09) / .73);
                    p.setOpacity(1 - i / 20.);
                    sparkle(p, v.x() + std::sin(i * 12) * 13, v.y() - 18 + std::sin(i * 3) * 11,
                            i % 2 ? "#ffe38b" : "#ff8ead", 1 + i % 4);
                }
                p.setOpacity(1);
                const double u = unit((t - .09) / .73), bounce = std::sin(M_PI * unit((t - .82) / .18));
                const double scale = 2 + 1.7 * unit(width() / 570.) * std::sin(M_PI * u);
                p.translate(arc(u));
                if (t > .82) sparkle(p, 26, -28, "#ffe38b", qRound(8 * bounce));
                p.translate(0, -10 * scale - 13 * bounce);
                p.rotate(-360 * ease(u));
                p.scale(scale, scale);
                p.translate(0, 10);
                actor(p, t > .68 ? Face::Wink : t > .23 ? Face::Surprise : Face::Smile, false, t);
            }
            void downhill(QPainter &p, double t) {
                constexpr double begin = .065, turn = .36, second = .60, stop = .90;
                const double left = std::max(54., std::min(width() * .39, start.x() - width() * .24));
                const double right = std::min(width() - 68., std::max(width() * .70, end.x() + width() * .28));
                const double top = start.y() < end.y() - 160 ? start.y() : 90;
                const double size = unit(width() / 570.);
                const bool dark = SimpleTheme::instance()->isDark();
                const QColor ice(dark ? "#b0dafa" : "#5087bb"), snow(dark ? "#f5fbff" : "#85b8de");
                auto path = [&](double v) {
                    const double y = mix(top, end.y(), ease((v - begin) / (stop - begin)));
                    const double x = v < turn     ? mix(start.x(), left, ease((v - begin) / (turn - begin)))
                                     : v < second ? mix(left, right, ease((v - turn) / (second - turn)))
                                                  : mix(right, end.x(), ease((v - second) / (stop - second)));
                    return QPointF(x, y);
                };
                for (int i = 0; i < 56; ++i) {
                    const double v = t - i * .003;
                    if (v <= begin || v > stop) continue;
                    auto at = path(v).toPoint();
                    p.setOpacity((1 - i / 56.) * .62);
                    p.fillRect(at.x() - 3, at.y() - 2, 6, 3, ice);
                    p.fillRect(at.x() + 2, at.y() + 5, 6, 3, snow);
                }
                auto spray = [&](double at, int direction, int count, double span, double life) {
                    for (int i = 0; i < count; i++) {
                        const double born = at - .044 + i % 11 * .007, u = (t - born) / life;
                        if (u < 0 || u > 1) continue;
                        auto pos = path(born);
                        const int r = 2 + i % 6;
                        p.setOpacity(std::pow(1 - u, .75));
                        p.fillRect(qRound(pos.x() + direction * span * u * (.13 + i * 53 % 103 / 100.)),
                                   qRound(pos.y() - span * u * (.3 + i * 43 % 106 / 100.) + span * u * u * 1.35), r, r,
                                   i % 3 ? snow : ice);
                    }
                };
                spray(begin + .06, 1, 23, 86 * size, .17);
                spray(turn, -1, 50, 175 * size, .26);
                spray(second, 1, 50, 175 * size, .26);
                spray(stop, -1, 32, 93 * size, .145);
                const double firstBank = std::exp(-std::pow(t - turn, 2) / .003),
                             nextBank = std::exp(-std::pow(t - second, 2) / .003);
                const double facing = t < turn || t >= second ? -1 : 1;
                const auto tangent = path(t + .01) - path(t - .01);
                const double edge = ease(std::min(std::abs(t - turn), std::abs(t - second)) / .055);
                const double angle = std::atan2(tangent.y(), std::abs(tangent.x())) * .48 * edge * ease((t - begin) / .05) *
                                     (1 - ease((t - .805) / .095));
                const double scale =
                    2 + size * (1.3 * std::sin(M_PI * unit((t - begin) / (stop - begin))) + .8 * (firstBank + nextBank));
                p.save();
                p.setOpacity(1);
                p.translate(path(t));
                p.scale(facing, 1);
                p.rotate(qRadiansToDegrees(angle));
                p.scale(scale, scale);
                actor(p,
                      t > .73              ? Face::Wink
                      : t > .42 && t < .62 ? Face::Surprise
                                           : Face::Smile,
                      true, t, 0, .06 * edge - angle * .48 + facing * .33 * (firstBank - nextBank), edge, !dark);
                p.restore();
                const auto &powder = snowPowder(dark);
                const auto mid = path(turn);
                for (int i = 0; i < 17; i++) {
                    const double age = t - turn - .015 * (i % 7);
                    if (age < 0 || age > .4) continue;
                    const double depth = std::pow(unit(age / .19), 2), a = i * 2.4, r = .19 + (i * 17 % 31) / 100.;
                    const double x = mix(mid.x(), width() * (.45 + std::cos(a) * r), depth);
                    const double y =
                        mix(mid.y(), height() * (.5 + std::sin(a) * r), depth) + std::pow(std::max(0., age - .2), 2) * 310;
                    const int z = std::max(1, qRound((1 + depth * (i % 4 ? 3 : 4 + i % 3)) * size));
                    p.setOpacity((1 - ease((age - .19) / .21)) * .87);
                    if (i % 4 == 0 && !powder.isNull())
                        p.drawImage(QRect(qRound(x) - 6 * z, qRound(y) - 5 * z, 13 * z, 10 * z), powder);
                    else
                        sparkle(p, x, y, snow, z);
                }
            }

            QPoint start, end;
            bool christmas;
            QTimer timer;
            QElapsedTimer clock;
        };
    }

    void Game::showIntro(QWidget *connectButton) {
        auto *host = window();
        if (settings.value("introSeen", false).toBool()) return;
        settings.setValue("introSeen", true);
        if (!host->isVisible() || host->isMinimized() || reduced || course || covered) return;
        const QPoint from = connectButton && connectButton->isVisible() && connectButton->window() == host
                                ? connectButton->mapTo(host, QPoint(2, connectButton->height() - 4))
                                : QPoint(host->width() - 90, 104);
        // A fresh profile opens on Welcome. A short window may also put the track below the fold.
        const QPoint landing = mapTo(host, track().topLeft() + QPoint(46, 80));
        const QPoint to = isVisible() && host->rect().contains(landing) ? landing : QPoint(host->width() * .32, host->height() * .86);
        intro = new Splash(host, from, to, holiday(launchDate));
        connect(this, &QObject::destroyed, intro, &QWidget::close);
        connect(intro, &QObject::destroyed, this, [this] {
            intro = nullptr;
            schedule();
            update();
        });
        timer.stop();
        update();
    }
}
