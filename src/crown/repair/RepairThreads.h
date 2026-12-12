#pragma once

#include <condition_variable>
#include <functional>
#include <memory>
#include <mutex>
#include <optional>
#include <thread>

#include <QDeadlineTimer>

#include "src/crown/repair/RepairEngine.h"

// How the run of «Починка» (#94), which blocks a worker thread of its own, reaches the main thread (Throne's settings, the
// connection, the URL tests) and work that may take long (a call of the core, an OS check): every wait ends at its
// deadline, at «Остановить», and when Crown quits. Work given up so goes on by itself and its answer is dropped.
namespace Crown::Repair::Threads {

    // Crown quits: from now on nothing more is handed to the main thread (its event loop is ending), and every wait ends.
    void MarkQuitting();
    bool Quitting();

    bool OnMainThread();

    // Queues task on the main thread's event loop.
    void Post(std::function<void()> task);

    namespace detail {
        // How long a wait sleeps before it looks at the stop, the deadline and the quit again.
        constexpr int kSliceMs = 100;

        template <typename T>
        struct Slot {
            std::mutex mutex;
            std::condition_variable cv;
            std::optional<T> value;
            // OnMain: the task began on the main thread, or the waiter gave up before it did.
            bool started = false;
            bool cancelled = false;

            void set(T v) {
                {
                    std::lock_guard lock(mutex);
                    if (value) return;
                    value = std::move(v);
                }
                cv.notify_all();
            }
        };

        // Waits for slot's value until deadline, stop or the quit; nullopt when it did not come.
        template <typename T>
        std::optional<T> Await(const std::shared_ptr<Slot<T>> &slot, const QDeadlineTimer &deadline, const StopSignal *stop) {
            std::unique_lock lock(slot->mutex);
            while (!slot->value) {
                if (deadline.hasExpired() || (stop != nullptr && stop->stopped()) || Quitting()) return std::nullopt;
                const qint64 left = deadline.isForever() ? kSliceMs : qMin<qint64>(kSliceMs, deadline.remainingTime());
                slot->cv.wait_for(lock, std::chrono::milliseconds(qMax<qint64>(1, left)));
            }
            return slot->value;
        }
    } // namespace detail

    // Runs task on the main thread and waits for it; at once when already there. Exactly once or not at all: false only
    // when Crown quits before it began.
    bool OnMain(const std::function<void()> &task);

    // OnMain with a value; nullopt when it did not run.
    template <typename T>
    std::optional<T> OnMain(const std::function<T()> &task) {
        std::optional<T> out;
        if (!OnMain([&out, &task] { out = task(); })) return std::nullopt;
        return out;
    }

    // Starts start on the main thread and waits until it hands its answer to the callback it gets (from any thread), until
    // deadline or stop; nullopt when the answer did not come. A later answer is dropped.
    template <typename T>
    std::optional<T> AwaitMain(std::function<void(std::function<void(T)>)> start, const QDeadlineTimer &deadline, const StopSignal *stop) {
        auto slot = std::make_shared<detail::Slot<T>>();
        Post([slot, start = std::move(start)] { start([slot](T value) { slot->set(std::move(value)); }); });
        return detail::Await(slot, deadline, stop);
    }

    // Runs work on a thread of its own and waits until it ends, until deadline or stop; nullopt when it did not end. work
    // must stay safe to finish later on its own (it holds what it needs by value).
    template <typename T>
    std::optional<T> AwaitWork(std::function<T()> work, const QDeadlineTimer &deadline, const StopSignal *stop) {
        auto slot = std::make_shared<detail::Slot<T>>();
        std::thread([slot, work = std::move(work)] { slot->set(work()); }).detach();
        return detail::Await(slot, deadline, stop);
    }

} // namespace Crown::Repair::Threads
