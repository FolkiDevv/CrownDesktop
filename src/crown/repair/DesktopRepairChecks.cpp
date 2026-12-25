#include "src/crown/repair/DesktopRepairChecks.h"

#include <algorithm>
#include <climits>
#include <mutex>
#include <optional>
#include <thread>

#include <QDate>
#include <QDateTime>
#include <QElapsedTimer>
#include <QObject>
#include <QPointer>
#include <QSet>
#include <QTimer>

#include "include/api/RPC.h"
#include "include/configs/AutoSelectorPlan.h"
#include "include/configs/outbounds/autoselector.h"
#include "include/crown/api/CrownApi.h"
#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/SettingsRepo.h"
#include "include/database/entities/Group.h"
#include "include/database/entities/Profile.h"
#include "include/database/entities/RouteProfile.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/engine/supervisor/CoreSupervisor.h"
#include "include/engine/tests/TestRunner.h"
#include "include/global/Logger.hpp"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/repair/RepairThreads.h"
#include "src/crown/repair/os/ConflictCheck.h"
#include "src/crown/repair/os/FirewallCheck.h"
#include "src/crown/repair/os/ProxyPortCheck.h"
#include "src/crown/repair/os/ServiceCheck.h"
#include "src/crown/servers/ServerCatalog.h"
#include "src/crown/servers/WhitelistKeywords.h"
#include "src/crown/ui/settings/ConnectionMethod.h"

namespace Crown::Repair {

    namespace {
        // The steps and findings the client's checks name (crown.proto).
        const QString kStepOtherVpn = QStringLiteral("other_vpn");
        const QString kStepService = QStringLiteral("service");
        const QString kStepFirewall = QStringLiteral("firewall");
        const QString kStepWhitelists = QStringLiteral("whitelists");

        // A subscription ends «soon» from this many days before its end, and its traffic is «low» under this share or
        // amount (SubscriptionHealth.kt).
        constexpr qint64 kExpiryWarningDays = 3;
        constexpr qint64 kLowTrafficPercent = 10;
        constexpr qint64 kLowTrafficBytes = qint64(1) << 30;
        // After a failed start of the VPN, how long Off still counts as «not started yet» (the engine's state may lag).
        constexpr int kStartGraceMs = 5000;

        void desktopRepairLog(const QString &line) {
            LOG_INFO(QStringLiteral("crown repair: ") + line);
        }

        // The contract's connection_method of the chosen method; main thread.
        const char *desktopRepairMethod() {
            switch (Ui::ConnectionMethod::Current()) {
                case Ui::ConnectionMethod::Method::SystemProxy: return Os::Method::SystemProxy;
                case Ui::ConnectionMethod::Method::ProxyOnly: return Os::Method::ProxyOnly;
                case Ui::ConnectionMethod::Method::Tun: break;
            }
            return Os::Method::Tun;
        }

        StepResult desktopRepairStatus(const QString &status, const QStringList &findings = {}) {
            StepResult r;
            r.status = status;
            r.findings = findings;
            return r;
        }

        StepResult desktopRepairFromOs(const Os::CheckResult &check) {
            StepResult r;
            r.status = check.status;
            r.findings = check.findings;
            r.skip = check.skip;
            r.note = check.note;
            return r;
        }

        // The line of a result for the log (DeviceRepairChecks.kt describe): keys and numbers, never an address.
        QString desktopRepairDescribe(const StepResult &r) {
            QString line = r.status;
            if (!r.skip.isEmpty()) line += QStringLiteral(" (%1)").arg(r.skip);
            if (!r.fix.isEmpty()) line += QStringLiteral(" fix %1").arg(r.fix);
            if (!r.findings.isEmpty()) line += QLatin1Char(' ') + r.findings.join(QStringLiteral(", "));
            for (auto it = r.values.cbegin(); it != r.values.cend(); ++it) line += QStringLiteral(" %1=%2").arg(it.key()).arg(it.value());
            if (r.servers) {
                line += QStringLiteral(" servers %1/%2, whitelist %3/%4, current answers %5, chosen %6")
                            .arg(r.servers->answering)
                            .arg(r.servers->total)
                            .arg(r.servers->whitelistAnswering)
                            .arg(r.servers->whitelistTotal)
                            .arg(r.servers->currentAnswers)
                            .arg(r.servers->chosenId);
            }
            return line;
        }

        std::string desktopRepairStd(const QString &s) {
            return s.toStdString();
        }

        QString desktopRepairQ(const std::optional<std::string> &s) {
            return s ? QString::fromStdString(*s) : QString();
        }

        // Two reads of the start of one connection differ by the clock's steps only.
        constexpr qint64 kSessionSlackMs = 2000;

        // When the running connection became «Защищено» (ms of the monotonic clock connectedMs counts on; a reconnect keeps
        // it); 0 without one. Main thread.
        qint64 desktopRepairSessionStart() {
            using Phase = ConnectionModel::Phase;
            auto *model = ConnectionModel::instance();
            // By the phase: connectedMs is still 0 in the first millisecond of a connection.
            if (model->phase() != Phase::Protected && model->phase() != Phase::Reconnecting) return 0;
            const qint64 since = model->connectedMs();
            QElapsedTimer now;
            now.start();
            return now.msecsSinceReference() - since;
        }

        // Calls done(true) once the connection is «Защищено»; done(false) when it is off (after kStartGraceMs, or once it
        // had left Off) or after ms. Main thread.
        void desktopRepairWaitProtected(int ms, const std::function<void(bool)> &done) {
            using Phase = ConnectionModel::Phase;
            auto *model = ConnectionModel::instance();
            if (model->phase() == Phase::Protected) {
                done(true);
                return;
            }
            auto *guard = new QObject(model);
            auto finished = std::make_shared<bool>(false);
            auto left = std::make_shared<bool>(model->phase() != Phase::Off);
            auto finish = [guard, finished, done](bool ok) {
                if (*finished) return;
                *finished = true;
                guard->deleteLater();
                done(ok);
            };
            QObject::connect(model, &ConnectionModel::phaseChanged, guard, [model, finish, left] {
                if (model->phase() == Phase::Protected) finish(true);
                else if (model->phase() != Phase::Off) *left = true;
                else if (*left) finish(false);
            });
            QTimer::singleShot(kStartGraceMs, guard, [model, finish, left] {
                if (model->phase() == Phase::Off) finish(false);
                else *left = true;
            });
            QTimer::singleShot(ms, guard, [finish] { finish(false); });
        }

        // ------------------------------------------------------------------------------------------------ OS fixes

        // An OS change made on a thread of its own (it may take seconds) and what it changed. A rollback that comes while
        // the change is still being made (a stop, the fix's time limit) cannot undo it yet: it is undone by that thread as
        // soon as it is made.
        template <typename Made>
        struct RepairOsChange {
            std::mutex mutex;
            bool inFlight = false;
            bool undoAsked = false;
            std::optional<Made> made;
        };

        // «Служба TUN»: the installed, stopped service is started (#89 StartTunService); put back by stopping it again, only
        // when this fix changed it.
        class RepairServiceStartFix : public RepairFix {
        public:
            QString kind() const override { return QString::fromLatin1(Os::Key::ServiceStarted); }

            void apply(const ApplyDone &done) override {
                desktopRepairLog(QStringLiteral("fix service_started: starting the TUN service"));
                const auto state = m_state;
                {
                    std::lock_guard lock(state->mutex);
                    state->inFlight = true;
                    state->undoAsked = false;
                }
                std::thread([state, done] {
                    const auto action = Os::StartTunService();
                    bool undo = false;
                    {
                        std::lock_guard lock(state->mutex);
                        state->inFlight = false;
                        undo = state->undoAsked && action.changed;
                        if (action.changed && !undo) state->made = true;
                    }
                    if (undo) {
                        desktopRepairLog(QStringLiteral("rollback service_started: the start ended after the rollback; stopping the TUN service again"));
                        if (const auto undone = Os::StopTunService(); !undone.ok) LOG_WARN(QStringLiteral("crown repair: the TUN service could not be stopped again: %1").arg(undone.error));
                    }
                    Threads::Post([done, action] { done(action.ok, action.error); });
                }).detach();
            }

            bool restore(QString *error) override {
                {
                    std::lock_guard lock(m_state->mutex);
                    if (m_state->inFlight) {
                        m_state->undoAsked = true;
                        return true;
                    }
                    if (!m_state->made) return true;
                }
                desktopRepairLog(QStringLiteral("rollback service_started: stopping the TUN service again"));
                const auto action = Os::StopTunService();
                if (!action.ok && error != nullptr) *error = action.error;
                if (action.ok) {
                    std::lock_guard lock(m_state->mutex);
                    m_state->made.reset();
                }
                return action.ok;
            }

        private:
            std::shared_ptr<RepairOsChange<bool>> m_state = std::make_shared<RepairOsChange<bool>>();
        };

        // «Системный прокси и порт»: a system proxy left on a dead local port is switched off (#90 ClearStaleProxy); put back
        // only while the OS still has it as the fix left it.
        class RepairStaleProxyFix : public RepairFix {
        public:
            QString kind() const override { return QString::fromLatin1(Os::Key::StaleProxyCleared); }

            void apply(const ApplyDone &done) override {
                desktopRepairLog(QStringLiteral("fix stale_proxy_cleared: switching the stale system proxy off"));
                const auto state = m_state;
                {
                    std::lock_guard lock(state->mutex);
                    state->inFlight = true;
                    state->undoAsked = false;
                }
                std::thread([state, done] {
                    QString error;
                    const auto snapshot = Os::ClearStaleProxy(&error);
                    bool undo = false;
                    {
                        std::lock_guard lock(state->mutex);
                        state->inFlight = false;
                        undo = state->undoAsked && !snapshot.isEmpty();
                        if (!snapshot.isEmpty() && !undo) state->made = snapshot;
                    }
                    if (undo) {
                        desktopRepairLog(QStringLiteral("rollback stale_proxy_cleared: the switch-off ended after the rollback; switching the proxy back on"));
                        if (const auto failed = Os::RestoreProxy(snapshot); !failed.isEmpty()) LOG_WARN(QStringLiteral("crown repair: the system proxy could not be switched back on: %1").arg(failed));
                    }
                    Threads::Post([done, snapshot, error] {
                        if (snapshot.isEmpty()) {
                            done(false, error.isEmpty() ? QStringLiteral("no stale proxy was switched off") : error);
                            return;
                        }
                        done(true, error);
                    });
                }).detach();
            }

            bool stillApplied() const override {
                std::lock_guard lock(m_state->mutex);
                return !m_state->made || Os::StillCleared(*m_state->made);
            }

            bool restore(QString *error) override {
                Os::ProxySnapshot snapshot;
                {
                    std::lock_guard lock(m_state->mutex);
                    if (m_state->inFlight) {
                        m_state->undoAsked = true;
                        return true;
                    }
                    if (!m_state->made) return true;
                    snapshot = *m_state->made;
                }
                desktopRepairLog(QStringLiteral("rollback stale_proxy_cleared: switching the proxy back on"));
                const QString failed = Os::RestoreProxy(snapshot);
                if (!failed.isEmpty()) {
                    if (error != nullptr) *error = failed;
                    return false;
                }
                std::lock_guard lock(m_state->mutex);
                m_state->made.reset();
                return true;
            }

        private:
            std::shared_ptr<RepairOsChange<Os::ProxySnapshot>> m_state = std::make_shared<RepairOsChange<Os::ProxySnapshot>>();
        };
    } // namespace

    std::shared_ptr<RepairFix> MakeServiceStartFix() {
        return std::make_shared<RepairServiceStartFix>();
    }

    std::shared_ptr<RepairFix> MakeStaleProxyFix() {
        return std::make_shared<RepairStaleProxyFix>();
    }

    // ------------------------------------------------------------------------------------------------ the contract

    crown::RepairStepResult ToProto(const StepResult &r) {
        crown::RepairStepResult out;
        out.step = desktopRepairStd(r.step);
        out.status = desktopRepairStd(r.status);
        for (const auto &f : r.findings) out.findings.push_back(desktopRepairStd(f));
        if (!r.skip.isEmpty()) out.skip = desktopRepairStd(r.skip);
        if (!r.fix.isEmpty()) out.fix = desktopRepairStd(r.fix);
        if (!r.undoneFix.isEmpty()) out.undone_fix = desktopRepairStd(r.undoneFix);
        if (r.fixChange) {
            crown::RepairFixChange change;
            change.setting = desktopRepairStd(r.fixChange->setting);
            change.before = desktopRepairStd(r.fixChange->before);
            change.after = desktopRepairStd(r.fixChange->after);
            out.fix_change = change;
        }
        for (const auto &f : r.rolledBack) out.rolled_back.push_back(desktopRepairStd(f));
        for (auto it = r.values.cbegin(); it != r.values.cend(); ++it) out.values[desktopRepairStd(it.key())] = it.value();
        if (r.servers) {
            crown::RepairServers servers;
            servers.total = r.servers->total;
            servers.answering = r.servers->answering;
            servers.whitelist_total = r.servers->whitelistTotal;
            servers.whitelist_answering = r.servers->whitelistAnswering;
            servers.chosen_id = r.servers->chosenId;
            servers.current_answers = r.servers->currentAnswers;
            for (auto it = r.servers->delays.cbegin(); it != r.servers->delays.cend(); ++it) servers.delays[it.key()] = it.value();
            out.servers = servers;
        }
        if (!r.note.isEmpty()) out.note = desktopRepairStd(r.note);
        if (r.startedAtMs != 0) out.started_at_ms = r.startedAtMs;
        if (r.elapsedMs != 0) out.elapsed_ms = r.elapsedMs;
        return out;
    }

    StepResult FromProto(const crown::RepairStepResult &m) {
        StepResult r;
        r.step = desktopRepairQ(m.step);
        r.status = desktopRepairQ(m.status);
        for (const auto &f : m.findings) r.findings << QString::fromStdString(f);
        r.skip = desktopRepairQ(m.skip);
        r.fix = desktopRepairQ(m.fix);
        r.undoneFix = desktopRepairQ(m.undone_fix);
        if (m.fix_change) {
            r.fixChange = FixChange{desktopRepairQ(m.fix_change->setting), desktopRepairQ(m.fix_change->before),
                                    desktopRepairQ(m.fix_change->after)};
        }
        for (const auto &f : m.rolled_back) r.rolledBack << QString::fromStdString(f);
        for (const auto &[key, value] : m.values) r.values.insert(QString::fromStdString(key), value);
        if (m.servers) {
            ServersFound s;
            s.total = m.servers->total.value_or(0);
            s.answering = m.servers->answering.value_or(0);
            s.whitelistTotal = m.servers->whitelist_total.value_or(0);
            s.whitelistAnswering = m.servers->whitelist_answering.value_or(0);
            s.chosenId = m.servers->chosen_id.value_or(0);
            s.currentAnswers = m.servers->current_answers.value_or(false);
            for (const auto &[id, delay] : m.servers->delays) s.delays.insert(id, delay);
            r.servers = s;
        }
        r.note = desktopRepairQ(m.note);
        r.startedAtMs = m.started_at_ms.value_or(0);
        r.elapsedMs = m.elapsed_ms.value_or(0);
        return r;
    }

    // ------------------------------------------------------------------------------------------------ the checks

    DesktopRepairChecks::DesktopRepairChecks(RepairJournal &journal, std::shared_ptr<StopSignal> stop, std::shared_ptr<ClientRepairFixes> fixes,
                                             QStringList wlKeywords, bool mayStartVpn)
        : m_journal(journal), m_stop(std::move(stop)), m_fixes(std::move(fixes)), m_wlKeywords(std::move(wlKeywords)), m_mayStartVpn(mayStartVpn) {}

    crown::RepairInputs DesktopRepairChecks::inputs() const {
        return Threads::OnMain<crown::RepairInputs>([] {
                   crown::RepairInputs in;
                   const auto dns = Configs::RouteDns::Current();
                   in.direct_dns = dns.direct_dns.toStdString();
                   in.remote_dns = dns.remote_dns.toStdString();
                   in.connection_method = std::string(desktopRepairMethod());
                   in.vpn_connected = ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected;
                   return in;
               })
            .value_or(crown::RepairInputs{});
    }

    StepResult DesktopRepairChecks::askCore(const QString &step, const Done &done, const crown::RepairInputs &in,
                                            const QDeadlineTimer &deadline) const {
        crown::RepairCheckRequest request;
        request.step = step.toStdString();
        for (const auto &r : done) request.done.push_back(ToProto(r));
        request.inputs = in;
        struct Answer {
            bool ok = false;
            QString error;
            crown::RepairStepResult reply;
        };
        const auto answer = Threads::AwaitWork<Answer>(
            [request] {
                Answer a;
                a.reply = Crown::API::RepairCheck(::API::defaultClient, &a.ok, request, &a.error);
                return a;
            },
            deadline, m_stop.get());
        if (!answer) return StepResult::Skipped(Skip::TimedOut);
        // Until the core has the handler («not implemented») or when it refuses the request: no check, no error of the run.
        if (!answer->ok) return StepResult::Skipped(Skip::Error, answer->error);
        auto result = FromProto(answer->reply);
        result.step = step;
        return result;
    }

    StepResult DesktopRepairChecks::run(const QString &step, const Done &done, const QDeadlineTimer &deadline) {
        auto in = inputs();
        StepResult result;
        if (step == Steps::DnsVpn && !in.vpn_connected.value_or(false)) {
            // The core checks the DNS through a running VPN only. Asked with the VPN off it answers the plan's skip, if any,
            // else vpn_off: only then is the VPN started for it.
            result = askCore(step, done, in, deadline);
            if (result.status == Status::Skipped && result.skip == QLatin1String("vpn_off") && !m_stop->stopped()) {
                if (const auto problem = ensureVpn(step, done, deadline)) {
                    result = StepResult::Skipped(*problem);
                } else {
                    in.vpn_connected = true;
                    result = askCore(step, done, in, deadline);
                }
            }
        } else {
            result = askCore(step, done, in, deadline);
            if (result.status == Status::Client) result = runClient(step, done, deadline);
        }
        result.step = step;
        desktopRepairLog(QStringLiteral("%1 -> %2").arg(step, desktopRepairDescribe(result)));
        return result;
    }

    StepResult DesktopRepairChecks::runClient(const QString &step, const Done &done, const QDeadlineTimer &deadline) {
        struct State {
            bool tun = false;
            bool connected = false;
            bool corePrivileged = false;
            Os::ProxyPortInputs proxy;
        };
        const auto state = Threads::OnMain<State>([] {
            State s;
            s.tun = Ui::ConnectionMethod::Current() == Ui::ConnectionMethod::Method::Tun;
            s.connected = ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected;
            s.corePrivileged = Engine::host()->connection()->tunPrivileged();
            const auto &settings = Configs::dataManager->settingsRepo;
            s.proxy.port = settings->mixedInboundFor(s.tun, settings->spmode_system_proxy) ? settings->inbound_socks_port : 0;
            s.proxy.address = settings->inbound_address;
            s.proxy.connectionMethod = QString::fromLatin1(desktopRepairMethod());
            s.proxy.vpnConnected = s.connected;
            if (const qint64 pid = Engine::host()->supervisor()->corePid(); pid > 0) s.proxy.ownPids.insert(pid);
            return s;
        });
        if (!state) return StepResult::Skipped(Skip::Error, QStringLiteral("Crown is quitting"));
        const auto os = [&](std::function<Os::CheckResult()> check) {
            const auto r = Threads::AwaitWork<Os::CheckResult>(std::move(check), deadline, m_stop.get());
            return r ? desktopRepairFromOs(*r) : StepResult::Skipped(Skip::TimedOut);
        };
        if (step == kStepOtherVpn) {
            const bool ownTun = state->tun && state->connected;
            return os([ownTun] { return Os::CheckOtherVpn(ownTun); });
        }
        if (step == kStepService) {
            const bool tun = state->tun;
            const bool privileged = state->corePrivileged;
            return os([tun, privileged] { return Os::CheckService(tun, privileged); });
        }
        if (step == Steps::ProxyPort) {
            const auto proxy = state->proxy;
            return os([proxy] { return Os::CheckProxyPort(proxy); });
        }
        if (step == kStepFirewall) return os([] { return Os::CheckFirewall(); });
        if (step == Steps::Subscription) return subscription();
        if (step == Steps::Servers) return servers(done, deadline);
        if (step == Steps::SitesVpn) {
            if (const auto problem = ensureVpn(step, done, deadline)) return StepResult::Skipped(*problem);
            // An auto-selector that has just started may test through a member it is about to leave: a few looks, only
            // after a quick failure (DeviceRepairChecks.kt secondLook).
            QElapsedTimer started;
            started.start();
            StepResult result = sitesVpn(deadline);
            for (int look = 1; result.status == Status::Fail && look < 3 && started.elapsed() < kSecondLookQuickMs; look++) {
                desktopRepairLog(QStringLiteral("sites_vpn failed (%1), looking again").arg(desktopRepairDescribe(result)));
                if (m_stop->sleep(kSecondLookMs) || deadline.hasExpired()) break;
                started.restart();
                result = sitesVpn(deadline);
            }
            return result;
        }
        // A step of the client this build does not know: nothing to check.
        return StepResult::Skipped(Skip::Error, QStringLiteral("no check of the client for %1").arg(step));
    }

    StepResult DesktopRepairChecks::subscription() const {
        return Threads::OnMain<StepResult>([] {
                   const qint64 now = QDateTime::currentSecsSinceEpoch();
                   QSet<QString> findings;
                   std::optional<qint64> daysLeft;
                   bool any = false;
                   for (const int gid : Configs::dataManager->groupsRepo->GetAllGroupIds()) {
                       const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
                       if (group == nullptr || group->url.isEmpty() || group->archive) continue;
                       any = true;
                       const auto &info = group->sub_info;
                       const qint64 expire = info.valid ? info.expire : 0;
                       if (expire > 0 && expire <= now) {
                           findings.insert(QStringLiteral("subscription_expired"));
                       } else if (expire > 0 && expire - now <= kExpiryWarningDays * 24 * 3600) {
                           findings.insert(QStringLiteral("subscription_ends_soon"));
                           // Calendar days to the day of the end, as the subscription card shows it.
                           const qint64 days = qMax<qint64>(
                               0, QDateTime::fromSecsSinceEpoch(now).date().daysTo(QDateTime::fromSecsSinceEpoch(expire).date()));
                           daysLeft = daysLeft ? qMin(*daysLeft, days) : days;
                       }
                       if (info.valid && info.has_quota && info.total > 0) {
                           const qint64 remaining = qMax<qint64>(0, info.total - info.used());
                           if (remaining == 0) findings.insert(QStringLiteral("traffic_exhausted"));
                           else if (remaining < kLowTrafficBytes || remaining * 100 < info.total * kLowTrafficPercent) {
                               findings.insert(QStringLiteral("traffic_low"));
                           }
                       }
                       int servers = 0;
                       for (const int id : group->Profiles()) {
                           const auto profile = Configs::dataManager->profilesRepo->GetProfile(id);
                           if (profile != nullptr && std::dynamic_pointer_cast<Configs::autoSelector>(profile->outbound) == nullptr) ++servers;
                       }
                       if (servers == 0) findings.insert(QStringLiteral("subscription_empty"));
                   }
                   if (!any) return StepResult::Skipped(QStringLiteral("no_subscription"));
                   static const QStringList failing{QStringLiteral("subscription_expired"), QStringLiteral("traffic_exhausted"),
                                                    QStringLiteral("subscription_empty")};
                   StepResult r;
                   r.status = findings.isEmpty() ? Status::Ok : Status::Warn;
                   for (const auto &f : failing) {
                       if (findings.contains(f)) r.status = Status::Fail;
                   }
                   r.findings = QStringList(findings.cbegin(), findings.cend());
                   r.findings.sort();
                   if (daysLeft) r.values.insert(QStringLiteral("days_left"), *daysLeft);
                   return r;
               })
            .value_or(StepResult::Skipped(Skip::Error, QStringLiteral("Crown is quitting")));
    }

    std::optional<QMap<int, int>> DesktopRepairChecks::urlTest(const QList<int> &ids, const QDeadlineTimer &deadline) {
        struct Collected {
            std::mutex mutex;
            QMap<int, int> delays;
        };
        const QDeadlineTimer busy(qMin<qint64>(deadline.remainingTime() < 0 ? kBusyWaitMs : deadline.remainingTime(), kBusyWaitMs));
        while (true) {
            auto collected = std::make_shared<Collected>();
            auto finished = std::make_shared<Threads::detail::Slot<bool>>();
            const QSet<int> wanted(ids.cbegin(), ids.cend());
            const auto started = Threads::OnMain<bool>([ids, wanted, collected, finished] {
                auto *tests = Engine::host()->tests();
                if (tests->isRunning()) return false;
                // The result hooks run on the main thread, all before onFinished, which runs on a test thread.
                return tests->runUrlTests(
                    ids, [finished] { finished->set(true); }, false,
                    [wanted, collected](const std::shared_ptr<Configs::Profile> &profile) {
                        if (profile == nullptr || !wanted.contains(profile->id)) return;
                        std::lock_guard lock(collected->mutex);
                        collected->delays.insert(profile->id, profile->latency);
                    });
            });
            if (!started) return std::nullopt;
            if (*started) {
                if (!Threads::detail::Await(finished, deadline, m_stop.get())) {
                    // Stopped or out of time: the session «Починка» started goes too.
                    Threads::OnMain([] {
                        if (Engine::host()->tests()->isRunning()) Engine::host()->tests()->stop();
                    });
                    return std::nullopt;
                }
                std::lock_guard lock(collected->mutex);
                return collected->delays;
            }
            // Another test (the servers section, the classic interface) keeps the engine busy: wait a while for it.
            if (busy.hasExpired() || m_stop->sleep(500)) return std::nullopt;
        }
    }

    StepResult DesktopRepairChecks::servers(const Done &done, const QDeadlineTimer &deadline) {
        struct Catalog {
            QList<int> ids;
            QSet<int> whitelist;
            int current = -1;
            bool selector = false;
            QList<int> members;
        };
        const auto keywords = m_wlKeywords;
        const auto catalog = Threads::OnMain<Catalog>([keywords] {
            Catalog c;
            const auto snapshot = Servers::ServerCatalog::Load();
            for (const auto &server : snapshot.servers) {
                c.ids << server.id;
                const auto profile = Configs::dataManager->profilesRepo->GetProfile(server.id);
                const QString name = profile != nullptr ? profile->outbound->name : server.matchName;
                if (Servers::WhitelistKeywords::IsWhitelistServer(name, keywords)) c.whitelist.insert(server.id);
            }
            const auto target = ConnectionModel::instance()->targetProfile();
            if (target == nullptr) return c;
            c.current = target->id;
            if (const auto selector = std::dynamic_pointer_cast<Configs::autoSelector>(target->outbound); selector != nullptr) {
                // An auto-selector (the managed «Авто», a country) answers when a member it runs does: its running build
                // while the VPN is on, else the build its planner would make now (SelectorRunSet.kt).
                c.selector = true;
                const auto running = Engine::host()->connection()->runningSnapshot();
                const auto runningSelector =
                    running != nullptr && running->id == target->id ? std::dynamic_pointer_cast<Configs::autoSelector>(running->outbound) : nullptr;
                c.members = runningSelector != nullptr && !runningSelector->lastBuilt.isEmpty() ? runningSelector->lastBuilt
                                                                                                 : Configs::PlanAutoSelector(target).build;
            }
            return c;
        });
        if (!catalog) return StepResult::Skipped(Skip::Error, QStringLiteral("Crown is quitting"));
        if (catalog->ids.isEmpty()) {
            StepResult r = desktopRepairStatus(Status::Fail, {QStringLiteral("no_servers")});
            r.servers = ServersFound{};
            return r;
        }
        QList<int> ids = catalog->ids;
        for (const int id : catalog->members) {
            if (!ids.contains(id)) ids << id;
        }
        if (!catalog->selector && catalog->current >= 0 && !ids.contains(catalog->current)) ids << catalog->current;
        const auto delays = urlTest(ids, deadline);
        if (!delays) {
            if (m_stop->stopped() || deadline.hasExpired()) return StepResult::Skipped(Skip::TimedOut);
            return StepResult::Skipped(QStringLiteral("tests_busy"));
        }
        // An answer: a delay, or a tunnel the core reports up whose probe failed (Profile::IsWorking).
        const auto answers = [&](int id) {
            const int latency = delays->value(id, 0);
            return latency > 0 || latency == Configs::kLatencyConnectOnly;
        };
        ServersFound found;
        found.total = catalog->ids.size();
        found.whitelistTotal = catalog->whitelist.size();
        QList<int> answering;
        for (const int id : catalog->ids) {
            if (!answers(id)) continue;
            answering << id;
            if (catalog->whitelist.contains(id)) ++found.whitelistAnswering;
        }
        found.answering = answering.size();
        for (const int id : ids) {
            const int latency = delays->value(id, 0);
            found.delays.insert(id, latency > 0 ? latency : answers(id) ? 0 : -1);
        }
        if (catalog->selector) {
            found.currentAnswers = std::any_of(catalog->members.cbegin(), catalog->members.cend(), answers);
        } else {
            found.currentAnswers = catalog->current >= 0 && answers(catalog->current);
        }
        // The server for the checks through the VPN: the current one if it answers; else the best answering one by the
        // rules of the auto choice: the servers for whitelists first in a network with whitelists, else last (the last tier
        // of «Авто»), then the quickest.
        const auto *whitelists = FindResult(done, kStepWhitelists);
        const bool preferWhitelist = whitelists != nullptr && whitelists->has(QStringLiteral("whitelists_found"));
        if (found.currentAnswers) {
            found.chosenId = catalog->current;
        } else if (!answering.isEmpty()) {
            const auto rank = [&](int id) {
                const bool wl = catalog->whitelist.contains(id);
                const int latency = delays->value(id, 0);
                return std::make_pair(preferWhitelist ? (wl ? 0 : 1) : (wl ? 1 : 0), latency > 0 ? latency : INT_MAX);
            };
            found.chosenId = *std::min_element(answering.cbegin(), answering.cend(), [&](int a, int b) { return rank(a) < rank(b); });
        }
        StepResult r;
        if (answering.isEmpty()) r = desktopRepairStatus(Status::Fail, {QStringLiteral("no_server_answers")});
        else if (found.currentAnswers) r = desktopRepairStatus(Status::Ok);
        else r = desktopRepairStatus(Status::Warn, {QStringLiteral("current_server_down")});
        r.servers = found;
        return r;
    }

    StepResult DesktopRepairChecks::sitesVpn(const QDeadlineTimer &deadline) {
        const auto connected = Threads::OnMain<bool>([] { return ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected; });
        if (!connected.value_or(false)) return StepResult::Skipped(QStringLiteral("vpn_off"));
        const auto request = Threads::OnMain<libcore::TestReq>([] {
            libcore::TestReq req;
            req.test_current = true;
            req.use_default_outbound = true;
            req.url = Configs::dataManager->settingsRepo->test_latency_url.toStdString();
            req.max_concurrency = 1;
            req.test_timeout_ms = Configs::dataManager->settingsRepo->url_test_timeout_ms;
            return req;
        });
        if (!request) return StepResult::Skipped(Skip::Error, QStringLiteral("Crown is quitting"));
        struct Answer {
            bool ok = false;
            QString error;
            libcore::TestResp reply;
        };
        // Bounded below the step's own limit.
        const QDeadlineTimer wait(qMin<qint64>(deadline.remainingTime() < 0 ? kSitesWaitMs : deadline.remainingTime(), kSitesWaitMs));
        const auto answer = Threads::AwaitWork<Answer>(
            [req = *request] {
                Answer a;
                a.reply = ::API::defaultClient->Test(&a.ok, req, &a.error, kSitesWaitMs);
                return a;
            },
            wait, m_stop.get());
        if (!answer) {
            const bool still = Threads::OnMain<bool>([] { return ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected; })
                                   .value_or(false);
            return StepResult::Skipped(still ? Skip::TimedOut : QStringLiteral("vpn_off"));
        }
        if (!answer->ok) return StepResult::Skipped(Skip::Error, answer->error);
        if (answer->reply.results.empty()) return StepResult::Skipped(Skip::Error, QStringLiteral("the core tested nothing"));
        const auto &first = answer->reply.results.front();
        const QString error = QString::fromStdString(first.error.value_or(std::string()));
        const int latency = first.latency_ms.value_or(0);
        if (error.isEmpty() && latency > 0) {
            StepResult r = desktopRepairStatus(Status::Ok);
            r.values.insert(QStringLiteral("latency_ms"), latency);
            return r;
        }
        StepResult r = desktopRepairStatus(Status::Fail, {QStringLiteral("vpn_sites_down")});
        r.note = error;
        return r;
    }

    bool DesktopRepairChecks::waitProtected(int ms, const QDeadlineTimer &deadline) const {
        const QDeadlineTimer wait(qMin<qint64>(deadline.remainingTime() < 0 ? ms : deadline.remainingTime(), ms));
        return Threads::AwaitMain<bool>([ms](std::function<void(bool)> done) { desktopRepairWaitProtected(ms, done); }, wait, m_stop.get())
            .value_or(false);
    }

    std::optional<QString> DesktopRepairChecks::ensureVpn(const QString &step, const Done &done, const QDeadlineTimer &deadline) {
        using Phase = ConnectionModel::Phase;
        const auto phase = Threads::OnMain<Phase>([] { return ConnectionModel::instance()->phase(); });
        if (!phase) return Skip::Error;
        if (*phase == Phase::Protected) return std::nullopt;
        if (m_vpnProblem) return m_vpnProblem;
        if (*phase != Phase::Off) {
            // Starting or stopping meanwhile (the user's button, a restart): a start in flight is waited for.
            return waitProtected(kVpnStartMs, deadline) ? std::nullopt : std::optional(QStringLiteral("vpn_off"));
        }
        // A remote run (#109) never starts the VPN: in TUN mode that can ask for the service, a dialog nobody answers.
        if (!m_mayStartVpn) {
            m_vpnProblem = QStringLiteral("vpn_off");
            return m_vpnProblem;
        }
        // Another VPN or client: Crown's own would fight it (the core skips the checks through the VPN then too).
        if (const auto *other = FindResult(done, kStepOtherVpn);
            other != nullptr && (other->has(QString::fromLatin1(Os::Key::OtherTun)) || other->has(QString::fromLatin1(Os::Key::OtherClient)))) {
            m_vpnProblem = QStringLiteral("other_vpn");
            return m_vpnProblem;
        }
        const auto *servers = FindResult(done, Steps::Servers);
        const qint64 chosen = servers != nullptr && servers->servers ? servers->servers->chosenId : 0;
        if (chosen <= 0) return QStringLiteral("no_working_server");
        // Two changes, put back newest first: the VPN (stopped first), then the server selected for it. Both stay only
        // while «Сайты через VPN» passes.
        struct Started {
            RepairJournal::EntryPtr selection;
            RepairJournal::EntryPtr vpn;
            bool ok = false;
        };
        auto *journal = &m_journal;
        // When the connection started here became «Защищено» (desktopRepairSessionStart; 0 until then). Main thread only.
        // The rollback stops only that connection: one the user stopped and started again meanwhile is theirs and stays.
        auto session = std::make_shared<qint64>(0);
        const auto started = Threads::OnMain<Started>([journal, step, chosen, session] {
            Started s;
            const auto target = ConnectionModel::instance()->targetProfile();
            const int selected = target != nullptr ? target->id : -1;
            const int chosenId = static_cast<int>(chosen);
            if (selected >= 0 && selected != chosenId) {
                RepairJournal::Options o;
                o.keepIf = Steps::SitesVpn;
                o.key = ClientRepairFixes::ServerKey;
                o.persist = RepairJournal::Persist{ClientRepairFixes::ServerKey, QString::number(selected), QString::number(chosenId)};
                o.stillOurs = [chosenId] { return ClientRepairFixes::Settings().read(ClientRepairFixes::ServerKey) == QString::number(chosenId); };
                s.selection = journal->record(step, QString(), o, [selected](QString *error) {
                    // A server gone meanwhile is not put back: the one selected stays (the write does nothing then).
                    return ClientRepairFixes::Settings().write(ClientRepairFixes::ServerKey, QString::number(selected), error);
                });
                // Not on disk, not made.
                if (s.selection == nullptr) return s;
            }
            RepairJournal::Options v;
            v.keepIf = Steps::SitesVpn;
            // Bound to this run: a retry later could stop a VPN the user started since.
            v.retriable = false;
            s.vpn = journal->record(step, QString(), v, [session](QString *) {
                auto *model = ConnectionModel::instance();
                if (*session > 0 && qAbs(desktopRepairSessionStart() - *session) > kSessionSlackMs) {
                    desktopRepairLog(QStringLiteral("the VPN started for the checks was stopped meanwhile; the connection now is the user's and stays"));
                    return true;
                }
                if (model->phase() != ConnectionModel::Phase::Off && model->phase() != ConnectionModel::Phase::Disconnecting) {
                    desktopRepairLog(QStringLiteral("stopping the VPN started for the checks"));
                    model->disconnectNow();
                }
                return true;
            });
            if (selected != chosenId) ConnectionModel::instance()->selectServer(chosenId);
            desktopRepairLog(QStringLiteral("starting the VPN on server %1 for the checks through it").arg(chosenId));
            ConnectionModel::instance()->connectNow();
            s.ok = true;
            return s;
        });
        if (!started || !started->ok) {
            m_vpnProblem = QStringLiteral("vpn_start_failed");
            return m_vpnProblem;
        }
        if (waitProtected(kVpnStartMs, deadline)) {
            Threads::OnMain([session] { *session = desktopRepairSessionStart(); });
            return std::nullopt;
        }
        if (m_stop->stopped()) return Skip::Stopped;
        LOG_WARN(QStringLiteral("crown repair: the VPN started for the checks did not connect"));
        m_journal.restore(started->vpn);
        if (started->selection != nullptr) m_journal.restore(started->selection);
        m_vpnProblem = QStringLiteral("vpn_start_failed");
        return m_vpnProblem;
    }

    // ------------------------------------------------------------------------------------------------ the fixes

    std::optional<QList<std::shared_ptr<RepairFix>>> DesktopRepairChecks::fixesFor(const QString &step, const StepResult &result, const Done &) {
        const bool serversDown = step == Steps::Servers && result.has(QStringLiteral("current_server_down"));
        if (result.status != Status::Fail && !serversDown) return QList<std::shared_ptr<RepairFix>>{};
        // A free port is looked for off the main thread: it reads the socket table.
        int freePort = 0;
        if (step == Steps::ProxyPort && result.has(QString::fromLatin1(Os::Key::PortBusy))) {
            const auto where = Threads::OnMain<std::pair<QString, int>>([] {
                const auto &s = Configs::dataManager->settingsRepo;
                return std::make_pair(s->inbound_address, s->inbound_socks_port);
            });
            if (where) freePort = Os::PickFreePort(where->first, where->second);
        }
        const auto fixes = m_fixes;
        return Threads::OnMain<QList<std::shared_ptr<RepairFix>>>([fixes, step, result, freePort] {
            QList<std::shared_ptr<RepairFix>> out;
            const auto add = [&out](const std::shared_ptr<RepairFix> &fix) {
                if (fix != nullptr) out << fix;
            };
            if (step == Steps::DnsDirect && result.has(QStringLiteral("dns_no_answer"))) {
                add(fixes->directDns());
            } else if (step == Steps::Subscription) {
                add(fixes->subscriptionUpdate());
            } else if (step == Steps::Servers) {
                if (result.has(QStringLiteral("current_server_down")) && result.servers && result.servers->chosenId > 0) {
                    // The light recheck: a URL test of the chosen server alone.
                    add(fixes->switchServer(static_cast<int>(result.servers->chosenId), [](int id, const std::function<void(bool)> &done) {
                        auto attempts = std::make_shared<int>(0);
                        auto tryRun = std::make_shared<std::function<void()>>();
                        *tryRun = [id, done, attempts, tryRun] {
                            auto latency = std::make_shared<int>(0);
                            // A refused session calls onFinished too, before runUrlTests returns: only a session that
                            // started answers (the posted answer runs after ran is set).
                            auto ran = std::make_shared<bool>(false);
                            *ran = Engine::host()->tests()->runUrlTests(
                                {id},
                                [latency, done, ran] {
                                    Threads::Post([latency, done, ran] {
                                        if (*ran) done(*latency > 0 || *latency == Configs::kLatencyConnectOnly);
                                    });
                                },
                                false,
                                [id, latency](const std::shared_ptr<Configs::Profile> &profile) {
                                    if (profile != nullptr && profile->id == id) *latency = profile->latency;
                                });
                            // Not cleared here: this closure is still running. The posted task ends the cycle.
                            const auto release = [tryRun] { Threads::Post([tryRun] { *tryRun = nullptr; }); };
                            if (*ran) {
                                release();
                                return;
                            }
                            // Another test runs: a while later, as the server checks of the home screen may hold it.
                            if (++*attempts >= 30) {
                                release();
                                done(false);
                                return;
                            }
                            QTimer::singleShot(1000, ConnectionModel::instance(), [tryRun] {
                                if (*tryRun) (*tryRun)();
                            });
                        };
                        (*tryRun)();
                    }));
                } else if (result.has(QStringLiteral("no_server_answers"))) {
                    add(fixes->subscriptionUpdate());
                }
            } else if (step == kStepService && result.has(QString::fromLatin1(Os::Key::ServiceStopped))) {
                add(MakeServiceStartFix());
            } else if (step == Steps::ProxyPort) {
                if (result.has(QString::fromLatin1(Os::Key::StaleProxy))) add(MakeStaleProxyFix());
                if (result.has(QString::fromLatin1(Os::Key::PortBusy)) && freePort > 0) add(fixes->portChanged(freePort));
            } else if (step == Steps::DnsVpn && result.has(QStringLiteral("vpn_dns_no_answer"))) {
                add(fixes->remoteDns());
            } else if (step == Steps::SitesVpn && result.has(QStringLiteral("vpn_sites_down")) &&
                       ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected) {
                // Only with TUN (lowerMtu checks it): the system proxy has no tunnel.
                add(fixes->lowerMtu());
            }
            return out;
        });
    }

    bool DesktopRepairChecks::apply(const std::shared_ptr<RepairFix> &fix, const QDeadlineTimer &deadline, QString *error) {
        struct Applied {
            bool ok = false;
            QString error;
        };
        const auto applied = Threads::AwaitMain<Applied>(
            [fix](std::function<void(Applied)> done) { fix->apply([done](bool ok, const QString &why) { done(Applied{ok, why}); }); }, deadline,
            m_stop.get());
        if (!applied) {
            if (error != nullptr) *error = QStringLiteral("the fix did not end in time");
            return false;
        }
        if (!applied->ok) desktopRepairLog(QStringLiteral("fix %1 did not apply: %2").arg(fix->kind(), applied->error));
        if (error != nullptr) *error = applied->error;
        return applied->ok;
    }

    std::optional<RecheckResult> DesktopRepairChecks::recheck(const std::shared_ptr<RepairFix> &fix, const QDeadlineTimer &deadline) {
        if (!fix->hasRecheck()) return std::nullopt;
        return Threads::AwaitMain<RecheckResult>(
            [fix](std::function<void(RecheckResult)> done) { fix->recheck([done](const RecheckResult &r) { done(r); }); }, deadline, m_stop.get());
    }

    void DesktopRepairChecks::settle(bool wait, const QDeadlineTimer &deadline) {
        const auto fixes = m_fixes;
        if (!wait) {
            // The stop: the restart is started, nothing is waited for.
            Threads::OnMain([fixes] { fixes->settle(false, {}); });
            return;
        }
        Threads::AwaitMain<bool>([fixes](std::function<void(bool)> done) { fixes->settle(true, [done] { done(true); }); }, deadline, m_stop.get());
    }

} // namespace Crown::Repair
