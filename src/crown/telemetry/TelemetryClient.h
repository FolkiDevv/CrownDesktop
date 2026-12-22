#pragma once

#include <atomic>
#include <mutex>

#include <QByteArray>
#include <QObject>
#include <QPointer>
#include <QSet>
#include <QString>
#include <QStringList>

class QThreadPool;
class QTimer;

namespace Crown::Telemetry {
    // The client's side of telemetry (#103): the core keeps the queue in memory and writes no file of it (PR #63), so
    // this class
    // - gives every new core process its stored state (CrownTelemetryRestoreState) and then the device
    //   (CrownTelemetrySetDevice: every subscription with its effective HWID, the versions, the model);
    // - stores each new revision of the state (a long poll of CrownTelemetryExportState) in
    //   <data>/crown/telemetry/state.bin, written whole or not at all;
    // - sends the device again after every write of the groups, and the causes to send: the window shown
    //   ("foreground"), an own subscription appeared ("subscription"), the exit ("exit", waited for up to 5 s).
    // The logic of telemetry is the core's (core/crown/telemetry). The object lives on the main thread; the RPC calls run
    // on worker threads.
    class TelemetryClient : public QObject {
        Q_OBJECT

    public:
        // Path of the state file under the data directory (the working directory).
        static constexpr auto StatePath = "crown/telemetry/state.bin";

        static TelemetryClient *instance();

        // Once, from Crown::Ui::Install on the main thread: follows the core, the groups and the exit; window is the
        // simple window, whose showing is the "foreground" cause.
        void install(QObject *window);

        // Exports the state and writes the file now (ExportState without a wait). Any thread but the main one: it
        // blocks on the core. False when the state of the running core was not restored yet (nothing may be written
        // then), the core did not answer or the file was not written. A remote change the core has claimed is saved
        // so before it is applied (#105).
        bool SaveNow();

        // Any thread, blocks up to 10 s: the core's device lists the own subscription url before an event of it is
        // recorded. The first own subscription turns telemetry on only through SetDevice; its first update ends before
        // the delayed SetDevice of the group write, and an event recorded while telemetry is off is dropped.
        void EnsureOwnKnown(const QString &url);

        // The running core process got its stored state and the device: the other telemetry calls may start.
        [[nodiscard]] bool isRestored() const;

        // Main thread only. Reuse the core's ownership check for the sidebar.
        bool isOwnSubscription(const QString &url) const { return m_displayOwnUrls.contains(url); }

    signals:
        // Main thread. False immediately while the core or device identity is changing.
        void deviceEnabledChanged(bool enabled);
        void ownSubscriptionsChanged();

        // Main thread: after the stored state and the device went to a new core process. Not for a core without
        // telemetry (a build before #96). A new core connection (CoreSupervisor::rpcConnected) makes it stale.
        void restored();

    protected:
        bool eventFilter(QObject *watched, QEvent *event) override;

    private:
        explicit TelemetryClient(QObject *parent = nullptr);

        // Main thread.
        void onCoreConnected();
        void onCoreStateChanged(int state);
        void scheduleDevice();
        void invalidateDevice();
        void onExit();
        void trigger(const QString &reason);
        // Worker threads: CrownTelemetryTrigger for the core of gen; false when it did not take the cause.
        bool sendCause(quint64 gen, const QString &reason);

        // Worker threads.
        void restore(quint64 gen);
        QList<bool> lookupOwn(quint64 gen, const QStringList &urls, bool *ok, bool allowRetry = true);
        void refreshDisplayOnly(quint64 gen, bool allowRetry = true);
        void sendDevice(quint64 gen);
        void exportLoop(quint64 gen);
        // A fresh CrownTelemetryExportState written under m_fileMu: whichever path writes last writes the latest state.
        bool saveLatest(quint64 gen, qint64 *revision, QString *error);
        // False when the file exists but cannot be read: then nothing is restored and nothing written over it.
        [[nodiscard]] bool readState(QByteArray *state) const;
        [[nodiscard]] bool current(quint64 gen) const;

        QSet<QString> m_displayOwnUrls;
        QString m_path;
        QPointer<QObject> m_window;
        QThreadPool *m_serial = nullptr;
        QTimer *m_deviceTimer = nullptr;
        // Bumped whenever the core connection changes: a call of an older generation must never write the file.
        std::atomic<quint64> m_gen{0};
        std::atomic<quint64> m_deviceRevision{0};
        // The generation whose RestoreState has answered (and whose SetDevice went out).
        std::atomic<quint64> m_restoredGen{0};
        // The generation whose core answered CrownTelemetryTrigger with "not ready".
        std::atomic<quint64> m_causesOffGen{0};
        std::mutex m_fileMu;
        // Serial pool only. A newer lookup supersedes a pending display retry.
        quint64 m_lookupSerial = 0;
        // The serial pool only: the URLs of the own subscriptions the last SetDevice saw (of any core process).
        QSet<QString> m_ownUrls;
        bool m_ownKnown = false;
        bool m_installed = false;
    };
} // namespace Crown::Telemetry
