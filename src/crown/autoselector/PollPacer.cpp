#include "src/crown/autoselector/PollPacer.h"

#include <QDeadlineTimer>
#include <QEvent>
#include <QMetaObject>
#include <QPointer>
#include <QWidget>

#include "include/global/Logger.hpp"

namespace Crown::AutoSelector {
    qint64 PollIntervalMs(bool watched, qint64 nowMs, qint64 busyUntilMs, const QString &corePhase, bool exhausting)
    {
        // Busy first: a start kicks before the monitor has its phase.
        if (nowMs < busyUntilMs) return kFastPollMs;
        if (corePhase.isEmpty()) return kSlowPollMs;
        if (watched || exhausting) return kFastPollMs;
        if (corePhase == QLatin1String("starting") || corePhase == QLatin1String("probing")) return kFastPollMs;
        return kSlowPollMs;
    }

    namespace {
        // A child of the window it watches, so it lives on its thread and goes away with it.
        class WindowWatch final : public QObject {
        public:
            explicit WindowWatch(QWidget *window) : QObject(window), window(window)
            {
                window->installEventFilter(this);
                report();
            }

            ~WindowWatch() override { Pacer()->SetOnScreen(this, false); }

        protected:
            bool eventFilter(QObject *object, QEvent *event) override
            {
                switch (event->type()) {
                    case QEvent::Show:
                    case QEvent::Hide:
                    case QEvent::WindowStateChange:
                        // Read once the event is through: visibility and state are not settled while it is delivered.
                        QMetaObject::invokeMethod(this, [this] { report(); }, Qt::QueuedConnection);
                        break;
                    default:
                        break;
                }
                return QObject::eventFilter(object, event);
            }

        private:
            void report() { Pacer()->SetOnScreen(this, window && window->isVisible() && !window->isMinimized()); }

            QPointer<QWidget> window;
        };
    } // namespace

    PollPacer *Pacer()
    {
        // Never freed: the poll thread never ends and may still wait on it while statics are torn down at exit.
        static auto *const pacer = new PollPacer;
        return pacer;
    }

    void PollPacer::Watch(QWidget *window)
    {
        if (window != nullptr) new WindowWatch(window);
    }

    bool PollPacer::OnScreen()
    {
        QMutexLocker lock(&mutex);
        return !onScreen.isEmpty();
    }

    void PollPacer::SetOnScreen(const void *window, bool shown)
    {
        QMutexLocker lock(&mutex);
        const bool wasWatched = !onScreen.isEmpty();
        if (shown) onScreen.insert(window);
        else onScreen.remove(window);
        if (!wasWatched && !onScreen.isEmpty()) {
            readNow = true;
            wake.wakeAll();
        }
    }

    void PollPacer::Kick()
    {
        QMutexLocker lock(&mutex);
        busyUntilMs = clock.elapsed() + kBusyWindowMs;
        readNow = true;
        wake.wakeAll();
    }

    void PollPacer::Sleep(const QString &corePhase, bool exhausting)
    {
        qint64 waited = 0;
        qint64 step = 0;
        bool watched = false;
        {
            QMutexLocker lock(&mutex);
            const qint64 since = clock.elapsed();
            while (!readNow) {
                watched = !onScreen.isEmpty();
                step = PollIntervalMs(watched, clock.elapsed(), busyUntilMs, corePhase, exhausting);
                const qint64 left = since + step - clock.elapsed();
                if (left <= 0) break;
                // Woken early by a kick or a window coming on screen; the loop then decides again.
                wake.wait(&mutex, QDeadlineTimer(left));
            }
            readNow = false;
            waited = clock.elapsed() - since;
        }
        if (!corePhase.isEmpty() && Logging::IsEnabled(Logging::Level::Debug)) {
            LOG_DEBUG(QStringLiteral("[Auto selector] reading the state after %1 ms (step %2 ms, window on screen: %3)")
                          .arg(waited)
                          .arg(step)
                          .arg(watched ? QStringLiteral("yes") : QStringLiteral("no")));
        }
    }
} // namespace Crown::AutoSelector
