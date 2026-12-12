#include "src/crown/repair/RepairThreads.h"

#include <atomic>

#include <QCoreApplication>
#include <QThread>

namespace Crown::Repair::Threads {

    namespace {
        std::atomic<bool> g_quitting{false};
    }

    void MarkQuitting() {
        g_quitting = true;
    }

    bool Quitting() {
        return g_quitting.load() || QCoreApplication::closingDown() || QCoreApplication::instance() == nullptr;
    }

    bool OnMainThread() {
        const auto *app = QCoreApplication::instance();
        return app != nullptr && QThread::currentThread() == app->thread();
    }

    void Post(std::function<void()> task) {
        auto *app = QCoreApplication::instance();
        if (app == nullptr) return;
        QMetaObject::invokeMethod(app, std::move(task), Qt::QueuedConnection);
    }

    bool OnMain(const std::function<void()> &task) {
        if (OnMainThread()) {
            task();
            return true;
        }
        if (Quitting()) return false;
        auto slot = std::make_shared<detail::Slot<bool>>();
        Post([slot, task] {
            {
                std::lock_guard lock(slot->mutex);
                if (slot->cancelled) return;
                // Crown began quitting after it was posted: refused here too, before the waiter wakes to see it.
                if (Quitting()) {
                    slot->cancelled = true;
                    slot->cv.notify_all();
                    return;
                }
                slot->started = true;
            }
            task();
            slot->set(true);
        });
        std::unique_lock lock(slot->mutex);
        while (!slot->value) {
            if (slot->cancelled) return false;
            // Given up only before it began: a task under way on the main thread is always waited for.
            if (!slot->started && Quitting()) {
                slot->cancelled = true;
                return false;
            }
            slot->cv.wait_for(lock, std::chrono::milliseconds(detail::kSliceMs));
        }
        return true;
    }

} // namespace Crown::Repair::Threads
