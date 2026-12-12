#pragma once

#include <functional>
#include <optional>

#include <QString>

namespace Crown::Telemetry {

    // When a Снимок настроек is queued (FolkiDevv/CrownDesktop#104; Crown's SnapshotQueue.kt): the first one at once, a
    // changed one at once, an unchanged one once a day, and again when the clock went back. The hash and the time of the
    // last queued snapshot live in <data directory>/crown/telemetry/snapshot.json, which only the client writes (the
    // core writes no file of telemetry, PR #63). Nothing is remembered while telemetry is off.
    namespace SnapshotQueue {
        inline constexpr qint64 kDayMs = 24LL * 60 * 60 * 1000;

        // The last queued snapshot.
        struct State {
            QString hash;
            // Unix ms of the wall clock.
            qint64 at = 0;
        };

        enum class Outcome {
            // A new snapshot is queued.
            Queued,
            // Same hash, queued less than a day ago.
            Unchanged,
            // Telemetry is off: nothing queued, nothing remembered.
            Off,
            // The core did not take it (no answer, or it refused the event).
            Failed,
        };

        // A snapshot with hash is due at wall time now after stored.
        bool Due(const std::optional<State> &stored, const QString &hash, qint64 now);

        // What the queue does with a built snapshot: record is only called when it is due, and returns whether the core
        // queued it (nullopt: the call failed). *stored follows: the new state after Queued, nullopt after Off.
        Outcome Offer(std::optional<State> *stored, const QString &hash, qint64 now,
                      const std::function<std::optional<bool>()> &record);

        // The state file: "crown/telemetry/snapshot.json" under dataDir.
        QString StatePath(const QString &dataDir);
        // nullopt when absent or unreadable (then the next snapshot is due).
        std::optional<State> Load(const QString &path);
        // Writes state, or removes the file for nullopt; false when the file could not be written.
        bool Save(const QString &path, const std::optional<State> &state);
    } // namespace SnapshotQueue

} // namespace Crown::Telemetry
