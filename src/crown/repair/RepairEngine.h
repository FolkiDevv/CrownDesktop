#pragma once

#include <condition_variable>
#include <functional>
#include <memory>
#include <mutex>
#include <optional>

#include <QDeadlineTimer>
#include <QList>
#include <QMap>
#include <QString>
#include <QStringList>

#include "src/crown/repair/RepairFix.h"
#include "src/crown/repair/RepairJournal.h"

// The run of «Починка» (#94): S/repair/RepairEngine.kt of Crown for Android on the desktop. The steps come from the
// core's plan (CrownRepairPlan) and each one from the core (CrownRepairCheck), which skips a step whose prerequisite
// did not pass and runs its own network checks; the client runs the steps the core hands back and tries the automatic
// fixes, each recorded in the rollback journal before it is made. The engine is synchronous and runs on a worker
// thread, never the UI thread; whatever needs the main thread (settings, the connection, the URL tests) is the
// RepairChecks' business.
//
// Pure: Qt Core only, no Throne type and no proto, so RepairEngineSelftest.cpp covers the order, the fixes with their
// rollback, the VPN kept by «Сайты через VPN» and the stop without the app.
namespace Crown::Repair {

    // The keys of the contract (#84, core/crown/api/crown.proto) the engine itself uses.
    namespace Status {
        inline const QString Ok = QStringLiteral("ok");
        inline const QString Warn = QStringLiteral("warn");
        inline const QString Fail = QStringLiteral("fail");
        inline const QString Skipped = QStringLiteral("skipped");
        inline const QString Fixed = QStringLiteral("fixed");
        // Only in an answer of CrownRepairCheck: the client runs the step.
        inline const QString Client = QStringLiteral("client");
    } // namespace Status

    namespace Skip {
        inline const QString Stopped = QStringLiteral("stopped");
        inline const QString TimedOut = QStringLiteral("timed_out");
        inline const QString Error = QStringLiteral("error");
    } // namespace Skip

    // RepairServers: what «Доступность серверов» found.
    struct ServersFound {
        int total = 0;
        int answering = 0;
        int whitelistTotal = 0;
        int whitelistAnswering = 0;
        // The profile id of the server for the checks through the VPN; 0 for none.
        qint64 chosenId = 0;
        bool currentAnswers = false;
        // Each tested server's delay by profile id; -1 when it did not answer.
        QMap<qint64, int> delays;
    };

    // One step's result: RepairStepResult of the contract, as Kotlin's StepResult.
    struct StepResult {
        QString step;
        QString status;
        QStringList findings;
        QString skip;
        QString fix;
        QString undoneFix;
        std::optional<FixChange> fixChange;
        QStringList rolledBack;
        QMap<QString, qint64> values;
        std::optional<ServersFound> servers;
        // For the report only.
        QString note;
        qint64 startedAtMs = 0;
        qint64 elapsedMs = 0;

        bool passed() const { return status == Status::Ok || status == Status::Warn || status == Status::Fixed; }
        bool has(const QString &finding) const { return findings.contains(finding); }

        static StepResult Skipped(const QString &reason, const QString &note = {});
    };

    // The results so far, in the order the steps ran.
    using Done = QList<StepResult>;

    // The result of step in done; nullptr when it has not run.
    const StepResult *FindResult(const Done &done, const QString &step);

    // «Остановить»: set once, from any thread. Every wait of a run looks at it and ends early.
    class StopSignal {
    public:
        void stop();
        bool stopped() const;
        // Sleeps ms unless the stop comes first; true when stopped.
        bool sleep(int ms) const;

    private:
        mutable std::mutex m_mutex;
        mutable std::condition_variable m_cv;
        bool m_stopped = false;
    };

    // The device side of the run (Kotlin's RepairChecks): DesktopRepairChecks in the app, fakes in the self-test. Every
    // call blocks the engine's thread until it is answered, and comes back soon after the stop signal is set.
    class RepairChecks {
    public:
        virtual ~RepairChecks() = default;

        // Runs step after done; a check over deadline is skipped/timed_out (the engine also makes it so when the answer
        // comes after the deadline). Never throws.
        virtual StepResult run(const QString &step, const Done &done, const QDeadlineTimer &deadline) = 0;

        // The automatic fixes worth trying, in order, for result of step (a failure or a warning). nullopt when they
        // could not be looked up.
        virtual std::optional<QList<std::shared_ptr<RepairFix>>> fixesFor(const QString &step, const StepResult &result, const Done &done) {
            Q_UNUSED(step)
            Q_UNUSED(result)
            Q_UNUSED(done)
            return QList<std::shared_ptr<RepairFix>>{};
        }

        // RepairFix::apply where the fix needs it to run (the main thread), waited for until deadline; false, with why,
        // when it failed or did not end in time.
        virtual bool apply(const std::shared_ptr<RepairFix> &fix, const QDeadlineTimer &deadline, QString *error) = 0;

        // The fix's light recheck (RepairFix::recheck) where it needs to run; nullopt when it has none or it did not end
        // in time (then the step runs again).
        virtual std::optional<RecheckResult> recheck(const std::shared_ptr<RepairFix> &fix, const QDeadlineTimer &deadline) {
            Q_UNUSED(fix)
            Q_UNUSED(deadline)
            return std::nullopt;
        }

        // After values were put back: lets a running VPN take them up; with wait, until it is connected again (at most
        // deadline), else only starts it (the stop).
        virtual void settle(bool wait, const QDeadlineTimer &deadline) {
            Q_UNUSED(wait)
            Q_UNUSED(deadline)
        }
    };

    // Where the run is: every step of the plan with its result once it has one; current is the step in progress.
    struct RepairProgress {
        QStringList steps;
        QMap<QString, StepResult> results;
        QString current;
        // The changes of a stopped run are being put back.
        bool undoing = false;
        // The run was stopped.
        bool stopped = false;

        // The results in the order of the plan.
        Done ordered() const;
    };

    class RepairEngine {
    public:
        using Now = std::function<qint64()>;
        using Timeout = std::function<int(const QString &step)>;

        RepairEngine(RepairChecks &checks, RepairJournal &journal, std::shared_ptr<StopSignal> stop, Now now = {},
                     Timeout timeoutMs = {}, int fixTimeoutMs = kFixTimeoutMs);

        // Runs steps in order; progress gets every change (the engine's thread). A stop ends the run: the step in
        // flight and those after it are skipped/stopped, and every change of the run is put back.
        RepairProgress run(const QStringList &steps, const std::function<void(const RepairProgress &)> &progress);

        // A fix with its VPN restart and its recheck (Kotlin's FIX_TIMEOUT_MS).
        static constexpr int kFixTimeoutMs = 120000;
        // A check of the core or the client; the servers and the checks through the VPN take longest.
        static int DefaultTimeoutMs(const QString &step);

    private:
        StepResult runOne(const QString &step, const Done &done);
        std::optional<QList<std::shared_ptr<RepairFix>>> candidates(const QString &step, const StepResult &result, const Done &done,
                                                                    const QStringList &tried);
        StepResult tryFixes(const QString &step, const StepResult &failed, const Done &done, const QStringList &tried,
                            QMap<QString, StepResult> &fixedFrom);
        void settle(bool wait);

        RepairChecks &m_checks;
        RepairJournal &m_journal;
        std::shared_ptr<StopSignal> m_stop;
        Now m_now;
        Timeout m_timeout;
        int m_fixTimeoutMs;
    };

    // Warnings that say the check's own problem is still there: a fix whose recheck ends with one is partial progress,
    // never «исправлено» (the selected server still does not answer).
    const QStringList &UnresolvedFindings();

} // namespace Crown::Repair
