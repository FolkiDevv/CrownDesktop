#pragma once

#include <QElapsedTimer>
#include <QMutex>
#include <QSet>
#include <QString>
#include <QWaitCondition>

class QWidget;

// How often Throne's AutoSelectorMonitor reads the auto selector's state from the core (FolkiDevv/Crown#144). Every
// kFastPollMs only while someone looks at the state or it moves fast: a watched window is on screen, a start, a rebuild
// or an action was less than kBusyWindowMs ago, the core has not finished its first probes, or an exhausted pool is in
// its grace. Else every kSlowPollMs: on the desktop Crown mostly sits in the tray.
namespace Crown::AutoSelector {
    constexpr qint64 kFastPollMs = 2000;
    constexpr qint64 kSlowPollMs = 10000;
    constexpr qint64 kBusyWindowMs = 30000;

    // corePhase: the phase of the last sample, "starting" before the first one, empty while no selector runs.
    // exhausting: every member fails and the exhausted-pool grace runs.
    qint64 PollIntervalMs(bool watched, qint64 nowMs, qint64 busyUntilMs, const QString &corePhase, bool exhausting);

    class PollPacer final {
    public:
        // UI thread. A window that shows the state: the main window, the simple window, the status dialog. It counts
        // while it is visible and not minimized; coming back on screen makes the monitor read at once.
        void Watch(QWidget *window);

        // Any thread. A start, a rebuild or an action: read at once, then fast for kBusyWindowMs.
        void Kick();

        // The poll thread, between two reads.
        void Sleep(const QString &corePhase, bool exhausting);

        // Called by the watch on its window's thread.
        void SetOnScreen(const void *window, bool onScreen);

        // Any thread: a watched window is on screen now. The «Авто» state (modes/AutoMode) is polled at this pace too.
        bool OnScreen();

    private:
        QMutex mutex;
        QWaitCondition wake;
        QElapsedTimer clock = [] { QElapsedTimer t; t.start(); return t; }();
        QSet<const void *> onScreen;
        qint64 busyUntilMs = 0;
        bool readNow = false;
    };

    PollPacer *Pacer();
} // namespace Crown::AutoSelector
