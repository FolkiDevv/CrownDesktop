#include "src/crown/repair/ClientRepairFixes.h"

#include <QHostAddress>
#include <QObject>
#include <QTcpServer>
#include <QTimer>

#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/SettingsRepo.h"
#include "include/database/entities/Group.h"
#include "include/database/entities/Profile.h"
#include "include/database/entities/RouteProfile.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/engine/services/GroupService.h"
#include "include/global/Logger.hpp"
#include "src/crown/CheckConfig.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/telemetry/SubscriptionTelemetry.h"
#include "src/crown/ui/settings/ConnectionMethod.h"

namespace Crown::Repair {

    namespace {
        void repairFixesLog(const QString &line) {
            LOG_INFO(QStringLiteral("crown repair: ") + line);
        }

        // Values for the log: DNS servers, the MTU and the port as they are, servers by id (never their address).
        QString repairFixesDescribe(const QString &key, const QString &value) {
            return key == ClientRepairFixes::ServerKey || key == ClientRepairFixes::MtuKey || key == ClientRepairFixes::PortKey
                       ? value
                       : QStringLiteral("'%1'").arg(value);
        }

        // Waits until the connection is «Защищено»: done(true) then, done(false) when it went off or timeoutMs passed.
        void repairFixesWaitProtected(int timeoutMs, const std::function<void(bool)> &done) {
            using Phase = ConnectionModel::Phase;
            auto *model = ConnectionModel::instance();
            if (model->phase() == Phase::Protected) {
                done(true);
                return;
            }
            if (model->phase() == Phase::Off) {
                done(false);
                return;
            }
            auto *guard = new QObject(model);
            auto finished = std::make_shared<bool>(false);
            auto finish = [guard, finished, done](bool ok) {
                if (*finished) return;
                *finished = true;
                guard->deleteLater();
                done(ok);
            };
            QObject::connect(model, &ConnectionModel::phaseChanged, guard, [model, finish] {
                if (model->phase() == Phase::Protected) finish(true);
                else if (model->phase() == Phase::Off) finish(false);
            });
            QTimer::singleShot(timeoutMs, guard, [finish] { finish(false); });
        }

        int repairFixesRunningId() {
            if (const auto running = Engine::host()->connection()->runningSnapshot(); running != nullptr) return running->id;
            const auto target = ConnectionModel::instance()->targetProfile();
            return target != nullptr ? target->id : -1;
        }

        bool repairFixesWriteInt(int *field, const QString &value, QString *error) {
            bool ok = false;
            const int parsed = value.toInt(&ok);
            if (!ok) {
                if (error != nullptr) *error = QStringLiteral("not a number: %1").arg(value);
                return false;
            }
            if (*field != parsed) {
                *field = parsed;
                Configs::dataManager->settingsRepo->Save();
            }
            return true;
        }

        bool repairFixesWriteString(QString *field, const QString &value) {
            if (*field != value) {
                *field = value;
                Configs::dataManager->settingsRepo->Save();
            }
            return true;
        }
    } // namespace

    const QString ClientRepairFixes::DirectDnsKey = QStringLiteral("direct_dns");
    const QString ClientRepairFixes::RemoteDnsKey = QStringLiteral("remote_dns");
    const QString ClientRepairFixes::MtuKey = QStringLiteral("vpn_mtu");
    const QString ClientRepairFixes::ServerKey = QStringLiteral("server");
    const QString ClientRepairFixes::PortKey = QStringLiteral("inbound_socks_port");

    const QStringList ClientRepairFixes::RemoteDnsAlternatives = {
        QStringLiteral("https://1.1.1.1/dns-query"),
        QStringLiteral("https://8.8.8.8/dns-query"),
    };

    // ------------------------------------------------------------------------------------------------ a setting fix

    // A setting changed from before to after; a running VPN restarts to take it up, and the fix fails when it does not
    // connect again. Its rollback is compare and set: before goes back only while the setting still holds after (a
    // later run or the user may have set it since).
    class ClientSettingFix : public RepairFix {
    public:
        ClientSettingFix(std::shared_ptr<ClientRepairFixes> owner, QString kind, QString key, QString before, QString after)
            : m_owner(std::move(owner)), m_kind(std::move(kind)), m_key(std::move(key)), m_before(std::move(before)), m_after(std::move(after)) {}

        QString kind() const override { return m_kind; }

        std::optional<FixChange> change() const override { return FixChange{m_key, m_before, m_after}; }

        void apply(const ApplyDone &done) override {
            repairFixesLog(QStringLiteral("fix %1: %2 %3 -> %4")
                               .arg(m_kind, m_key, repairFixesDescribe(m_key, m_before), repairFixesDescribe(m_key, m_after)));
            QString error;
            if (!ClientRepairFixes::Settings().write(m_key, m_after, &error)) {
                done(false, error);
                return;
            }
            m_owner->takeUp(m_key + QStringLiteral(" changed"), !restartsByItself(), [done](bool ok) {
                done(ok, ok ? QString() : QStringLiteral("the VPN did not reconnect"));
            });
        }

        bool stillApplied() const override {
            return ClientRepairFixes::Settings().read(m_key) == std::optional<QString>(m_after);
        }

        bool restore(QString *error) override {
            repairFixesLog(QStringLiteral("rollback %1: %2 back to %3").arg(m_kind, m_key, repairFixesDescribe(m_key, m_before)));
            if (!ClientRepairFixes::Settings().write(m_key, m_before, error)) return false;
            m_owner->owe(!restartsByItself());
            return true;
        }

    protected:
        // The server's write restarts a running connection by itself (ConnectionModel::selectServer).
        bool restartsByItself() const { return m_key == ClientRepairFixes::ServerKey; }

        std::shared_ptr<ClientRepairFixes> m_owner;
        QString m_kind;
        QString m_key;
        QString m_before;
        QString m_after;
    };

    namespace {
        // The current server does not answer → the chosen one, which did; checked again by a test of that server alone.
        class RepairSwitchServerFix : public ClientSettingFix {
        public:
            RepairSwitchServerFix(std::shared_ptr<ClientRepairFixes> owner, int before, int chosen, ClientRepairFixes::TestServer test)
                : ClientSettingFix(std::move(owner), Fixes::SwitchedServer, ClientRepairFixes::ServerKey, QString::number(before),
                                   QString::number(chosen)),
                  m_chosen(chosen),
                  m_test(std::move(test)) {}

            bool hasRecheck() const override { return static_cast<bool>(m_test); }

            void recheck(const std::function<void(const RecheckResult &)> &done) override {
                if (!m_test) {
                    done({});
                    return;
                }
                m_test(m_chosen, [done](bool answers) {
                    done(answers ? RecheckResult{true, {}} : RecheckResult{false, QStringLiteral("current_server_down")});
                });
            }

        private:
            int m_chosen;
            ClientRepairFixes::TestServer m_test;
        };

        // Every subscription is updated now; the running VPN restarts with what came. The servers are the provider's
        // current ones and stay after a rollback.
        class RepairSubscriptionUpdateFix : public RepairFix {
        public:
            explicit RepairSubscriptionUpdateFix(std::function<void(const QString &, const std::function<void(bool)> &)> takeUp)
                : m_takeUp(std::move(takeUp)) {}

            QString kind() const override { return Fixes::SubscriptionUpdated; }

            bool reversible() const override { return false; }

            void apply(const ApplyDone &done) override {
                // Marked before the refreshes are queued: their subscription_update says «Починка» asked for them.
                for (const int gid : Configs::dataManager->groupsRepo->GetGroupsTabOrder()) {
                    const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
                    if (group != nullptr && !group->url.isEmpty() && !group->archive) Crown::Telemetry::MarkNextTrigger(gid, QStringLiteral("repair"));
                }
                Engine::GroupService::UpdateAll([takeUp = m_takeUp, done](const QList<Subscription::UpdateOutcome> &outcomes) {
                    int updated = 0;
                    for (const auto &o : outcomes) {
                        if (o.ok()) ++updated;
                    }
                    repairFixesLog(QStringLiteral("fix subscription_updated: %1 updated, %2 failed").arg(updated).arg(outcomes.size() - updated));
                    if (updated == 0) {
                        done(false, QStringLiteral("no subscription was updated"));
                        return;
                    }
                    takeUp(QStringLiteral("subscriptions updated"), [done](bool ok) {
                        done(ok, ok ? QString() : QStringLiteral("the VPN did not reconnect"));
                    });
                });
            }

            bool restore(QString *) override { return true; }

        private:
            std::function<void(const QString &, const std::function<void(bool)> &)> m_takeUp;
        };
    } // namespace

    // ------------------------------------------------------------------------------------------------ the fixes

    std::shared_ptr<ClientRepairFixes> ClientRepairFixes::create() {
        return std::shared_ptr<ClientRepairFixes>(new ClientRepairFixes());
    }

    std::shared_ptr<RepairFix> ClientRepairFixes::directDns(const QStringList &whitelistDns) {
        const QString whitelisted = whitelistDns.isEmpty() ? QString() : whitelistDns.first().trimmed();
        const QString before = Configs::dataManager->settingsRepo->direct_dns;
        if (whitelisted.isEmpty() || before.trimmed() == whitelisted) return nullptr;
        return std::make_shared<ClientSettingFix>(shared_from_this(), Fixes::DirectDnsWhitelisted, DirectDnsKey, before, whitelisted);
    }

    std::shared_ptr<RepairFix> ClientRepairFixes::directDns() {
        return directDns(CheckConfig::WhitelistDns());
    }

    std::shared_ptr<RepairFix> ClientRepairFixes::remoteDns() {
        if (ConnectionModel::instance()->phase() != ConnectionModel::Phase::Protected) return nullptr;
        bool routeOwnsDns = false;
        Configs::RouteDns::Current(&routeOwnsDns);
        if (routeOwnsDns) {
            repairFixesLog(QStringLiteral("the routing profile in effect has its own DNS; the remote DNS is left alone"));
            return nullptr;
        }
        const QString before = Configs::dataManager->settingsRepo->remote_dns;
        for (const auto &alternative : RemoteDnsAlternatives) {
            if (alternative != before.trimmed()) {
                return std::make_shared<ClientSettingFix>(shared_from_this(), Fixes::VpnDnsAlternative, RemoteDnsKey, before, alternative);
            }
        }
        return nullptr;
    }

    std::shared_ptr<RepairFix> ClientRepairFixes::lowerMtu() {
        if (Ui::ConnectionMethod::Current() != Ui::ConnectionMethod::Method::Tun) return nullptr;
        const int before = Configs::dataManager->settingsRepo->vpn_mtu;
        if (before <= kSafeMtu) return nullptr;
        return std::make_shared<ClientSettingFix>(shared_from_this(), Fixes::MtuLowered, MtuKey, QString::number(before),
                                                  QString::number(kSafeMtu));
    }

    std::shared_ptr<RepairFix> ClientRepairFixes::switchServer(int chosenId, TestServer testServer) {
        const auto target = ConnectionModel::instance()->targetProfile();
        const int before = target != nullptr ? target->id : -1;
        if (chosenId < 0 || chosenId == before) return nullptr;
        if (Configs::dataManager->profilesRepo->GetProfile(chosenId) == nullptr) return nullptr;
        return std::make_shared<RepairSwitchServerFix>(shared_from_this(), before, chosenId, std::move(testServer));
    }

    std::shared_ptr<RepairFix> ClientRepairFixes::subscriptionUpdate() {
        if (m_subscriptionsUpdated) return nullptr;
        bool any = false;
        for (const int gid : Configs::dataManager->groupsRepo->GetAllGroupIds()) {
            const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
            if (group != nullptr && !group->url.isEmpty() && !group->archive) {
                any = true;
                break;
            }
        }
        if (!any) return nullptr;
        m_subscriptionsUpdated = true;
        std::weak_ptr<ClientRepairFixes> weak = shared_from_this();
        return std::make_shared<RepairSubscriptionUpdateFix>([weak](const QString &why, const std::function<void(bool)> &done) {
            if (const auto self = weak.lock()) self->takeUp(why, true, done);
            else done(false);
        });
    }

    std::shared_ptr<RepairFix> ClientRepairFixes::portChanged() {
        return portChanged(PickFreePort());
    }

    std::shared_ptr<RepairFix> ClientRepairFixes::portChanged(int after) {
        const auto &settings = Configs::dataManager->settingsRepo;
        // A random port is picked again at every start: there is nothing to change.
        if (settings->random_inbound_port) return nullptr;
        const int before = settings->inbound_socks_port;
        if (after <= 0 || after == before) return nullptr;
        return std::make_shared<ClientSettingFix>(shared_from_this(), Fixes::PortChanged, PortKey, QString::number(before),
                                                  QString::number(after));
    }

    // ------------------------------------------------------------------------------------------------ taking changes up

    void ClientRepairFixes::owe(bool restart) {
        if (restart) m_owedRestart = true;
        else m_owedWait = true;
    }

    void ClientRepairFixes::takeUp(const QString &why, bool restart, const std::function<void(bool ok)> &done) {
        using Phase = ConnectionModel::Phase;
        auto *model = ConnectionModel::instance();
        switch (model->phase()) {
            case Phase::Off:
            case Phase::Disconnecting:
                // The next start reads the stored values.
                done(true);
                return;
            case Phase::Protected:
                if (restart) {
                    repairFixesLog(QStringLiteral("restarting the connection: %1").arg(why));
                    model->reconnect(repairFixesRunningId());
                }
                repairFixesWaitProtected(kSettleMs, done);
                return;
            case Phase::Connecting:
            case Phase::Reconnecting:
                // A restart reaching a start in flight would cancel it: once it is up.
                repairFixesWaitProtected(kSettleMs, [restart, why, done](bool ok) {
                    if (!ok || !restart) {
                        done(ok);
                        return;
                    }
                    repairFixesLog(QStringLiteral("restarting the connection: %1").arg(why));
                    ConnectionModel::instance()->reconnect(repairFixesRunningId());
                    repairFixesWaitProtected(kSettleMs, done);
                });
                return;
        }
        done(true);
    }

    void ClientRepairFixes::settle(bool wait, const std::function<void()> &done) {
        const bool restart = m_owedRestart;
        const bool owed = m_owedRestart || m_owedWait;
        m_owedRestart = false;
        m_owedWait = false;
        if (!owed) {
            if (done) done();
            return;
        }
        auto finished = [done](bool ok) {
            if (!ok) LOG_WARN(QStringLiteral("crown repair: the connection did not reconnect after the rollback"));
            if (done) done();
        };
        if (wait) {
            takeUp(QStringLiteral("values put back"), restart, finished);
            return;
        }
        // The stop: the restart is started, nothing is waited for.
        takeUp(QStringLiteral("values put back"), restart, [](bool ok) {
            if (!ok) LOG_WARN(QStringLiteral("crown repair: the connection did not reconnect after the rollback"));
        });
        if (done) done();
    }

    // ------------------------------------------------------------------------------------------------ the app

    SettingAccess ClientRepairFixes::Settings() {
        SettingAccess access;
        access.read = [](const QString &key) -> std::optional<QString> {
            const auto &s = Configs::dataManager->settingsRepo;
            if (key == DirectDnsKey) return s->direct_dns;
            if (key == RemoteDnsKey) return s->remote_dns;
            if (key == MtuKey) return QString::number(s->vpn_mtu);
            if (key == PortKey) return QString::number(s->inbound_socks_port);
            if (key == ServerKey) {
                const auto target = ConnectionModel::instance()->targetProfile();
                return QString::number(target != nullptr ? target->id : -1);
            }
            return std::nullopt;
        };
        access.write = [](const QString &key, const QString &value, QString *error) -> bool {
            auto *s = Configs::dataManager->settingsRepo.get();
            if (key == DirectDnsKey) return repairFixesWriteString(&s->direct_dns, value);
            if (key == RemoteDnsKey) return repairFixesWriteString(&s->remote_dns, value);
            if (key == MtuKey) return repairFixesWriteInt(&s->vpn_mtu, value, error);
            if (key == PortKey) return repairFixesWriteInt(&s->inbound_socks_port, value, error);
            if (key == ServerKey) {
                bool ok = false;
                const int id = value.toInt(&ok);
                if (!ok) {
                    if (error != nullptr) *error = QStringLiteral("not a server id: %1").arg(value);
                    return false;
                }
                // A server deleted since has nothing to go back to: the selection stays.
                if (id < 0 || Configs::dataManager->profilesRepo->GetProfile(id) == nullptr) return true;
                ConnectionModel::instance()->selectServer(id);
                return true;
            }
            if (error != nullptr) *error = QStringLiteral("unknown setting %1").arg(key);
            return false;
        };
        return access;
    }

    std::shared_ptr<JournalFile> ClientRepairFixes::File() {
        static const auto file = std::make_shared<JournalFile>(JournalFile::DefaultPath());
        return file;
    }

    void ClientRepairFixes::RecoverAtStart() {
        const auto result = RecoverInterrupted(File(), Settings(), repairFixesLog);
        if (!result.any()) return;
        repairFixesLog(QStringLiteral("after an interrupted run: %1 put back, %2 changed since, %3 failed, %4 unknown")
                           .arg(result.restored)
                           .arg(result.superseded)
                           .arg(result.failed)
                           .arg(result.dropped));
    }

    void ClientRepairFixes::DebugApplyFromEnvironment() {
#ifndef CROWN_REPAIR_TEST_HOOK
        // A release build: the environment never changes a setting past the interface.
        return;
#else
        const QString kind = qEnvironmentVariable("CROWN_REPAIR_DEBUG_APPLY").trimmed();
        if (kind.isEmpty()) return;
        const auto fixes = create();
        const auto &s = Configs::dataManager->settingsRepo;
        std::shared_ptr<RepairFix> fix;
        QString step;
        if (kind == Fixes::VpnDnsAlternative) {
            step = Steps::DnsVpn;
            for (const auto &alternative : RemoteDnsAlternatives) {
                if (alternative != s->remote_dns.trimmed()) {
                    fix = std::make_shared<ClientSettingFix>(fixes, kind, RemoteDnsKey, s->remote_dns, alternative);
                    break;
                }
            }
        } else if (kind == Fixes::DirectDnsWhitelisted) {
            step = Steps::DnsDirect;
            fix = fixes->directDns();
        } else if (kind == Fixes::MtuLowered && s->vpn_mtu > kSafeMtu) {
            step = Steps::SitesVpn;
            fix = std::make_shared<ClientSettingFix>(fixes, kind, MtuKey, QString::number(s->vpn_mtu), QString::number(kSafeMtu));
        }
        if (fix == nullptr) {
            repairFixesLog(QStringLiteral("debug: no fix %1 to apply").arg(kind));
            return;
        }
        // The journal of this «run» lives as long as the process and is never rolled back here.
        static RepairJournal journal({}, {}, {}, File());
        if (journal.record(step, fix) == nullptr) {
            repairFixesLog(QStringLiteral("debug: the journal file could not be written; %1 not applied").arg(kind));
            return;
        }
        fix->apply([kind](bool ok, const QString &error) {
            repairFixesLog(QStringLiteral("debug: %1 applied (%2); the client may be killed now").arg(kind, ok ? QStringLiteral("ok") : error));
        });
#endif
    }

    int ClientRepairFixes::PickFreePort() {
        QTcpServer probe;
        if (!probe.listen(QHostAddress::LocalHost, 0)) return 0;
        const int port = probe.serverPort();
        probe.close();
        return port;
    }

} // namespace Crown::Repair
