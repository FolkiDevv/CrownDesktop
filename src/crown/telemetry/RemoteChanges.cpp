#include "src/crown/telemetry/RemoteChanges.h"

#include <QCoreApplication>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QPointer>
#include <QScopeGuard>
#include <QSet>
#include <QTimer>
#include <QtDebug>

#include <algorithm>
#include <atomic>
#include <chrono>
#include <future>
#include <map>
#include <memory>
#include <mutex>
#include <optional>
#include <set>
#include <thread>

#include "include/api/RPC.h"
#include "include/configs/sub/GroupUpdater.hpp"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/entities/Group.h"
#include "include/database/entities/Profile.h"
#include "include/engine/EngineHost.h"
#include "include/engine/services/GroupService.h"
#include "include/engine/services/SettingsService.h"
#include "include/engine/supervisor/CoreSupervisor.h"
#include "include/global/Utils.hpp"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/TrafficModes.h"
#include "src/crown/repair/RepairRunner.h"
#include "src/crown/servers/ServerChoice.h"
#include "src/crown/telemetry/RemoteChangeText.h"
#include "src/crown/telemetry/SubscriptionTelemetry.h"
#include "src/crown/telemetry/TelemetryClient.h"
#include "src/crown/telemetry/SupportLog.h"

namespace {

    using namespace std::chrono_literals;
    using Crown::Telemetry::RemoteSetting;

    // The core answers the long poll after at most this.
    constexpr int kCrownRemotePollMs = 20000;
    // Back-off of a failed poll (no core, or telemetry not ready yet): from 5 s up to a minute.
    constexpr int kCrownRemoteRetryFirstMs = 5000;
    constexpr int kCrownRemoteRetryMaxMs = 60000;
    // A start or stop in flight is waited for at most this before a step runs anyway.
    constexpr auto kCrownRemoteSettleWait = 60s;
    // How often the log the core asks for (log_requested) is collected again while it does not go.
    constexpr auto kCrownRemoteLogRetry = 60s;
    // Tries of the state write and of the result.
    constexpr int kCrownRemoteTries = 3;

    // The contract's settings keys, in their order (value-rules.json).
    const QStringList &crownRemoteSettingKeys() {
        static const QStringList keys{QStringLiteral("traffic_mode"), QStringLiteral("remote_dns"), QStringLiteral("direct_dns"),
                                      QStringLiteral("mtu"),          QStringLiteral("vpn_ipv6"),   QStringLiteral("split_tunnel"),
                                      QStringLiteral("sub_auto_update")};
        return keys;
    }

    // The contract's actions, in the one order they run in.
    const QStringList &crownRemoteActionOrder() {
        static const QStringList actions{QStringLiteral("update_subscription"), QStringLiteral("reconnect"), QStringLiteral("select_server"),
                                         QStringLiteral("run_repair"), QStringLiteral("send_log")};
        return actions;
    }

    const QString kCrownRemoteDone = QStringLiteral("done");
    const QString kCrownRemoteServiceOff = QStringLiteral("service_off");
    const QString kCrownRemoteUnavailable = QStringLiteral("unavailable");
    const QString kCrownRemoteNotRemote = QStringLiteral("not_remote");

    // A change as the client applies it.
    struct CrownRemoteParsed {
        QString id;
        qint64 n = 0;
        // What the desktop applies, keys in the contract's order (after values only).
        QList<RemoteSetting> settings;
        // Parts the desktop does not have: «Только выбранные приложения» and the split tunnel (key:not_remote). The core
        // plans them out already (remote.PlanFor); a copy that still carries them is skipped the same way here.
        QStringList notRemote;
        QJsonArray actions;
    };

    CrownRemoteParsed crownRemoteParse(const crown::TelemetryRemoteChange &change) {
        CrownRemoteParsed parsed;
        parsed.id = QString::fromStdString(change.id.value_or(std::string()));
        parsed.n = change.n.value_or(0);
        const auto settings = QJsonDocument::fromJson(QByteArray::fromStdString(change.settings_json.value_or(std::string()))).object();
        for (const auto &key : crownRemoteSettingKeys()) {
            if (!settings.contains(key)) continue;
            const QJsonValue value = settings.value(key);
            if (key == QLatin1String("split_tunnel") ||
                (key == QLatin1String("traffic_mode") && value.toString() == QLatin1String("apps"))) {
                parsed.notRemote << key + QLatin1Char(':') + kCrownRemoteNotRemote;
                continue;
            }
            parsed.settings.append({key, QJsonValue::Null, value});
        }
        const auto actions = QJsonDocument::fromJson(QByteArray::fromStdString(change.actions_json.value_or(std::string()))).array();
        // In the contract's order, each once: the check lets no other order in.
        for (const auto &name : crownRemoteActionOrder()) {
            for (const auto &item : actions) {
                if (item.toObject().value(QLatin1String("action")).toString() == name) {
                    parsed.actions.append(item);
                    break;
                }
            }
        }
        return parsed;
    }

    // remote.Notifies: none for a change of only «прислать журнал» and «обновить подписку».
    bool crownRemoteNotifies(const CrownRemoteParsed &parsed) {
        if (!parsed.settings.isEmpty()) return true;
        for (const auto &item : parsed.actions) {
            const QString action = item.toObject().value(QLatin1String("action")).toString();
            if (action != QLatin1String("send_log") && action != QLatin1String("update_subscription")) return true;
        }
        return false;
    }

    // remote.Outcome: a setting not applied or an action that could not run makes the change partially_skipped; an
    // action skipped because the VPN is off is the rule, not a skip of the change. skipped is the settings not applied,
    // then action:reason of each action not done, in the order of the actions.
    QString crownRemoteOutcome(const QStringList &unapplied, const std::map<QString, QString> &results, QStringList *skipped) {
        QString status = unapplied.isEmpty() ? QStringLiteral("applied") : QStringLiteral("partially_skipped");
        *skipped = unapplied;
        for (const auto &action : crownRemoteActionOrder()) {
            const auto it = results.find(action);
            if (it == results.end()) continue;
            if (it->second == kCrownRemoteUnavailable) status = QStringLiteral("partially_skipped");
            if (it->second == kCrownRemoteServiceOff || it->second == kCrownRemoteUnavailable) *skipped << action + QLatin1Char(':') + it->second;
        }
        return status;
    }

    // State shared with the worker threads; never destroyed (a detached worker may still hold it at exit).
    struct CrownRemoteShared {
        std::atomic<quint64> generation{0};
        std::atomic<bool> quitting{false};
        std::mutex mutex;
        std::function<bool()> saver;
        // The results this process gave, by change id: a change offered again gets the same result, never a second run.
        std::map<QString, crown::TelemetryRemoteChangeResultRequest> answered;
        // Changes being applied right now (a restarted poll must not take them again).
        std::set<QString> inFlight;
        // The Crown-Log-Id of the log the core took for a change, by change id ("" when queued without one).
        std::map<QString, QString> logs;
        // When the log for a change was last tried at the core's log_requested: not collected again on every poll.
        std::map<QString, std::chrono::steady_clock::time_point> logTried;
    };

    CrownRemoteShared &crownRemoteShared() {
        static auto *shared = new CrownRemoteShared;
        return *shared;
    }

    bool crownRemoteCurrent(quint64 generation) {
        const auto &shared = crownRemoteShared();
        return !shared.quitting && shared.generation == generation;
    }

    // Sleeps up to ms, waking early when the poll is stopped. False when it was.
    bool crownRemoteSleep(quint64 generation, int ms) {
        const auto until = std::chrono::steady_clock::now() + std::chrono::milliseconds(ms);
        while (std::chrono::steady_clock::now() < until) {
            if (!crownRemoteCurrent(generation)) return false;
            std::this_thread::sleep_for(100ms);
        }
        return crownRemoteCurrent(generation);
    }

    // Runs f on the main thread and waits for its answer; nullopt when the app quits meanwhile. With a generation, f
    // runs only if that poll is still the current one when the main thread gets to it (nullopt otherwise): a poll
    // stopped meanwhile changes nothing, the change stays unanswered and the current poll takes it.
    template <typename F>
    auto crownRemoteOnMain(F f, std::optional<quint64> generation = std::nullopt) -> std::optional<decltype(f())> {
        using Result = std::optional<decltype(f())>;
        if (crownRemoteShared().quitting) return std::nullopt;
        auto promise = std::make_shared<std::promise<Result>>();
        auto future = promise->get_future();
        QMetaObject::invokeMethod(qApp, [promise, f, generation] {
            if (generation && !crownRemoteCurrent(*generation)) {
                promise->set_value(std::nullopt);
                return;
            }
            promise->set_value(f());
        }, Qt::QueuedConnection);
        while (future.wait_for(100ms) != std::future_status::ready) {
            if (crownRemoteShared().quitting) return std::nullopt;
        }
        return future.get();
    }

    bool crownRemoteBusy() {
        const auto phase = Crown::ConnectionModel::instance()->phase();
        return phase == Crown::ConnectionModel::Phase::Connecting || phase == Crown::ConnectionModel::Phase::Reconnecting ||
               phase == Crown::ConnectionModel::Phase::Disconnecting;
    }

    // Waits until no start or stop is in flight (a change is applied as the user would: not in the middle of one),
    // at most kCrownRemoteSettleWait. False when the poll was stopped.
    bool crownRemoteSettle(quint64 generation) {
        const auto until = std::chrono::steady_clock::now() + kCrownRemoteSettleWait;
        while (std::chrono::steady_clock::now() < until) {
            const auto busy = crownRemoteOnMain([] { return crownRemoteBusy(); });
            if (!busy) return false;
            if (!*busy) return crownRemoteCurrent(generation);
            if (!crownRemoteSleep(generation, 500)) return false;
        }
        return crownRemoteCurrent(generation);
    }

    // The VPN is on as the user sees it: «Защищено».
    bool crownRemoteLive() {
        return Crown::ConnectionModel::instance()->phase() == Crown::ConnectionModel::Phase::Protected;
    }

    // Restarts the running profile, as after the user's edit of a setting that needs it.
    bool crownRemoteReconnect() {
        const auto running = Engine::host()->runningSnapshot();
        if (running == nullptr) return false;
        Crown::ConnectionModel::instance()->reconnect(running->id);
        return true;
    }

    QString crownRemoteModeKey(Crown::TrafficModes::Mode mode) {
        switch (mode) {
            case Crown::TrafficModes::Mode::Auto: return QStringLiteral("auto");
            case Crown::TrafficModes::Mode::Smart: return QStringLiteral("smart");
            case Crown::TrafficModes::Mode::Whitelist: return QStringLiteral("whitelist");
            case Crown::TrafficModes::Mode::Custom: return QStringLiteral("custom");
        }
        return {};
    }

    struct CrownRemoteGroups {
        QList<int> ids;
        QStringList urls;
    };

    // The groups with a subscription URL, for CrownTelemetryIsOwn on the worker. Main thread.
    CrownRemoteGroups crownRemoteSubscriptionGroups() {
        CrownRemoteGroups groups;
        for (const int gid : Configs::dataManager->groupsRepo->GetGroupsTabOrder()) {
            const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
            if (group == nullptr || group->archive || group->url.isEmpty()) continue;
            groups.ids << gid;
            groups.urls << group->url;
        }
        return groups;
    }

    struct CrownRemoteApplied {
        // The settings applied, with their values before.
        QList<RemoteSetting> rows;
        // key:reason of the settings not applied.
        QStringList unapplied;
        // The running VPN restarted with the new settings.
        bool reloaded = false;
    };

    // The settings, on the main thread, by the paths the settings screens take: Throne's keys through
    // Engine::SettingsService, the traffic mode through TrafficModes. A running VPN restarts once.
    CrownRemoteApplied crownRemoteApplySettings(const QList<RemoteSetting> &settings, const QList<int> &ownGroups, const QString &changeId) {
        CrownRemoteApplied applied;
        auto *model = Crown::ConnectionModel::instance();
        const bool live = crownRemoteLive();
        const auto &current = *Configs::dataManager->settingsRepo;

        // Throne's settings, in one write.
        QList<RemoteSetting> throne;
        const RemoteSetting *mode = nullptr;
        for (const auto &s : settings) {
            if (s.key == QLatin1String("traffic_mode")) {
                mode = &s;
                continue;
            }
            RemoteSetting row = s;
            if (s.key == QLatin1String("remote_dns")) row.before = current.remote_dns;
            else if (s.key == QLatin1String("direct_dns")) row.before = current.direct_dns;
            else if (s.key == QLatin1String("mtu")) row.before = current.vpn_mtu;
            else if (s.key == QLatin1String("vpn_ipv6")) row.before = current.vpn_ipv6;
            else if (s.key == QLatin1String("sub_auto_update")) row.before = current.sub_auto_update >= 30 ? current.sub_auto_update : 0;
            else continue;
            throne.append(row);
        }
        Engine::SettingsService::ApplyResult result;
        if (!throne.isEmpty()) {
            const auto error = Engine::SettingsService::Update([&throne](Configs::SettingsValues &values) {
                for (const auto &s : throne) {
                    if (s.key == QLatin1String("remote_dns")) values.remote_dns = s.after.toString();
                    else if (s.key == QLatin1String("direct_dns")) values.direct_dns = s.after.toString();
                    else if (s.key == QLatin1String("mtu")) values.vpn_mtu = s.after.toInt();
                    else if (s.key == QLatin1String("vpn_ipv6")) values.vpn_ipv6 = s.after.toBool();
                    else if (s.key == QLatin1String("sub_auto_update")) {
                        // The operator's interval stands: the server's own interval does not override it.
                        values.sub_auto_update = s.after.toInt();
                        values.sub_respect_server_interval = false;
                    }
                }
            }, {}, &result);
            if (error) {
                MW_show_log(QStringLiteral("[Crown] Remote change %1: settings not written: %2").arg(changeId, error->message));
                for (const auto &s : throne) applied.unapplied << s.key + QLatin1Char(':') + kCrownRemoteUnavailable;
            } else {
                applied.rows = throne;
                // As on the phone: the own subscriptions follow the global interval (their own interval cleared; the
                // others keep theirs). Through GroupService, as every group write.
                const bool interval = std::any_of(throne.cbegin(), throne.cend(), [](const RemoteSetting &s) { return s.key == QLatin1String("sub_auto_update"); });
                for (const int gid : interval ? ownGroups : QList<int>{}) {
                    const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
                    if (group == nullptr || (group->sub_options.update_interval == 0 && !group->sub_options.respect_server_interval.has_value())) continue;
                    group->sub_options.update_interval = 0;
                    group->sub_options.respect_server_interval.reset();
                    if (const auto saveError = Engine::GroupService::Save(group)) {
                        MW_show_log(QStringLiteral("[Crown] Remote change %1: the interval of a subscription not cleared: %2").arg(changeId, saveError->message));
                    }
                }
            }
        }

        // The traffic mode, as the mode card chooses it.
        bool modeRestarted = false;
        if (mode != nullptr) {
            auto *modes = Crown::TrafficModes::instance();
            const QString wanted = mode->after.toString();
            const auto target = wanted == QLatin1String("auto")        ? std::optional(Crown::TrafficModes::Mode::Auto)
                                : wanted == QLatin1String("smart")     ? std::optional(Crown::TrafficModes::Mode::Smart)
                                : wanted == QLatin1String("whitelist") ? std::optional(Crown::TrafficModes::Mode::Whitelist)
                                                                       : std::nullopt;
            RemoteSetting row = *mode;
            row.before = crownRemoteModeKey(modes->current());
            if (!target) {
                applied.unapplied << QStringLiteral("traffic_mode:") + kCrownRemoteUnavailable;
            } else if (modes->current() == *target) {
                applied.rows.prepend(row);
            } else if (QString error; modes->select(*target, &error)) {
                applied.rows.prepend(row);
                modeRestarted = live && model->phase() != Crown::ConnectionModel::Phase::Protected;
            } else {
                MW_show_log(QStringLiteral("[Crown] Remote change %1: the traffic mode not applied: %2").arg(changeId, error));
                applied.unapplied << QStringLiteral("traffic_mode:") + kCrownRemoteUnavailable;
            }
        }

        applied.reloaded = modeRestarted;
        // The switch of the mode restarted with the new settings already.
        if (live && !modeRestarted && result.restartNeeded) applied.reloaded = crownRemoteReconnect();
        return applied;
    }

    // update_subscription: every own subscription is refreshed, as by «Обновить».
    QString crownRemoteUpdateSubscriptions(const QList<int> &ownGroups) {
        int started = 0;
        for (const int gid : ownGroups) {
            const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
            if (group == nullptr || group->archive || group->url.isEmpty()) continue;
            // Its subscription_update carries the trigger "remote" (#103).
            Crown::Telemetry::MarkNextTrigger(gid, QStringLiteral("remote"));
            Subscription::updater()->RefreshGroup(gid, nullptr, Subscription::GroupUpdater::Surface::Log);
            ++started;
        }
        return started > 0 ? kCrownRemoteDone : kCrownRemoteUnavailable;
    }

    // reconnect: done when the settings of the same change restarted the VPN already; never turns it on.
    QString crownRemoteReconnectAction(bool reloaded) {
        if (reloaded) return kCrownRemoteDone;
        if (!crownRemoteLive()) return kCrownRemoteServiceOff;
        return crownRemoteReconnect() ? kCrownRemoteDone : kCrownRemoteServiceOff;
    }

    // select_server: an own server by its exact name, or «Авто», chosen as in «Серверы» (ServerChoice, #40): the choice
    // is stored, a running VPN switches to it; off, the next connection uses it (service_off), the VPN is never turned on.
    QString crownRemoteSelectServer(const QJsonObject &server, const QList<int> &ownGroups, bool *restarted) {
        auto choice = Crown::Servers::Choice::Auto();
        if (!server.value(QLatin1String("auto")).toBool()) {
            int id = -1;
            const QString name = server.value(QLatin1String("name")).toString();
            for (const int gid : ownGroups) {
                const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
                if (group == nullptr || name.isEmpty()) continue;
                for (const int pid : group->Profiles()) {
                    const auto profile = Configs::dataManager->profilesRepo->GetProfile(pid);
                    if (profile != nullptr && profile->name == name) {
                        id = pid;
                        break;
                    }
                }
                if (id >= 0) break;
            }
            if (id < 0) return kCrownRemoteUnavailable;
            choice = Crown::Servers::Choice::Server(id);
        }
        const bool live = crownRemoteLive();
        const auto before = Crown::ConnectionModel::instance()->targetProfile();
        auto *servers = Crown::Servers::ServerChoice::instance();
        if (QString error; !servers->choose(choice, &error)) {
            MW_show_log(QStringLiteral("[Crown] Remote change: the server not chosen: %1").arg(error));
            return kCrownRemoteUnavailable;
        }
        if (!live) return kCrownRemoteServiceOff;
        // choose() restarted the VPN when the target changed.
        *restarted = before == nullptr || before->id != servers->storedTarget();
        return kCrownRemoteDone;
    }

    // send_log: the log as the button collects it (#106), sent with reason remote. Worker thread. The Crown-Log-Id once
    // the core took the log ("" while queued without one); none when it could not go, so a later log_requested tries again.
    std::optional<QString> crownRemoteSendLog(const QString &changeId) {
        auto &shared = crownRemoteShared();
        {
            std::lock_guard lock(shared.mutex);
            if (const auto it = shared.logs.find(changeId); it != shared.logs.end()) return it->second;
        }
        const QByteArray log = Crown::Telemetry::SupportLog::Collect();
        if (log.isEmpty()) return std::nullopt;
        crown::TelemetrySendLogRequest request;
        request.reason = std::string("remote");
        request.log_text = Crown::API::Telemetry::ToBytes(log);
        request.remote_change_id = changeId.toStdString();
        // Queued at once: the core sends it with the next attempt and keeps it until it is delivered.
        request.wait_ms = 0;
        request.profiles.push_back(Crown::Telemetry::SupportLog::Profiles());
        bool ok = false;
        QString error;
        const auto reply = Crown::API::Telemetry::SendLog(::API::defaultClient, &ok, request, &error);
        const QString outcome = QString::fromStdString(reply.outcome.value_or(std::string()));
        if (!ok || (outcome != QLatin1String("sent") && outcome != QLatin1String("queued"))) {
            qWarning() << "crown remote changes: the log for" << changeId << "not sent:" << (ok ? outcome : error);
            return std::nullopt;
        }
        const QString logId = QString::fromStdString(reply.log_id.value_or(std::string()));
        std::lock_guard lock(shared.mutex);
        shared.logs[changeId] = logId;
        // A log_requested read with the change itself is out of date once this log is taken: held back like a retry.
        shared.logTried[changeId] = std::chrono::steady_clock::now();
        return logId;
    }

    bool crownRemoteSendResult(quint64 generation, const crown::TelemetryRemoteChangeResultRequest &request) {
        for (int i = 0; i < kCrownRemoteTries; ++i) {
            bool ok = false;
            QString error;
            Crown::API::Telemetry::RemoteChangeResult(::API::defaultClient, &ok, request, &error);
            if (ok) return true;
            qWarning() << "crown remote changes: result not taken:" << error;
            if (!crownRemoteSleep(generation, 2000)) return false;
        }
        return false;
    }

    // Applies one change and answers it. Worker thread.
    void crownRemoteHandle(quint64 generation, const crown::TelemetryRemoteChange &change) {
        auto &shared = crownRemoteShared();
        const auto parsed = crownRemoteParse(change);
        if (parsed.id.isEmpty()) return;
        std::optional<crown::TelemetryRemoteChangeResultRequest> answered;
        {
            std::lock_guard lock(shared.mutex);
            // Another poll (of an earlier core connection) is applying it right now.
            if (shared.inFlight.count(parsed.id) > 0) return;
            if (const auto it = shared.answered.find(parsed.id); it != shared.answered.end()) answered = it->second;
            shared.inFlight.insert(parsed.id);
        }
        const auto release = qScopeGuard([&shared, id = parsed.id] {
            std::lock_guard lock(shared.mutex);
            shared.inFlight.erase(id);
        });
        if (answered) {
            // Answered before, but the answer did not reach the core: the same result again, nothing applied twice.
            crownRemoteSendResult(generation, *answered);
            return;
        }

        // 1. The claim to disk before anything is applied.
        std::function<bool()> saver;
        {
            std::lock_guard lock(shared.mutex);
            saver = shared.saver;
        }
        if (saver) {
            bool saved = false;
            for (int i = 0; i < kCrownRemoteTries && !saved; ++i) {
                saved = saver();
                if (!saved && !crownRemoteSleep(generation, 1000)) return;
            }
            if (!saved) qWarning() << "crown remote changes: the state was not stored before" << parsed.id << "is applied";
        }
        MW_show_log(QStringLiteral("[Crown] Remote change %1 n=%2 received").arg(parsed.id).arg(parsed.n));

        // The own subscriptions: update_subscription, select_server and the interval need them.
        const auto groups = crownRemoteOnMain([] { return crownRemoteSubscriptionGroups(); });
        if (!groups) return;
        QList<int> ownGroups;
        if (!groups->urls.isEmpty()) {
            bool ok = false;
            const auto own = Crown::API::Telemetry::IsOwn(::API::defaultClient, &ok, groups->urls);
            // Nothing applied yet: unanswered, the change comes again with the next poll, rather than its actions
            // answered unavailable for a passing error.
            if (!ok) {
                qWarning() << "crown remote changes: own subscriptions unknown, later:" << parsed.id;
                return;
            }
            for (qsizetype i = 0; i < groups->ids.size(); ++i) {
                if (own.value(i)) ownGroups << groups->ids.at(i);
            }
        }

        // 2. The settings.
        CrownRemoteApplied applied;
        if (!parsed.settings.isEmpty()) {
            if (!crownRemoteSettle(generation)) return;
            const auto result = crownRemoteOnMain([settings = parsed.settings, ownGroups, id = parsed.id] {
                return crownRemoteApplySettings(settings, ownGroups, id);
            }, generation);
            if (!result) return;
            applied = *result;
        }
        QStringList unapplied = parsed.notRemote + applied.unapplied;

        // 3. The actions, in order.
        std::map<QString, QString> results;
        bool reloaded = applied.reloaded;
        QString logId;
        for (const auto &item : parsed.actions) {
            const auto object = item.toObject();
            const QString action = object.value(QLatin1String("action")).toString();
            QString result = kCrownRemoteUnavailable;
            if (action == QLatin1String("send_log")) {
                const auto sent = crownRemoteSendLog(parsed.id);
                logId = sent.value_or(QString());
                result = sent ? kCrownRemoteDone : kCrownRemoteUnavailable;
            } else if (action == QLatin1String("run_repair")) {
                // «Починка» without its window (#109; RemoteRepair.kt): started, or queued after the run that goes; its
                // outcome goes as repair_run. No runner (no simple window): unavailable.
                // As every action: after a reconnect of the settings or an action before it has settled (a run then would
                // read the VPN as off and Crown's own adapter and proxy as foreign).
                if (!crownRemoteSettle(generation)) return;
                const auto started = crownRemoteOnMain([] {
                    auto *runner = Crown::Repair::RepairRunner::Instance();
                    if (runner == nullptr) return false;
                    runner->startRemote();
                    return true;
                }, generation);
                if (!started) return;
                result = *started ? kCrownRemoteDone : kCrownRemoteUnavailable;
            } else {
                if (!crownRemoteSettle(generation)) return;
                const auto done = crownRemoteOnMain([action, object, ownGroups, reloaded]() -> std::pair<QString, bool> {
                    if (action == QLatin1String("update_subscription")) return {crownRemoteUpdateSubscriptions(ownGroups), false};
                    if (action == QLatin1String("reconnect")) {
                        const QString r = crownRemoteReconnectAction(reloaded);
                        return {r, r == kCrownRemoteDone};
                    }
                    if (action == QLatin1String("select_server")) {
                        bool restarted = false;
                        const QString r = crownRemoteSelectServer(object.value(QLatin1String("server")).toObject(), ownGroups, &restarted);
                        return {r, restarted};
                    }
                    return {kCrownRemoteUnavailable, false};
                }, generation);
                if (!done) return;
                result = done->first;
                reloaded = reloaded || done->second;
            }
            results[action] = result;
        }

        // 4. The result, then the notification.
        QStringList skipped;
        const QString status = crownRemoteOutcome(unapplied, results, &skipped);
        crown::TelemetryRemoteChangeResultRequest request;
        request.change_id = parsed.id.toStdString();
        request.status = status.toStdString();
        // As the core's plan (PR #117): a part the desktop does not have gives the reason not_remote, so the Panel shows why.
        if (!parsed.notRemote.isEmpty()) request.reasons.push_back(kCrownRemoteNotRemote.toStdString());
        for (const auto &s : skipped) request.skipped.push_back(s.left(256).toStdString());
        if (!logId.isEmpty()) request.log_id = logId.toStdString();
        {
            std::lock_guard lock(shared.mutex);
            shared.answered[parsed.id] = request;
        }
        // Applied either way: the notification says what changed on this computer. An undelivered result stays in answered
        // and goes again when the core offers the change once more (its lease runs out); the log says so.
        const bool delivered = crownRemoteSendResult(generation, request);

        const bool notify = crownRemoteNotifies(parsed);
        crownRemoteOnMain([applied, parsed, skipped, status, notify, delivered] {
            MW_show_log(QStringLiteral("[Crown] Remote change %1 n=%2: %3%4%5")
                            .arg(parsed.id)
                            .arg(parsed.n)
                            .arg(status, skipped.isEmpty() ? QString() : QStringLiteral(" skipped=") + skipped.join(QLatin1Char(',')),
                                 delivered ? QString() : QStringLiteral(" (result not delivered, sent again when the core offers the change again)")));
            if (notify) emit Crown::Telemetry::RemoteChanges::instance()->notificationDue(Crown::Telemetry::RemoteChangeText::Lines(applied.rows, parsed.actions, skipped));
            emit Crown::Telemetry::RemoteChanges::instance()->historyChanged();
            return true;
        });
    }

    // The core asks for the log of a change (log_requested) it still waits for: sent until the core takes it, tried at
    // most once a minute (an empty log or a core that keeps refusing it is not collected on every poll).
    void crownRemoteLogRequest(const QString &changeId) {
        if (changeId.isEmpty()) return;
        auto &shared = crownRemoteShared();
        {
            std::lock_guard lock(shared.mutex);
            const auto now = std::chrono::steady_clock::now();
            if (const auto it = shared.logTried.find(changeId); it != shared.logTried.end() && now - it->second < kCrownRemoteLogRetry) return;
            shared.logTried[changeId] = now;
            // The core asks only while it holds no log for the change: one it took before was replaced (#100).
            shared.logs.erase(changeId);
        }
        crownRemoteSendLog(changeId);
    }

    void crownRemotePoll(quint64 generation) {
        qint64 known = 0;
        int retryMs = kCrownRemoteRetryFirstMs;
        while (crownRemoteCurrent(generation)) {
            bool ok = false;
            QString error;
            const auto started = std::chrono::steady_clock::now();
            const auto reply = Crown::API::Telemetry::RemoteChanges(::API::defaultClient, &ok, known, kCrownRemotePollMs, &error);
            if (!crownRemoteCurrent(generation)) return;
            if (!ok) {
                // No core yet, or telemetry not ready (#96, #100) or off: try again later, quietly.
                if (!crownRemoteSleep(generation, retryMs)) return;
                retryMs = std::min(retryMs * 2, kCrownRemoteRetryMaxMs);
                continue;
            }
            retryMs = kCrownRemoteRetryFirstMs;
            known = reply.revision.value_or(0);
            for (const auto &change : reply.changes) {
                if (!crownRemoteCurrent(generation)) return;
                crownRemoteHandle(generation, change);
            }
            if (reply.log_requested.value_or(false)) {
                crownRemoteLogRequest(QString::fromStdString(reply.log_request_change_id.value_or(std::string())));
            }
            // A core that answers at once every time is not polled in a tight loop.
            if (std::chrono::steady_clock::now() - started < 1s && !crownRemoteSleep(generation, 1000)) return;
        }
    }

}

namespace Crown::Telemetry {

    RemoteChanges *RemoteChanges::instance() {
        // Never destroyed: detached workers post to it until the process ends.
        static auto *changes = new RemoteChanges;
        return changes;
    }

    RemoteChanges::RemoteChanges(QObject *parent) : QObject(parent) {}

    void RemoteChanges::SetStateSaver(std::function<bool()> saver) {
        auto &shared = crownRemoteShared();
        std::lock_guard lock(shared.mutex);
        shared.saver = std::move(saver);
    }

    void RemoteChanges::install() {
        auto *client = TelemetryClient::instance();
        SetStateSaver([client] { return client->SaveNow(); });
        // Each core process: the poll of the old one stops at once, and the new one starts only after the core got
        // its stored state (restored()). A change claimed before RestoreState would be lost with the state it
        // replaces, and SaveNow writes nothing for a core that was not restored. The poll stops already when the old
        // core goes away: the client reconnects to the new one before rpcConnected, and a retry of the old poll in
        // between would reach the new core before RestoreState.
        auto *supervisor = Engine::host()->supervisor();
        connect(supervisor, &Engine::CoreSupervisor::stateChanged, this, [this](Engine::CoreState state) {
            if (state != Engine::CoreState::Connected) stop();
        });
        connect(supervisor, &Engine::CoreSupervisor::rpcConnected, this, &RemoteChanges::stop);
        connect(client, &TelemetryClient::restored, this, &RemoteChanges::start);
        connect(qApp, &QCoreApplication::aboutToQuit, this, [] { crownRemoteShared().quitting = true; });
        if (client->isRestored()) QTimer::singleShot(0, this, &RemoteChanges::start);
    }

    void RemoteChanges::start() {
        auto &shared = crownRemoteShared();
        if (shared.quitting) return;
        const quint64 generation = ++shared.generation;
        // Detached: a long poll in flight ends by itself within its timeout and sees it is no longer current.
        std::thread([generation] { crownRemotePoll(generation); }).detach();
    }

    void RemoteChanges::stop() {
        ++crownRemoteShared().generation;
    }

}
