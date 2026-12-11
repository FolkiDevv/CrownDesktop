#include "src/crown/repair/RepairRunner.h"

#include <algorithm>
#include <chrono>
#include <thread>

#include <QCoreApplication>
#include <QDateTime>

#include "include/api/RPC.h"
#include "include/crown/api/CrownApi.h"
#include "include/engine/EngineHost.h"
#include "include/engine/app/ExitController.h"
#include "include/global/Logger.hpp"
#include "src/crown/repair/ClientRepairFixes.h"
#include "src/crown/repair/DesktopRepairChecks.h"
#include "src/crown/repair/RepairJournal.h"
#include "src/crown/repair/RepairRunRecord.h"
#include "src/crown/repair/RepairThreads.h"
#include "src/crown/servers/WhitelistKeywords.h"
#include "src/crown/ui/repair/RepairPage.h"

namespace Crown::Repair {

    namespace {
        // CrownRepairPlan, CrownGetCheckConfig and CrownRepairVerdict answer at once; a core that does not is not waited for
        // long.
        constexpr int kQuickCallMs = 15000;

        void repairRunnerLog(const QString &line) {
            LOG_INFO(QStringLiteral("crown repair: ") + line);
        }

        QString repairRunnerName(const RepairJournal::EntryPtr &entry) {
            return entry->kind.isEmpty() ? QStringLiteral("the VPN started for the checks") : entry->kind;
        }

        // Every compare and set of a rollback runs on the main thread, where Throne's settings are written: nothing can
        // come between the check and the write.
        void repairRunnerAtomically(const std::function<void()> &block) {
            if (Threads::OnMain(block)) return;
            // Crown quits before the main thread could take it: nothing is put back now, the journal file keeps the change
            // for the next start (RecoverInterrupted). This thread ends with the process.
            for (;;) std::this_thread::sleep_for(std::chrono::hours(1));
        }

        void repairRunnerRestoreFailed(const RepairJournal::EntryPtr &entry, const QString &error) {
            LOG_WARN(QStringLiteral("crown repair: could not put back %1: %2").arg(repairRunnerName(entry), error));
        }

        void repairRunnerSuperseded(const RepairJournal::EntryPtr &entry) {
            repairRunnerLog(QStringLiteral("%1 was changed since; the newer value is kept, not put back").arg(repairRunnerName(entry)));
        }

        // The changes of every run that could not be put back, process-wide: the chain rule of a setting holds across runs.
        UnrestoredChanges &repairRunnerCarry() {
            static UnrestoredChanges carry(repairRunnerAtomically, repairRunnerRestoreFailed, repairRunnerSuperseded);
            return carry;
        }

        QString repairRunnerSummary(const RepairProgress &progress) {
            QStringList parts;
            for (const auto &step : progress.steps) {
                const auto it = progress.results.constFind(step);
                if (it == progress.results.cend()) {
                    parts << step + QStringLiteral(" -");
                    continue;
                }
                QString part = step + QLatin1Char(' ') + it->status;
                if (!it->skip.isEmpty()) part += QStringLiteral("(%1)").arg(it->skip);
                if (!it->fix.isEmpty()) part += QStringLiteral("(%1)").arg(it->fix);
                parts << part;
            }
            return parts.join(QStringLiteral(", "));
        }

        // When the core gives no verdict: the screen still ends, with «Причину определить не удалось».
        crown::RepairVerdict repairRunnerFallbackVerdict(const Done &results) {
            crown::RepairVerdict verdict;
            verdict.kind = std::string("unknown");
            verdict.nothing_found = false;
            for (const auto &r : results) {
                if (r.status == Status::Skipped) verdict.not_checked.push_back(r.step.toStdString());
            }
            return verdict;
        }

        // A run stopped before it read anything: every step «не проверено: остановлено».
        RepairProgress repairRunnerStoppedAtOnce() {
            RepairProgress progress;
            progress.steps = RepairScreenModel::StepOrder();
            progress.stopped = true;
            for (const auto &step : progress.steps) {
                auto skipped = StepResult::Skipped(Skip::Stopped);
                skipped.step = step;
                progress.results.insert(step, skipped);
            }
            return progress;
        }

        std::vector<crown::RepairStepResult> repairRunnerProto(const Done &results) {
            std::vector<crown::RepairStepResult> out;
            for (const auto &r : results) out.push_back(ToProto(r));
            return out;
        }
    } // namespace

    RepairScreenModel ScreenModel(const RepairProgress &progress, bool running, const std::optional<crown::RepairVerdict> &verdict) {
        RepairScreenModel model;
        for (const auto &step : progress.steps) {
            StepRow row;
            row.step = step;
            if (const auto it = progress.results.constFind(step); it != progress.results.cend()) {
                row.status = it->status;
                row.findings = it->findings;
                row.skip = it->skip;
                row.fix = it->fix;
                row.undoneFix = it->undoneFix;
                row.values = it->values;
                if (it->servers) {
                    row.servers = ServersSummary{.total = it->servers->total,
                                                 .answering = it->servers->answering,
                                                 .whitelistTotal = it->servers->whitelistTotal,
                                                 .whitelistAnswering = it->servers->whitelistAnswering,
                                                 .chosen = it->servers->chosenId > 0,
                                                 .currentAnswers = it->servers->currentAnswers};
                }
            }
            model.steps << row;
        }
        model.current = progress.current;
        model.running = running;
        model.undoing = progress.undoing;
        model.stopped = progress.stopped && !running;
        if (verdict) {
            Verdict v;
            v.kind = QString::fromStdString(verdict->kind.value_or(std::string()));
            v.cause = QString::fromStdString(verdict->cause.value_or(std::string()));
            for (const auto &fix : verdict->fixes) {
                v.fixes << qMakePair(QString::fromStdString(fix.step.value_or(std::string())), QString::fromStdString(fix.fix.value_or(std::string())));
            }
            v.nothingFound = verdict->nothing_found.value_or(false);
            v.notChecked = !verdict->not_checked.empty();
            model.verdict = v;
        }
        return model;
    }

    namespace {
        QPointer<RepairRunner> &repairRunnerInstance() {
            static QPointer<RepairRunner> instance;
            return instance;
        }
    } // namespace

    RepairRunner *RepairRunner::Attach(Ui::RepairPage *page) {
        auto *runner = new RepairRunner(page);
        repairRunnerInstance() = runner;
        return runner;
    }

    RepairRunner *RepairRunner::Instance() {
        return repairRunnerInstance();
    }

    RepairRunner::RepairRunner(Ui::RepairPage *page) : QObject(page), m_page(page), m_model(RepairScreenModel::Initial()) {
        connect(page, &Ui::RepairPage::startRequested, this, &RepairRunner::start);
        connect(page, &Ui::RepairPage::stopRequested, this, &RepairRunner::stop);
        connect(this, &RepairRunner::modelChanged, page, &Ui::RepairPage::setModel);
        // Crown quits: the run stops and leaves what it changed to the journal file (put back at the next start). From the
        // start of the shutdown on, which stops saving the settings: a rollback then would put a value back in memory only
        // and drop its record. aboutToQuit stays for a quit without that shutdown.
        const auto quitting = [this] {
            Threads::MarkQuitting();
            // Nothing waiting starts any more.
            m_remotePending = false;
            m_userPending = false;
            if (m_stop) m_stop->stop();
        };
        if (auto *host = Engine::host(); host != nullptr && host->exitController() != nullptr) {
            connect(host->exitController(), &Engine::ExitController::shutdownStarted, this, quitting);
        }
        connect(qApp, &QCoreApplication::aboutToQuit, this, quitting);
    }

    void RepairRunner::start() {
        if (m_running && m_trigger == QLatin1String(kRunTriggerRemote)) {
            // The remote run is not shown: the user's starts after it, and the screen shows it starting meanwhile.
            if (m_userPending || Threads::Quitting()) return;
            repairRunnerLog(QStringLiteral("run asked for; it starts after the remote run in progress"));
            m_userPending = true;
            m_model = RepairScreenModel::Initial();
            m_model.running = true;
            publish();
            return;
        }
        begin(QString::fromLatin1(kRunTriggerUser));
    }

    void RepairRunner::startRemote() {
        if (Threads::Quitting()) return;
        if (m_running) {
            // After the run that goes now (APPEND_OR_REPLACE of RemoteRepair.kt): a second change's run is not lost.
            repairRunnerLog(QStringLiteral("remote run asked for; it starts after the run in progress"));
            m_remotePending = true;
            return;
        }
        begin(QString::fromLatin1(kRunTriggerRemote));
    }

    void RepairRunner::begin(const QString &trigger) {
        if (m_running || Threads::Quitting()) return;
        m_running = true;
        m_trigger = trigger;
        const bool remote = trigger == QLatin1String(kRunTriggerRemote);
        const quint64 run = ++m_run;
        m_stop = std::make_shared<StopSignal>();
        // A remote run stays off the screen: the user's last run, its verdict and its report stay as they are.
        if (!remote) {
            m_results.clear();
            m_verdict.reset();
            m_endedAtMs = 0;
            m_model = RepairScreenModel::Initial();
            m_model.running = true;
            publish();
        }
        repairRunnerLog(QStringLiteral("started (%1)").arg(trigger));
        // Only the user's run may start the VPN for the checks through it: starting it can ask for the TUN service.
        const bool mayStartVpn = !remote;
        // A change an earlier run could not put back is tried again before this run reads any setting.
        const auto stop = m_stop;
        QPointer<RepairRunner> self(this);
        repairRunnerCarry().retry([self, run, stop, mayStartVpn] {
            if (self != nullptr) self->launch(run, stop, mayStartVpn);
        });
    }

    void RepairRunner::stop() {
        if (m_userPending) {
            // The user's run that waits for the remote one: it does not start, and the screen ends as stopped.
            m_userPending = false;
            repairRunnerLog(QStringLiteral("the run waiting for the remote run was stopped by the user"));
            const auto progress = repairRunnerStoppedAtOnce();
            m_results = progress.ordered();
            m_verdict.reset();
            m_endedAtMs = QDateTime::currentMSecsSinceEpoch();
            m_model = ScreenModel(progress, false, std::nullopt);
            publish();
            return;
        }
        // The screen stops only what it shows: never the remote run.
        if (!m_running || m_trigger == QLatin1String(kRunTriggerRemote) || m_stop == nullptr || m_stop->stopped()) return;
        repairRunnerLog(QStringLiteral("stopped by the user"));
        m_stop->stop();
    }

    void RepairRunner::launch(quint64 run, const std::shared_ptr<StopSignal> &stop, bool mayStartVpn) {
        if (repairRunnerCarry().pending()) LOG_WARN(QStringLiteral("crown repair: a change of an earlier run is still not put back"));
        // Stopped while it waited for the retry: it ends at once, as stopped, and reads nothing.
        if (stop->stopped()) {
            onFinished(run, repairRunnerStoppedAtOnce(), std::nullopt);
            return;
        }
        const auto fixes = ClientRepairFixes::create();
        const auto bundledKeywords = Servers::WhitelistKeywords::Keywords();
        QPointer<RepairRunner> self(this);
        std::thread([self, run, stop, fixes, bundledKeywords, mayStartVpn] {
            const QDeadlineTimer quick(kQuickCallMs);
            // The plan: the steps in order. Without it, the contract's order; each step then asks the core and is not
            // checked if the core cannot answer.
            QStringList steps;
            struct Plan {
                bool ok = false;
                QString error;
                crown::RepairPlanResponse reply;
            };
            const auto plan = Threads::AwaitWork<Plan>(
                [] {
                    Plan p;
                    p.reply = Crown::API::RepairPlan(::API::defaultClient, &p.ok, &p.error);
                    return p;
                },
                quick, stop.get());
            if (plan && plan->ok) {
                for (const auto &step : plan->reply.steps) steps << QString::fromStdString(step.step.value_or(std::string()));
            } else {
                // A stop while the plan was asked for is no fault of the core.
                if (!stop->stopped()) {
                    LOG_WARN(QStringLiteral("crown repair: no plan from the core (%1); the contract's order")
                                 .arg(plan ? plan->error : QStringLiteral("no answer")));
                }
                steps = RepairScreenModel::StepOrder();
            }
            // The keywords of the servers for whitelists, as the core has them in its check configuration.
            QStringList keywords;
            struct Config {
                bool ok = false;
                crown::GetCheckConfigResponse reply;
            };
            const auto config = Threads::AwaitWork<Config>(
                [] {
                    Config c;
                    c.reply = Crown::API::GetCheckConfig(::API::defaultClient, &c.ok);
                    return c;
                },
                quick, stop.get());
            if (config && config->ok) {
                for (const auto &k : config->reply.wl_keywords) keywords << QString::fromStdString(k);
            }
            if (keywords.isEmpty()) keywords = bundledKeywords;

            RepairJournal journal(repairRunnerRestoreFailed, repairRunnerSuperseded, repairRunnerAtomically, ClientRepairFixes::File());
            DesktopRepairChecks checks(journal, stop, fixes, keywords, mayStartVpn);
            RepairEngine engine(checks, journal, stop);
            const auto progress = engine.run(steps, [self, run](const RepairProgress &p) {
                Threads::Post([self, run, p] {
                    if (self != nullptr) self->onProgress(run, p);
                });
            });
            repairRunnerLog(QStringLiteral("results %1").arg(repairRunnerSummary(progress)));

            std::optional<crown::RepairVerdict> verdict;
            if (!progress.stopped) {
                crown::RepairVerdictRequest request;
                for (const auto &r : progress.ordered()) request.results.push_back(ToProto(r));
                struct Answer {
                    bool ok = false;
                    QString error;
                    crown::RepairVerdict reply;
                };
                const auto answer = Threads::AwaitWork<Answer>(
                    [request] {
                        Answer a;
                        a.reply = Crown::API::RepairVerdict(::API::defaultClient, &a.ok, request, &a.error);
                        return a;
                    },
                    QDeadlineTimer(kQuickCallMs), nullptr);
                if (answer && answer->ok) {
                    verdict = answer->reply;
                } else {
                    LOG_WARN(QStringLiteral("crown repair: no verdict from the core (%1)").arg(answer ? answer->error : QStringLiteral("no answer")));
                    verdict = repairRunnerFallbackVerdict(progress.ordered());
                }
                repairRunnerLog(QStringLiteral("finished, verdict %1 %2")
                                    .arg(QString::fromStdString(verdict->kind.value_or(std::string())),
                                         QString::fromStdString(verdict->cause.value_or(std::string()))));
            } else {
                if (!journal.unrestored().isEmpty()) {
                    LOG_WARN(QStringLiteral("crown repair: %1 change(s) could not be put back; tried again before the next run")
                                 .arg(journal.unrestored().size()));
                }
                repairRunnerLog(QStringLiteral("stopped"));
            }
            // What could not be put back goes to the carry, with this run's fixes to let the VPN take it up later.
            Threads::OnMain([&journal, fixes] { repairRunnerCarry().keep(journal, fixes); });
            Threads::Post([self, run, progress, verdict] {
                if (self != nullptr) self->onFinished(run, progress, verdict);
            });
        }).detach();
    }

    void RepairRunner::onProgress(quint64 run, const RepairProgress &progress) {
        if (run != m_run || !m_running || m_trigger == QLatin1String(kRunTriggerRemote)) return;
        m_model = ScreenModel(progress, true, std::nullopt);
        publish();
    }

    void RepairRunner::onFinished(quint64 run, const RepairProgress &progress, const std::optional<crown::RepairVerdict> &verdict) {
        if (run != m_run) return;
        m_running = false;
        const auto ordered = progress.ordered();
        if (m_trigger != QLatin1String(kRunTriggerRemote)) {
            m_results = ordered;
            m_verdict = verdict;
            m_endedAtMs = QDateTime::currentMSecsSinceEpoch();
            m_model = ScreenModel(progress, false, verdict);
            publish();
        }
        // To telemetry, finished or stopped; a run stopped before its first check said nothing (Kotlin: no results).
        const bool checkedAny = std::any_of(ordered.cbegin(), ordered.cend(), [](const StepResult &r) {
            return !(r.status == Status::Skipped && r.skip == Skip::Stopped);
        });
        if (checkedAny) RecordRun(m_trigger, repairRunnerProto(ordered), progress.stopped);
        emit finished();
        // The user's run first; a remote one still waiting starts after it.
        if (m_userPending) {
            m_userPending = false;
            begin(QString::fromLatin1(kRunTriggerUser));
        } else if (m_remotePending) {
            m_remotePending = false;
            begin(QString::fromLatin1(kRunTriggerRemote));
        }
    }

    void RepairRunner::publish() {
        emit modelChanged(m_model);
    }

    std::vector<crown::RepairStepResult> RepairRunner::results() const {
        return repairRunnerProto(m_results);
    }

} // namespace Crown::Repair
