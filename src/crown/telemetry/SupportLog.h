#pragma once

#include <functional>

#include <QObject>
#include <QString>

#include <string>

namespace Crown::Telemetry {

    // «Отправить журнал в поддержку» (FolkiDevv/CrownDesktop#106; SupportLog.kt of FolkiDevv/Crown, telemetry D4): the
    // client collects its log and the core's (both are in Throne's log files: the core's output goes there as user log
    // lines) and gives the bytes to CrownTelemetrySendLog, which cleans them, packs the Пакет журнала and sends it
    // (#98, #100). The client only collects, waits and shows the answer.
    //
    // One send at a time per process: a press while one is under way starts nothing. The work runs off the main
    // thread; the answer comes back on it.
    class SupportLog : public QObject {
        Q_OBJECT

    public:
        // What the user is told.
        enum class Outcome {
            Sent,         // the backend took it: number() is the number to give support
            Later,        // queued: «Отправим, когда появится связь»
            Refused,      // the backend refused it: «Сервер не принял журнал»
            Failed,       // no log to send, or the core did not answer: «Не удалось собрать журнал»
            Unavailable,  // no own subscription, no cleaning in the core or telemetry not built in
        };

        struct Result {
            Outcome outcome = Outcome::Failed;
            QString number;
            // Why, for the client's log only (never shown: it may hold the core's error text).
            QString detail;
            // What was sent: "button" (the log of «Настройки») or "repair" (the report of «Починка», #109); each screen
            // shows the answer to its own send only.
            QString reason;
        };

        // How long the button waits for the backend's answer (WAIT_MS of SupportLog.kt): /v1/sync, packets of events
        // and the 60 s of the bundle itself.
        static constexpr int WaitMs = 100000;

        // The log taken for support: its newest part (logs.RawLogMax of the core, which cuts it further to 2 MiB packed).
        static constexpr qint64 SendBytes = 3 * 1024 * 1024;

        static SupportLog *instance();

        // The log of this session and the ones before it still on disk (rotated files, the log of a crashed session),
        // oldest first, each file under a header with its name, at most maxBytes: the newest part. Falls back to the
        // lines kept in memory when there is no log file. Empty when there is nothing at all. Any thread.
        static QByteArray Collect(qint64 maxBytes = SendBytes);

        // Every profile as sing-box JSON for TelemetrySendLogRequest.profiles: the core cleans the log of their servers,
        // ports, secrets and names (#100). Any thread.
        static std::string Profiles();

        // Sends a collected log for reason ("button", "remote", …) and waits up to WaitMs; remoteChangeId only for
        // "remote" (the action send_log of a remote change, #105). Blocking: never on the main thread.
        static Result SendBlocking(const QString &reason, const QString &remoteChangeId = {});
        // Sends the archive of «Починка» (CrownRepairExport, #93) for the reason "repair" and waits up to WaitMs: it holds
        // the report, the config and the log, so nothing is collected here (#109). Blocking: never on the main thread.
        static Result SendRepairBlocking(const QByteArray &archive);

        // Starts a send of the button in the background. False when one is already under way (nothing started).
        bool start();
        // Starts a send of a «Починка» archive in the background, as start().
        bool startRepair(const QByteArray &archive);
        bool busy() const { return m_busy; }

        // The last number the backend gave, kept so the user can read it again; empty when none.
        static QString LastNumber();
        static qint64 LastNumberTime();
        // Telemetry ended: the number belonged to that provider.
        static void ForgetLastNumber();

    signals:
        void busyChanged(bool busy);
        void finished(const Crown::Telemetry::SupportLog::Result &result);

    private:
        explicit SupportLog(QObject *parent = nullptr);
        bool run(const QString &reason, std::function<Result()> send);
        void finish(const Result &result);

        bool m_busy = false;
    };

} // namespace Crown::Telemetry

Q_DECLARE_METATYPE(Crown::Telemetry::SupportLog::Result)
