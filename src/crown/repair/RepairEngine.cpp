#include "src/crown/repair/RepairEngine.h"

#include <chrono>

#include <QDateTime>
#include <QSet>

namespace Crown::Repair {

    namespace {
        // Thrown inside the engine when the stop signal is seen; run() catches it.
        struct RepairEngineStopped {};

        QMap<QString, qint64> repairEngineMerged(QMap<QString, qint64> base, const QMap<QString, qint64> &over) {
            for (auto it = over.cbegin(); it != over.cend(); ++it) base.insert(it.key(), it.value());
            return base;
        }

        StepResult repairEngineFromRecheck(const QString &step, const RecheckResult &recheck) {
            StepResult result;
            result.step = step;
            result.status = recheck.ok ? Status::Ok : Status::Fail;
            if (!recheck.ok && !recheck.finding.isEmpty()) result.findings << recheck.finding;
            return result;
        }
    } // namespace

    StepResult StepResult::Skipped(const QString &reason, const QString &note) {
        StepResult result;
        result.status = Status::Skipped;
        result.skip = reason;
        result.note = note;
        return result;
    }

    const StepResult *FindResult(const Done &done, const QString &step) {
        for (const auto &result : done) {
            if (result.step == step) return &result;
        }
        return nullptr;
    }

    const QStringList &UnresolvedFindings() {
        static const QStringList findings{QStringLiteral("current_server_down")};
        return findings;
    }

    // ------------------------------------------------------------------------------------------------ StopSignal

    void StopSignal::stop() {
        {
            std::lock_guard lock(m_mutex);
            m_stopped = true;
        }
        m_cv.notify_all();
    }

    bool StopSignal::stopped() const {
        std::lock_guard lock(m_mutex);
        return m_stopped;
    }

    bool StopSignal::sleep(int ms) const {
        std::unique_lock lock(m_mutex);
        m_cv.wait_for(lock, std::chrono::milliseconds(qMax(0, ms)), [this] { return m_stopped; });
        return m_stopped;
    }

    // ------------------------------------------------------------------------------------------------ RepairProgress

    Done RepairProgress::ordered() const {
        Done out;
        for (const auto &step : steps) {
            if (const auto it = results.constFind(step); it != results.cend()) out << *it;
        }
        return out;
    }

    // ------------------------------------------------------------------------------------------------ RepairEngine

    RepairEngine::RepairEngine(RepairChecks &checks, RepairJournal &journal, std::shared_ptr<StopSignal> stop, Now now, Timeout timeoutMs,
                               int fixTimeoutMs)
        : m_checks(checks),
          m_journal(journal),
          m_stop(std::move(stop)),
          m_now(std::move(now)),
          m_timeout(std::move(timeoutMs)),
          m_fixTimeoutMs(fixTimeoutMs) {
        if (!m_stop) m_stop = std::make_shared<StopSignal>();
        if (!m_now) m_now = [] { return QDateTime::currentMSecsSinceEpoch(); };
        if (!m_timeout) m_timeout = &RepairEngine::DefaultTimeoutMs;
    }

    int RepairEngine::DefaultTimeoutMs(const QString &step) {
        // The URL test of every server, and the checks through the VPN, which may first start it.
        if (step == Steps::Servers || step == Steps::SitesVpn) return 150000;
        // The core's own limit of «DNS через VPN» is 150 s; the client may first start the VPN for it.
        if (step == Steps::DnsVpn) return 160000;
        // The core's checks stop at 30 s; the OS checks of the client at 10 s.
        return 40000;
    }

    RepairProgress RepairEngine::run(const QStringList &steps, const std::function<void(const RepairProgress &)> &progress) {
        RepairProgress state;
        state.steps = steps;
        const auto publish = [&] {
            if (progress) progress(state);
        };
        publish();
        Done done;
        // The checks fixed in this run, with the result the fix acted on (a stop that reverses the fix shows it again).
        QMap<QString, StepResult> fixedFrom;
        try {
            for (const auto &step : steps) {
                if (m_stop->stopped()) throw RepairEngineStopped{};
                const qint64 started = m_now();
                state.current = step;
                publish();
                StepResult result = runOne(step, done);
                if (result.status == Status::Fail || result.status == Status::Warn) {
                    result = tryFixes(step, result, done, {}, fixedFrom);
                }
                // A change kept only while this check passes (the VPN raised for it) goes when it does not.
                if (!result.passed() && !m_journal.restoreKeptBy(step).isEmpty()) settle(true);
                // The result stands even when the stop came meanwhile: the stop below undoes its fix and shows it so.
                result.step = step;
                result.startedAtMs = started;
                result.elapsedMs = qMax<qint64>(0, m_now() - started);
                done << result;
                state.results.insert(step, result);
                state.current.clear();
                publish();
            }
        } catch (const RepairEngineStopped &) {
            state.current.clear();
            state.stopped = true;
            for (const auto &step : steps) {
                if (!state.results.contains(step)) {
                    auto skipped = StepResult::Skipped(Skip::Stopped);
                    skipped.step = step;
                    state.results.insert(step, skipped);
                }
            }
            // The stop puts back every change of the run, the kept fixes too.
            QList<RepairJournal::EntryPtr> restored;
            if (!m_journal.applied().isEmpty()) {
                state.undoing = true;
                publish();
                restored = m_journal.restoreAll();
                settle(false);
            }
            // A check whose fix was reversed is no longer fixed: it shows what it found and that the fix was undone. A fix
            // whose restore failed is still in effect (UnrestoredChanges retries it), one whose setting was changed since
            // was superseded, and an update of provider content (the subscription) stays: those stay «исправлено».
            QSet<QString> reversed;
            for (const auto &entry : restored) {
                if (entry->reversed()) reversed.insert(entry->step + QLatin1Char('\n') + entry->kind);
            }
            for (auto it = fixedFrom.cbegin(); it != fixedFrom.cend(); ++it) {
                const auto current = state.results.value(it.key());
                if (current.status != Status::Fixed || !reversed.contains(it.key() + QLatin1Char('\n') + current.fix)) continue;
                StepResult undone = it.value();
                undone.step = it.key();
                undone.fix.clear();
                undone.undoneFix = current.fix;
                undone.fixChange = current.fixChange;
                undone.startedAtMs = current.startedAtMs;
                undone.elapsedMs = current.elapsedMs;
                state.results.insert(it.key(), undone);
            }
            state.undoing = false;
            publish();
            return state;
        }
        // The run ended: what is still in effect stays (the fixes that helped, the VPN kept by «Сайты через VPN»), so a
        // later crash must not put it back. It stays in the journal: only a stop of this run would. A change a rollback
        // could not put back keeps its record, so a restart before the retry still puts it back.
        const auto unrestored = m_journal.unrestored();
        for (const auto &entry : m_journal.applied()) {
            if (!unrestored.contains(entry)) m_journal.keep(entry);
        }
        return state;
    }

    StepResult RepairEngine::runOne(const QString &step, const Done &done) {
        const QDeadlineTimer deadline(m_timeout(step));
        StepResult result = m_checks.run(step, done, deadline);
        if (m_stop->stopped()) throw RepairEngineStopped{};
        // Also a check that answered as its time ran out: what it found then is the timeout's doing.
        if (deadline.hasExpired()) result = StepResult::Skipped(Skip::TimedOut, result.note);
        if (result.status.isEmpty()) result = StepResult::Skipped(Skip::Error, QStringLiteral("no status"));
        result.step = step;
        return result;
    }

    std::optional<QList<std::shared_ptr<RepairFix>>> RepairEngine::candidates(const QString &step, const StepResult &result, const Done &done,
                                                                              const QStringList &tried) {
        const auto offered = m_checks.fixesFor(step, result, done);
        if (m_stop->stopped()) throw RepairEngineStopped{};
        if (!offered) return std::nullopt;
        QList<std::shared_ptr<RepairFix>> out;
        for (const auto &fix : *offered) {
            if (fix != nullptr && !tried.contains(fix->kind())) out << fix;
        }
        return out;
    }

    StepResult RepairEngine::tryFixes(const QString &step, const StepResult &failed, const Done &done, const QStringList &tried,
                                      QMap<QString, StepResult> &fixedFrom) {
        // Fixes put back because they did not help: only reported, the run goes on as before.
        QStringList rolledBack;
        const auto offered = candidates(step, failed, done, tried);
        for (const auto &fix : offered.value_or(QList<std::shared_ptr<RepairFix>>{})) {
            const auto entry = m_journal.record(step, fix);
            // Not on disk, not made: a crash before the rollback would leave the change for good.
            if (entry == nullptr) continue;
            const QDeadlineTimer deadline(m_fixTimeoutMs);
            std::optional<StepResult> recheck;
            QString error;
            if (m_checks.apply(fix, deadline, &error)) {
                if (m_stop->stopped()) throw RepairEngineStopped{};
                if (fix->hasRecheck()) {
                    if (const auto light = m_checks.recheck(fix, deadline)) recheck = repairEngineFromRecheck(step, *light);
                    if (m_stop->stopped()) throw RepairEngineStopped{};
                }
                if (!recheck && !deadline.hasExpired()) {
                    recheck = m_checks.run(step, done, deadline);
                    if (m_stop->stopped()) throw RepairEngineStopped{};
                }
                if (deadline.hasExpired()) recheck.reset();
            } else if (m_stop->stopped()) {
                throw RepairEngineStopped{};
            }
            if (recheck && recheck->passed()) {
                // The change stays either way: its record leaves the file.
                m_journal.keep(entry);
                // Partial progress: the check passes with a warning that further fixes can act on (a subscription update
                // made other servers answer, the selected one still does not). It is not fixed until one of them makes it
                // pass.
                if (recheck->status == Status::Warn) {
                    const QStringList tried2 = QStringList(tried) << fix->kind();
                    StepResult partial = *recheck;
                    partial.step = step;
                    partial.values = repairEngineMerged(failed.values, recheck->values);
                    partial.rolledBack = failed.rolledBack + rolledBack;
                    // The follow-up fixes could not be looked up: the warning stays, it is no fix.
                    const auto more = candidates(step, *recheck, done, tried2);
                    if (!more) return partial;
                    if (!more->isEmpty()) {
                        const StepResult further = tryFixes(step, partial, done, tried2, fixedFrom);
                        if (further.status == Status::Fixed) return further;
                        // A follow-up fix whose change could not be put back says so on the warning; the fixes put back
                        // before and after the warning are all reported.
                        partial.note = further.note.isEmpty() ? partial.note : further.note;
                        partial.rolledBack = further.rolledBack;
                        return partial;
                    }
                    // No follow-up for a warning that says the check's own problem remains: still no fix.
                    for (const auto &finding : recheck->findings) {
                        if (UnresolvedFindings().contains(finding)) return partial;
                    }
                }
                fixedFrom.insert(step, failed);
                StepResult fixed = failed;
                fixed.step = step;
                fixed.status = Status::Fixed;
                fixed.fix = fix->kind();
                fixed.fixChange = fix->change();
                // A full recheck brings the servers as they are now; a light one has none, and the summary found stays.
                if (recheck->servers) fixed.servers = recheck->servers;
                fixed.values = repairEngineMerged(failed.values, recheck->values);
                fixed.rolledBack = failed.rolledBack + rolledBack;
                return fixed;
            }
            // connection-repair "Откат неудачного исправления": the setting goes back before anything else is tried. A
            // restore that fails is tried once more; if the change still cannot be put back, no other fix is tried on top
            // of it, and the result says so (the checks after it measure the state that is in effect).
            if (!m_journal.restore(entry) && !m_journal.restore(entry)) {
                StepResult kept = failed;
                kept.note = QStringLiteral("the %1 change could not be put back").arg(fix->kind());
                kept.rolledBack = failed.rolledBack + rolledBack;
                return kept;
            }
            rolledBack << fix->kind();
            settle(true);
            if (m_stop->stopped()) throw RepairEngineStopped{};
        }
        if (rolledBack.isEmpty()) return failed;
        StepResult out = failed;
        out.rolledBack = failed.rolledBack + rolledBack;
        return out;
    }

    void RepairEngine::settle(bool wait) {
        m_checks.settle(wait, QDeadlineTimer(wait ? m_fixTimeoutMs : 0));
    }

} // namespace Crown::Repair
