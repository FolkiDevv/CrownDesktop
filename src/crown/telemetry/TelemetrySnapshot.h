#pragma once

#include <QObject>
#include <QString>
#include <QTimer>

namespace Crown::Telemetry {

    // The Снимок настроек on the desktop (FolkiDevv/CrownDesktop#104; Crown's TelemetrySnapshot.kt): gathers Throne's
    // and Crown's settings, the own groups, the routing profile in effect and the selected server, builds the snapshot
    // (SettingsSnapshot) and queues it in the core (CrownTelemetryRecord) when it changed or a day passed
    // (SnapshotQueue). Only while telemetry is on (CrownTelemetryStatus): before that nothing is read or remembered.
    //
    // It checks soon after the start, then every hour while telemetry is on (the daily snapshot) and every few minutes
    // while it is off or the core does not answer (the first snapshot after it goes on), and a few seconds after a change
    // of the settings, crown.json, the groups or the routing profiles (a change goes at once).
    class TelemetrySnapshot : public QObject {
        Q_OBJECT

    public:
        // Main thread, once the engine and the database are up (Crown::Ui::Install).
        static void Install();
        static TelemetrySnapshot *instance();

        // Starts a check unless one runs; reason goes to the log only.
        void check(const QString &reason);

    private:
        explicit TelemetrySnapshot(QObject *parent = nullptr);
        void checkSoon(const QString &reason);

        QTimer m_soon;
        QTimer m_hourly;
        QString m_soonReason;
        // <data dir>/crown/telemetry/snapshot.json, fixed at Install: the current directory is the data dir then (Bootstrap).
        QString m_statePath;
        bool m_running = false;
        bool m_again = false;
        // The last SnapshotQueue::Outcome, -1 before the first check.
        int m_lastOutcome = -1;
    };

} // namespace Crown::Telemetry
