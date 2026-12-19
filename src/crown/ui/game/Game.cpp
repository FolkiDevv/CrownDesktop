#include "Game.h"
#include "Places.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/servers/Countries.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Overlays.h"

#include <QApplication>
#include <QDesktopServices>
#include <QDir>
#include <QFileInfo>
#include <QGridLayout>
#include <QKeyEvent>
#include <QLabel>
#include <QPainter>
#include <QPainterPath>
#include <QPaintEvent>
#include <QScrollArea>
#include <QSlider>
#include <QStyle>
#include <QStyleHints>
#include <QToolButton>
#include <QtMath>
#if QT_VERSION >= QT_VERSION_CHECK(6, 12, 0)
#include <QAccessibilityHints>
#endif

namespace Crown::Ui::Runner {
    namespace {
        enum class Icon { Book, Trophy, Speaker, Muted, Pause, Replay };

        QIcon symbol(Icon icon) {
            QPixmap pm(36, 36);
            pm.fill(Qt::transparent);
            QPainter p(&pm);
            p.setRenderHint(QPainter::Antialiasing);
            p.scale(2, 2);
            p.setPen(QPen(Colors().onSurfaceVariant, 1.5, Qt::SolidLine, Qt::RoundCap, Qt::RoundJoin));
            if (icon == Icon::Book) {
                p.drawPolygon(QPolygonF{{2, 4}, {7, 2}, {11, 4}, {16, 2}, {16, 14}, {11, 16}, {7, 14}, {2, 16}});
                p.drawLine(7, 2, 7, 14);
                p.drawLine(11, 4, 11, 16);
            } else if (icon == Icon::Trophy) {
                p.drawArc(QRectF(2, 3, 14, 7), 180 * 16, 180 * 16);
                p.drawRoundedRect(QRectF(5, 2, 8, 10), 3, 3);
                p.drawLine(9, 12, 9, 16);
                p.drawLine(6, 16, 12, 16);
            } else if (icon == Icon::Pause) {
                p.fillRect(4, 3, 3, 12, Colors().onSurfaceVariant);
                p.fillRect(11, 3, 3, 12, Colors().onSurfaceVariant);
            } else if (icon == Icon::Replay) {
                p.drawArc(QRectF(3, 3, 12, 12), 180 * 16, 300 * 16);
                p.drawPolyline(QPolygonF{{5, 2}, {5, 6}, {9, 6}});
            } else {
                p.drawPolygon(QPolygonF{{2, 7}, {5, 7}, {9, 3}, {9, 15}, {5, 11}, {2, 11}});
                if (icon == Icon::Muted) {
                    p.drawLine(12, 7, 16, 11);
                    p.drawLine(16, 7, 12, 11);
                } else {
                    for (int r : {4, 7}) p.drawArc(QRect(9 - r, 9 - r, 2 * r, 2 * r), -45 * 16, 90 * 16);
                }
            }
            p.end();
            pm.setDevicePixelRatio(2);
            return QIcon(pm);
        }

        bool jumpKey(int key) {
            return key == Qt::Key_Space || key == Qt::Key_Up || key == Qt::Key_Return || key == Qt::Key_Enter;
        }

        Place localized(int id) {
            const bool ru = Servers::Countries::Russian();
            return place(id, ru, QLocale::system().bcp47Name());
        }
    }

    Game::Game(QWidget *parent, QDate date)
        : QWidget(parent), launchDate(date), winter(snowSeason(date)),
          settings(QFileInfo(CrownSettings::instance()->filePath()).dir().filePath("runner.ini"), QSettings::IniFormat) {
        settings.beginGroup("runner");
        volume = std::clamp(settings.value("volume", 40).toInt(), 1, 100);
        muted = settings.value("muted", false).toBool();
        best = std::max(0, settings.value("best").toInt());
        QList<int> ids;
        for (const auto &value : settings.value("visits").toStringList()) {
            bool ok = false;
            int id = value.toInt(&ok);
            if (ok) ids.append(id);
        }
        album = Album(ids);
        setFocusPolicy(Qt::StrongFocus);
        setCursor(Qt::PointingHandCursor);
        setMinimumWidth(240);
        auto tool = [this](QString name) {
            auto *b = new QToolButton(this);
            b->setObjectName(name);
            b->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
            b->setIconSize({18, 18});
            b->setFocusPolicy(Qt::StrongFocus);
            return b;
        };
        book = tool("album");
        board = tool("leaderboard");
        mute = tool("mute");
        toggle = tool("pause");
        back = tool("back");
        level = new QSlider(Qt::Horizontal, this);
        level->setRange(0, 100);
        level->setAccessibleName(tr("Game volume"));
        level->setValue(muted ? 0 : volume);
        level->setCursor(Qt::ArrowCursor);
        level->hide();
        mute->installEventFilter(this);
        level->installEventFilter(this);
        connect(level, &QSlider::valueChanged, this, [this](int value) {
            setVolume(value);
            settings.setValue("muted", muted);
            settings.setValue("volume", volume);
        });
        connect(level, &QSlider::sliderReleased, this, [this] {
            if (!muted) audio.play(Sound::Gem, volume);
            setFocus();
        });
        connect(mute, &QToolButton::clicked, this, [this] {
            level->setValue(muted ? volume : 0);
            if (!muted) audio.play(Sound::Gem, volume);
            setFocus();
        });
        connect(book, &QToolButton::clicked, this, &Game::openAlbum);
        connect(board, &QToolButton::clicked, this, &Game::leaderboardRequested);
        connect(toggle, &QToolButton::clicked, this, [this] {
            if (running())
                pause();
            else if (winter)
                startOrJump();
            else
                reset();
            setFocus();
        });
        connect(back, &QToolButton::clicked, this, &Game::reset);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &Game::refresh);
        connect(qApp, &QApplication::focusChanged, this, [this](QWidget *old, QWidget *now) {
            if (old == this && course) course->release();
            if ((old == this || isAncestorOf(old)) && now != this && !isAncestorOf(now)) pause();
        });
        connect(qApp, &QGuiApplication::applicationStateChanged, this, [this] { schedule(); });
        layoutCheck.setSingleShot(true);
        connect(&layoutCheck, &QTimer::timeout, this, &Game::schedule);
        timer.setTimerType(Qt::PreciseTimer);
        connect(&timer, &QTimer::timeout, this, &Game::tick);
#if QT_VERSION >= QT_VERSION_CHECK(6, 12, 0)
        const auto *hints = qApp->styleHints()->accessibility();
        reduced = hints->motionPreference() == Qt::MotionPreference::ReducedMotion;
        connect(hints, &QAccessibilityHints::motionPreferenceChanged, this,
                [this](Qt::MotionPreference motion) { setReducedMotion(motion == Qt::MotionPreference::ReducedMotion); });
#else
        reduced = style()->styleHint(QStyle::SH_Widget_Animation_Duration) == 0;
#endif
        refresh();
    }

    QSize Game::sizeHint() const {
        return {600, expanded() ? 420 : 100};
    }
    QRect Game::track() const {
        return expanded() ? rect().adjusted(0, 34, 0, -68) : QRect(0, height() - 94, width(), 94);
    }

    void Game::setConnected(bool connected) {
        asleep = !connected;
        update();
    }
    void Game::setLeaderboardEnabled(bool enabled) {
        ranked = enabled;
        refresh();
    }

    void Game::setReducedMotion(bool value) {
        reduced = value;
        if (reduced) {
            idleTime = greeting = 0;
            if (intro) intro->close();
        }
        schedule();
        update();
    }

    void Game::setVolume(int value) {
        muted = value == 0;
        if (value) volume = value;
        mute->setIcon(symbol(muted ? Icon::Muted : Icon::Speaker));
        mute->setToolTip(muted ? tr("Unmute (M)") : tr("Mute (M)"));
        mute->setAccessibleName(mute->toolTip());
        level->setToolTip(QString::number(value) + "%");
    }

    void Game::record() {
        if (course && course->score > best) {
            best = course->score;
            settings.setValue("best", best);
        }
    }

    void Game::reset() {
        const bool wasExpanded = expanded();
        record();
        course.reset();
        paused = false;
        idleTime = greeting = 0;
        refresh();
        setFocus();
        if (wasExpanded) emit expandedChanged(false);
    }

    void Game::pause() {
        if (!running()) return;
        course->release();
        paused = true;
        refresh();
    }

    void Game::startOrJump() {
        if (covered || (intro && intro->isVisible())) return;
        setFocus();
        if (running()) {
            course->press();
            return;
        }
        const bool wasExpanded = expanded();
        if (!paused) course.emplace(winter, QRandomGenerator::global()->generate());
        paused = false;
        refresh();
        if (expanded() != wasExpanded) emit expandedChanged(expanded());
    }

    void Game::schedule() {
        if (!isVisible()) {
            timer.stop();
            return;
        }
        const QRect field = track();
        const auto shown = visibleRegion().boundingRect().intersected(field);
        const bool active = isActiveWindow() && !window()->isMinimized() &&
                            qApp->applicationState() == Qt::ApplicationActive && !covered && !(intro && intro->isVisible()) &&
                            shown.width() * shown.height() * 2 >= field.width() * field.height();
        if (!active && running()) {
            pause();
            return;
        }
        const int interval = !active ? 0 : running() ? 16 : !course && !reduced ? 33 : 0;
        if (!interval)
            timer.stop();
        else if (!timer.isActive() || timer.interval() != interval) {
            clock.start();
            timer.start(interval);
        }
    }

    void Game::tick() {
        const double dt = clock.restart() / 1000.;
        if (!course) {
            const double previous = idleTime;
            idleTime += std::min(dt, .12);
            greeting = std::max(0., greeting - dt);
            auto dirty = Scene::idleDamage(track(), winter, previous, idleTime);
            // The album button covers the top of the chimney. Leave its rounded corners exposed.
            if (winter && book->isVisible()) dirty -= book->geometry().adjusted(7, 0, -7, 0);
            repaint(dirty);
            return;
        }
        if (running()) {
            const auto count = album.visits.size();
            course->advance(std::min(dt, .06), width() / 2, album);
            if (count != album.visits.size()) {
                QStringList saved;
                for (int id : album.visits) saved.append(QString::number(id));
                settings.setValue("visits", saved);
            }
            for (Sound sound : std::as_const(course->sounds)) {
                if (!muted) audio.play(sound, volume);
                if (!reduced && sound != Sound::Hit && sound != Sound::Jump)
                    course->bursts.append({course->time, course->height + 10, sound != Sound::Gem});
            }
            course->sounds.clear();
            if (course->over) {
                record();
                refresh();
                emit finished(course->score);
                return;
            }
        }
        update();
    }

    void Game::showEvent(QShowEvent *) {
        // Set this after stylesheet polish. The game paints its own page surface.
        setAttribute(Qt::WA_OpaquePaintEvent);
        unwatchAncestors();
        for (auto *w = parentWidget(); w; w = w->parentWidget()) {
            ancestors.append(w);
            w->installEventFilter(this);
        }
        layoutCheck.start();
    }
    void Game::unwatchAncestors() {
        for (const auto &w : std::as_const(ancestors))
            if (w) w->removeEventFilter(this);
        ancestors.clear();
    }
    void Game::hideEvent(QHideEvent *) {
        unwatchAncestors();
        layoutCheck.stop();
        timer.stop();
        pause();
        if (intro) intro->close();
    }
    void Game::resizeEvent(QResizeEvent *) {
        layoutControls();
        if (isVisible()) layoutCheck.start();
    }
    void Game::changeEvent(QEvent *event) {
        QWidget::changeEvent(event);
        if (event->type() == QEvent::ActivationChange) schedule();
        if (event->type() == QEvent::LanguageChange) refresh();
    }

    bool Game::eventFilter(QObject *watched, QEvent *e) {
        if (watched == level || watched == mute) {
            if (e->type() == QEvent::Enter || e->type() == QEvent::FocusIn) {
                level->show();
                level->raise();
            } else if (e->type() == QEvent::Leave || e->type() == QEvent::FocusOut) {
                QTimer::singleShot(0, this, [this] {
                    if (!mute->underMouse() && !level->underMouse() && !mute->hasFocus() && !level->hasFocus()) level->hide();
                });
            }
        } else if (e->type() == QEvent::Move || e->type() == QEvent::Resize) {
            layoutCheck.start();
        } else if (e->type() == QEvent::WindowStateChange) {
            schedule();
        }
        return QWidget::eventFilter(watched, e);
    }

    void Game::enterEvent(QEnterEvent *) {
        hover = true;
        if (!course && !reduced) greeting = 1.35;
        update();
    }
    void Game::leaveEvent(QEvent *) {
        hover = false;
        update();
    }
    void Game::keyPressEvent(QKeyEvent *e) {
        if (e->key() == Qt::Key_Escape && course) {
            if (!e->isAutoRepeat()) {
                if (running())
                    pause();
                else
                    reset();
            }
        } else if (jumpKey(e->key())) {
            if (!e->isAutoRepeat()) startOrJump();
        } else if ((e->key() == Qt::Key_M || e->key() == 0x42c) && !e->modifiers()) {
            if (!e->isAutoRepeat()) mute->click();
        } else
            QWidget::keyPressEvent(e);
    }
    void Game::keyReleaseEvent(QKeyEvent *e) {
        if (course && jumpKey(e->key()) && !e->isAutoRepeat())
            course->release();
        else
            QWidget::keyReleaseEvent(e);
    }
    void Game::mousePressEvent(QMouseEvent *e) {
        if (e->button() == Qt::LeftButton && (expanded() || track().contains(e->position().toPoint()))) startOrJump();
    }
    void Game::mouseReleaseEvent(QMouseEvent *e) {
        if (course && e->button() == Qt::LeftButton) course->release();
    }

    QString Game::action() const {
        return !course ? tr("Play") : paused ? tr("Resume") : course->over ? tr("Play again") : tr("Jump");
    }

    void Game::refresh() {
        setAccessibleName(action() + " · " + (winter ? tr("Skiing") : tr("Crown")));
        setAccessibleDescription(
            winter ? tr("Click or press Space to jump. Hold to flip and release with skis down. Esc pauses.")
                   : tr("Click or press Space to jump. Jump again in the air. Esc pauses."));
        setMinimumHeight(expanded() ? 337 : 100);
        setSizePolicy(QSizePolicy::Expanding, expanded() ? QSizePolicy::Expanding : QSizePolicy::Fixed);
        updateGeometry();
        const auto &c = Colors();
        setStyleSheet(
            QStringLiteral("QToolButton { font-size:12px; color:%1; background:%2; border-radius:6px; padding:2px; }"
                           "QToolButton:hover, QToolButton:focus {background:%3; color:%4;}"
                           "QSlider { background:%3; border-radius:6px; padding:6px; }"
                           "QSlider::groove:horizontal { height:4px; background:%1; }"
                           "QSlider::sub-page:horizontal, QSlider::handle:horizontal {background:%4; width:12px; margin:-4px "
                           "0; border-radius:6px;}")
                .arg(c.onSurfaceVariant.name(), c.surface.name(), c.containerHigh.name(), c.primary.name()));
        book->setIcon(symbol(Icon::Book));
        book->setText(QString("%1 / %2").arg(album.visits.size()).arg(PlaceCount));
        book->setAccessibleName(tr("Travel album"));
        book->setToolTip(book->accessibleName());
        book->setVisible(!running());
        board->setIcon(symbol(Icon::Trophy));
        board->setText(best ? QString::number(best) : tr("Ranking"));
        board->setAccessibleName(tr("Leaderboard"));
        board->setToolTip(board->accessibleName());
        board->setVisible(ranked && !running());
        back->setText(tr("← Start"));
        back->setVisible(expanded());
        toggle->setIcon(symbol(running() ? Icon::Pause : Icon::Replay));
        toggle->setAccessibleName(running() ? tr("Pause") : winter ? action() : tr("Back to start"));
        toggle->setToolTip(toggle->accessibleName());
        toggle->setVisible(course.has_value());
        setVolume(muted ? 0 : volume);
        layoutControls();
        // The new minimum height resizes the slope before its parent moves it up.
        // Measure the visible fraction only after the parent has laid out the page.
        if (running() && expanded()) {
            timer.stop();
            layoutCheck.start();
        } else {
            schedule();
        }
        update();
    }

    void Game::layoutControls() {
        // A resize or language change can move Play entirely outside its previous bounds.
        idleLabel = {};
        // Keep the entire toolbar reachable beside the collapsed navigation rail.
        const bool compact = width() < 340;
        book->setToolButtonStyle(compact ? Qt::ToolButtonIconOnly : Qt::ToolButtonTextBesideIcon);
        board->setToolButtonStyle(compact ? Qt::ToolButtonIconOnly : Qt::ToolButtonTextBesideIcon);
        int right = width();
        for (auto *b : {toggle, mute, book, board}) {
            if (b->isHidden()) continue;
            const int w = b == mute || b == toggle ? 28 : b->sizeHint().width();
            b->setGeometry(right - w, 3, w, 28);
            right -= w + 3;
        }
        back->setGeometry(0, 3, back->sizeHint().width(), 28);
        level->setGeometry(mute->x() - 122, 3, 122, 28);
    }

    QString Game::hint() const {
        if (!course) return {};
        const auto &c = *course;
        if (paused) return tr("Paused");
        if (winter) {
            const int turns = int(c.rotation / (2 * M_PI) + .12);
            if (turns) return tr("Flip ×%1").arg(turns);
            if (c.pending) return tr("Combo · %1 × %2").arg(c.pending).arg(c.streak);
            switch (c.notice) {
                case Notice::Ramp:
                    return tr("Ramp");
                case Notice::Combo:
                    return tr("Combo +%1").arg(c.reward);
                case Notice::Smash:
                    return tr("Smashed +3");
                case Notice::BadLanding:
                    return tr("Land on your skis");
                case Notice::Collision:
                    return tr("Collision");
                case Notice::Protected:
                    return tr("Shield");
                case Notice::LostShield:
                    return tr("Shield broken");
                default:
                    break;
            }
            if (c.time < 2.1) return tr("Jump before the rock");
            if (c.time < 8)
                for (const auto &o : c.items)
                    if (o.kind == Kind::Rail && c.offset(o) > 0 && c.offset(o) < c.speed * 1.35)
                        return c.rail ? tr("Jump to the second cable") : tr("Jump onto the cable");
        } else if (running() && c.time < 15) {
            for (const auto &o : c.items) {
                if (o.x - c.time < -.08 || o.x - c.time > 1.38) continue;
                if (o.kind == Kind::Bat) return tr("Run under the bat");
                if (o.kind == Kind::Wide) return tr("Jump again in the air");
                if (o.kind == Kind::Crate) return tr("Jump over the crate");
                if (o.kind == Kind::Spike) return tr("Click or press Space to jump");
            }
        }
        for (auto v : c.views)
            if (v.seen && std::abs(v.x + 32 - width() / 4) < width() * .09) return localized(v.id).name;
        if (c.boost) return tr("Smash rocks");
        return c.shield ? tr("Shield") : QString{};
    }

    void Game::paintEvent(QPaintEvent *event) {
        QPainter p(this);
        const auto &colors = Colors();
        const auto field = track();
        if (course)
            p.fillRect(rect(), colors.surface);
        else
            p.fillRect(0, 0, width(), field.top(), colors.surface);
        p.save();
        p.translate(field.topLeft());
        if (course) {
            QPainterPath clip;
            clip.addRoundedRect(QRectF(QPointF(), field.size()), expanded() ? 11 : 8, expanded() ? 11 : 8);
            p.setClipPath(clip);
        } else {
            p.setClipRect(QRect(QPoint(), field.size()));
        }
        Scene{winter,   SimpleTheme::instance()->isDark(), reduced, asleep, hover, bool(intro), idleTime,
              greeting, course ? &*course : nullptr}
            .draw(p, field.size(), backdrop);
        p.restore();

        if (!course && !hasFocus() && (ranked || !best) && !idleLabel.isEmpty() &&
            !event->region().intersects(idleLabel))
            return;

        const bool ski = expanded();
        p.setRenderHint(QPainter::Antialiasing);
        QFont f = font();
        f.setPixelSize(12);
        f.setWeight(QFont::DemiBold);
        p.setFont(f);
        if (hasFocus()) {
            p.setPen(QPen(colors.primary, 1.5));
            p.drawRoundedRect(field.adjusted(1, 1, -1, -1), 9, 9);
        }
        const auto fg = ski ? QColor("#fff4fb") : colors.onSurfaceVariant;
        const auto bg = ski ? QColor(34, 26, 50, 222) : colors.surface;
        auto badge = [&](QRect region, const QString &text) {
            if (text.isEmpty() || region.width() < 18) return;
            p.setPen(Qt::NoPen);
            p.setBrush(bg);
            p.drawRoundedRect(region, 6, 6);
            p.setPen(fg);
            p.drawText(region, Qt::AlignCenter, p.fontMetrics().elidedText(text, Qt::ElideRight, region.width() - 10));
        };
        QString score;
        if (course) score = QString::number(course->score);
        if (running())
            score += "   " + QLocale().toString(std::floor(course->speed * 10 / 83) / 10, 'f', 1) + "×";
        else if (!ranked && best && !ski)
            score += (course ? "   " : "") + tr("Best %1").arg(best);
        int left = ski ? 11 : 0;
        int right = ski ? width() - 11 : (!board->isHidden() ? board : !book->isHidden() ? book : mute)->x() - 4;
        const int top = ski ? field.y() + 12 : 2;
        if (!score.isEmpty()) {
            const int w = std::min(right - left, p.fontMetrics().horizontalAdvance(score) + 18);
            badge({left, top, w, 24}, score);
            left += w + 6;
        }
        const QString tip = hint();
        if (ski || (running() && width() > 470)) {
            const int w = std::min(right - left, p.fontMetrics().horizontalAdvance(tip) + 18);
            badge({right - w, top, w, 24}, tip);
        }
        if (ski) {
            const int third = width() / 3;
            const QStringList labels{tr("Distance"), tr("Flips"), tr("Best")};
            const QStringList values{tr("%1 m").arg(int(course->distance / 10)), QString::number(course->flips),
                                     QString::number(std::max(best, course->score))};
            for (int i = 0; i < 3; i++) {
                p.setPen(colors.onSurfaceVariant);
                p.drawText(QRect(third * i, height() - 65, third, 20), Qt::AlignCenter, labels[i]);
                p.setPen(colors.onSurface);
                p.drawText(QRect(third * i, height() - 45, third, 20), Qt::AlignCenter, values[i]);
            }
            p.setPen(colors.onSurfaceVariant);
            p.drawText(QRect(0, height() - 22, width(), 20), Qt::AlignCenter,
                       p.fontMetrics().elidedText(tr("Click or Space to jump   ·   Hold to flip   ·   Esc to pause"),
                                                  Qt::ElideRight, width()));
        }
        if (running()) return;
        f.setPixelSize(13);
        p.setFont(f);
        const auto text = action();
        const int w = p.fontMetrics().horizontalAdvance(text) + 47;
        const QRect label((width() - w) / 2, field.center().y() - (ski ? 17 : 13), w, 34);
        if (!course) idleLabel = label.adjusted(-2, -2, 2, 2);
        if (!event->region().intersects(label.adjusted(-2, -2, 2, 2))) return;
        p.setPen(ski ? QColor("#ffe8f2") : hover || hasFocus() ? colors.primary : colors.outlineVariant);
        p.setBrush(ski ? bg : hover || hasFocus() ? colors.secondaryContainer : colors.container);
        p.drawRoundedRect(label, 8, 8);
        p.setPen(ski ? fg : colors.onSurface);
        p.drawText(label.adjusted(31, 0, -12, 0), Qt::AlignCenter, text);
        p.translate(label.left() + 14, label.center().y());
        p.setBrush(ski ? QColor("#ffb3cc") : colors.primary);
        p.setPen(Qt::NoPen);
        p.drawPolygon(QPolygonF{{0, -6}, {10, 0}, {0, 6}});
    }

    void Game::openAlbum() {
        pause();
        covered = true;
        schedule();
        auto *dialog = new InWindowDialog(this);
        dialog->setMaxWidth(700);
        dialog->setTitle(tr("Travel album"));
        dialog->addParagraph(tr("Discovered %1 of %2").arg(album.visits.size()).arg(PlaceCount));
        dialog->addParagraph(album.visits.isEmpty() ? tr("Start a run. The first place appears after 15–30 seconds.")
                             : album.visits.size() == PlaceCount ? tr("All places discovered! Choose one to open Wikipedia.")
                                                                 : tr("Choose a discovered place to open Wikipedia."));
        auto *scroll = new QScrollArea(dialog);
        scroll->setWidgetResizable(true);
        scroll->setMinimumHeight(std::clamp(window()->height() - 280, 100, 390));
        auto *content = new QWidget;
        auto *grid = new QGridLayout(content);
        grid->setContentsMargins(2, 2, 2, 2);
        const int columns = std::clamp((window()->width() - 100) / 150, 1, 4);
        const int n = int(album.visits.size());
        const int count = std::min(PlaceCount, columns * std::max(3, (n + columns - 1) / columns + 1));
        const auto styleAlbum = [content] {
            const auto &c = Colors();
            const bool dark = SimpleTheme::instance()->isDark();
            content->setStyleSheet(
                QStringLiteral("QToolButton, QLabel {background:%1; border-radius:10px; font-size:12px; color:%2;}"
                               "QToolButton {background:%6;}"
                               "QToolButton:hover, QToolButton:focus {background:%3; color:%4;}"
                               "QLabel {font-size:26px; color:%5;}")
                    .arg(c.container.name(), c.onSurface.name(), dark ? c.secondaryContainer.name() : "#d5a5bb",
                         dark ? c.primary.name() : c.onSurface.name(), c.outlineVariant.name(),
                         dark ? c.container.name() : LightSky));
        };
        connect(SimpleTheme::instance(), &SimpleTheme::changed, content, styleAlbum);
        styleAlbum();
        for (int i = 0; i < count; ++i) {
            if (i >= n) {
                auto *fog = new QLabel("?", content);
                fog->setAlignment(Qt::AlignCenter);
                fog->setFixedHeight(94);
                grid->addWidget(fog, i / columns, i % columns);
                continue;
            }
            const int id = album.visits[n - 1 - i];
            const Place info = localized(id);
            auto *tile = new QToolButton(content);
            tile->setToolButtonStyle(Qt::ToolButtonTextUnderIcon);
            tile->setText(tile->fontMetrics().elidedText(info.name, Qt::ElideRight, 130));
            tile->setAccessibleName(info.name + " · " + info.country);
            tile->setToolTip(tile->accessibleName());
            tile->setIcon(
                QIcon(QPixmap::fromImage(landmark(id).scaled(112, 63, Qt::KeepAspectRatio, Qt::FastTransformation))));
            tile->setIconSize({112, 63});
            tile->setFixedHeight(94);
            tile->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
            connect(tile, &QToolButton::clicked, this, [this, id] { confirmArticle(id); });
            grid->addWidget(tile, i / columns, i % columns);
        }
        scroll->setWidget(content);
        dialog->contentLayout()->addWidget(scroll);
        dialog->addButton(tr("Back to game"), {}, TextButton::Style::Tonal);
        connect(dialog, &InWindowDialog::closed, this, [this] {
            covered = false;
            schedule();
        });
        dialog->open();
    }

    void Game::confirmArticle(int id) {
        if (!album.visits.contains(id)) return;
        const auto info = localized(id);
        if (!info.url.isValid()) return;
        auto *dialog = new InWindowDialog(this);
        dialog->setTitle(tr("Open Wikipedia in your browser?"));
        dialog->addParagraph(info.name + " · " + info.country);
        if (info.englishFallback) dialog->addParagraph(tr("The article will open in English."));
        dialog->addParagraph(info.url.toDisplayString());
        const auto cancel = [self = QPointer<Game>(this)] {
            if (self && self->isVisible()) self->openAlbum();
        };
        dialog->setDismissAction(cancel);
        dialog->setReplacedAction([] {});
        dialog->addButton(tr("Cancel"), cancel);
        dialog->addButton(tr("Open"), [url = info.url] { QDesktopServices::openUrl(url); }, TextButton::Style::Filled);
        dialog->open();
        covered = true;
        schedule();
        connect(dialog, &InWindowDialog::closed, this, [this] {
            covered = false;
            schedule();
        });
    }
}
