#pragma once

#include "Audio.h"
#include "Scene.h"

#include <QElapsedTimer>
#include <QPointer>
#include <QSettings>
#include <QTimer>
#include <QWidget>

class QSlider;
class QToolButton;

namespace Crown::Ui::Runner {

    class Game final : public QWidget {
        Q_OBJECT
    public:
        explicit Game(QWidget *parent = nullptr, QDate launchDate = QDate::currentDate());
        void setConnected(bool connected);
        void setLeaderboardEnabled(bool enabled);
        void setReducedMotion(bool reduced);
        void showIntro(QWidget *connectButton);
        void pause();
        bool expanded() const { return winter && course.has_value(); }
        int localBest() const { return best; }
        QSize sizeHint() const override;

    signals:
        void finished(int score);
        void leaderboardRequested();
        void expandedChanged(bool expanded);

    protected:
        void paintEvent(QPaintEvent *) override;
        void resizeEvent(QResizeEvent *) override;
        void showEvent(QShowEvent *) override;
        void hideEvent(QHideEvent *) override;
        void changeEvent(QEvent *) override;
        bool eventFilter(QObject *, QEvent *) override;
        void enterEvent(QEnterEvent *) override;
        void leaveEvent(QEvent *) override;
        void keyPressEvent(QKeyEvent *) override;
        void keyReleaseEvent(QKeyEvent *) override;
        void mousePressEvent(QMouseEvent *) override;
        void mouseReleaseEvent(QMouseEvent *) override;

    private:
        bool running() const { return course && !paused && !course->over; }
        QRect track() const;
        void startOrJump();
        void reset();
        void record();
        void unwatchAncestors();
        void schedule();
        void tick();
        void refresh();
        void layoutControls();
        void setVolume(int level);
        void openAlbum();
        void confirmArticle(int id);
        QString hint() const;
        QString action() const;

        const QDate launchDate;
        const bool winter;
        bool paused = false, reduced = false, asleep = true, hover = false, ranked = false;
        bool muted = false, covered = false;
        int volume = 40, best = 0;
        double idleTime = 0, greeting = 0;
        IdleBackdrop backdrop;
        QRect idleLabel;
        QSettings settings;
        Album album;
        std::optional<Course> course;
        Audio audio;
        QTimer timer, layoutCheck;
        QElapsedTimer clock;
        QList<QPointer<QWidget>> ancestors;
        QPointer<QWidget> intro;
        QToolButton *book, *board, *mute, *toggle, *back;
        QSlider *level;
    };
}
