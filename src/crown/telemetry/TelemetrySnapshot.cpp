#include "src/crown/telemetry/TelemetrySnapshot.h"

#include <QCoreApplication>
#include <QDateTime>
#include <QDir>
#include <QHash>
#include <QPointer>
#include <QtDebug>

#include "include/api/RPC.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/RoutesRepo.h"
#include "include/database/SettingsRepo.h"
#include "include/database/entities/RouteProfile.h"
#include "include/engine/EngineEvents.h"
#include "include/global/Configs.hpp"
#include "include/global/RunningProfiles.hpp"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"
#include "src/crown/autoselector/WarmCutoff.h"
#include "src/crown/modes/TrafficModes.h"
#include "src/crown/telemetry/SettingsSnapshot.h"
#include "src/crown/telemetry/SnapshotQueue.h"

namespace Crown::Telemetry {
    namespace {
        namespace Snap = SettingsSnapshot;

        // A check runs this long after a change, so a burst of writes (a dialog's commit, a subscription update) is one.
        constexpr int kSnapshotSettleMs = 5000;
        // The core is up and the client has told it the device (#103) a few seconds after the start.
        constexpr int kSnapshotFirstMs = 20 * 1000;
        constexpr int kSnapshotRetryMs = 5 * 60 * 1000;
        constexpr int kSnapshotHourMs = 60 * 60 * 1000;
        const QString kSnapshotType = QStringLiteral("settings_snapshot");

        QString snapshotOutbound(int id) {
            switch (id) {
                case Configs::proxyID: return QStringLiteral("proxy");
                case Configs::directID: return QStringLiteral("direct");
                case Configs::blockID: return QStringLiteral("block");
                case Configs::warpBypassID: return QStringLiteral("warp_bypass");
                default: return QStringLiteral("server");
            }
        }

        // The matcher kinds rule uses, never their values (Crown's MATCHERS).
        QStringList snapshotMatchers(const Configs::RouteRule &rule) {
            QStringList out;
            const auto add = [&out](bool used, const char *name) {
                if (used) out.append(QString::fromLatin1(name));
            };
            add(!rule.domain.isEmpty(), "domain");
            add(!rule.domain_suffix.isEmpty(), "domain_suffix");
            add(!rule.domain_keyword.isEmpty(), "domain_keyword");
            add(!rule.domain_regex.isEmpty(), "domain_regex");
            add(!rule.ip_cidr.isEmpty(), "ip_cidr");
            add(rule.ip_is_private, "ip_is_private");
            add(!rule.source_ip_cidr.isEmpty() || rule.source_ip_is_private, "source_ip_cidr");
            add(!rule.port.isEmpty() || !rule.port_range.isEmpty(), "port");
            add(!rule.source_port.isEmpty() || !rule.source_port_range.isEmpty(), "source_port");
            add(!rule.rule_set.isEmpty(), "rule_set");
            add(!rule.package_name.isEmpty(), "package_name");
            add(!rule.process_name.isEmpty() || !rule.process_path.isEmpty() || !rule.process_path_regex.isEmpty(), "process");
            add(!rule.network.isEmpty() || !rule.protocol.isEmpty(), "network");
            add(!rule.wifi_ssid.isEmpty() || !rule.wifi_bssid.isEmpty(), "wifi");
            return out;
        }

        // What the main thread reads for a check; the worker asks the core which URLs are own and builds the snapshot.
        struct SnapshotRaw {
            Configs::SettingsValues values;
            QJsonObject crown;
            // Subscription groups: their URL and their fields, `sub` still empty.
            QList<std::pair<QString, Snap::Group>> groups;
            QHash<int, QString> groupUrls;
            // The routing profile in effect, its source still empty.
            std::optional<Snap::RouteInfo> route;
            int routeId = -1;
            bool routeRaw = false;
            bool routeRemote = false;
            QString routeRemoteUrl;
            int routeSourceGid = -1;
            int smartRouteId = -1;
            int whitelistRouteId = -1;
            // The selected server: none, a managed «Авто», or a profile of the group selectedGid.
            bool selectedExists = false;
            bool selectedAuto = false;
            int selectedGid = -1;
            QString selectedName;
        };

        SnapshotRaw snapshotGather() {
            SnapshotRaw raw;
            const auto *data = Configs::dataManager;
            raw.values = *data->settingsRepo;
            raw.crown = CrownSettings::instance()->values();

            for (const int id : data->groupsRepo->GetAllGroupIds()) {
                const auto group = data->groupsRepo->GetGroup(id);
                if (group == nullptr || group->url.trimmed().isEmpty()) continue;
                raw.groupUrls.insert(id, group->url);
                Snap::Group fields;
                fields.archive = group->archive;
                fields.skipAutoUpdate = group->skip_auto_update;
                fields.autoClearUnavailable = group->auto_clear_unavailable;
                fields.frontProxy = group->front_proxy_id >= 0;
                fields.landingProxy = group->landing_proxy_id >= 0;
                fields.ownRoute = group->route_id >= 0;
                fields.importSubRoute = group->import_sub_route;
                fields.options = group->sub_options.ToJson();
                raw.groups.append({group->url, fields});
            }

            const auto profile = data->profilesRepo->GetProfile(raw.values.remember_id);
            if (profile != nullptr) {
                raw.selectedExists = true;
                raw.selectedAuto = AutoSelector::IsManaged(profile->id);
                raw.selectedGid = profile->gid;
                // Its name, never an address: an unnamed server shows its type.
                raw.selectedName = profile->name.trimmed().isEmpty() ? profile->type : profile->name;
            }

            raw.routeId = profile != nullptr ? Configs::RouteIdFor(profile->gid) : Configs::ResolveRouteId(-1);
            raw.smartRouteId = Crown::TrafficModes::SmartRouteId();
            raw.whitelistRouteId = Crown::TrafficModes::WhitelistRouteId();
            if (const auto route = data->routesRepo->GetRouteProfile(raw.routeId); route != nullptr) {
                Snap::RouteInfo info;
                info.name = route->name;
                info.defaultOutbound = snapshotOutbound(route->defaultOutboundID);
                info.customDns = route->customDns;
                info.autoUpdate = route->autoUpdate;
                for (const auto &rule : route->Rules) {
                    if (rule == nullptr) continue;
                    Snap::RouteRuleInfo item;
                    item.type = Configs::ruleTypeToToken(rule->type);
                    item.disabled = rule->disabled;
                    item.remote = rule->remote;
                    item.action = rule->action;
                    item.outbound = snapshotOutbound(rule->outboundID);
                    item.matchers = snapshotMatchers(*rule);
                    item.ruleSets = rule->rule_set;
                    info.rules.append(item);
                }
                raw.route = info;
                raw.routeRaw = route->isRaw;
                raw.routeRemote = route->isRemote;
                raw.routeRemoteUrl = route->remoteURL;
                raw.routeSourceGid = route->source_gid;
            }
            return raw;
        }

        // The source of the routing profile and the name sent for it (Crown's routeSource). A built-in route sends a fixed
        // token, never its stored name.
        void snapshotRouteSource(Snap::RouteInfo &route, const SnapshotRaw &raw, const QHash<QString, bool> &own) {
            const QString name = route.name;
            route.name.clear();
            if (raw.routeId == raw.smartRouteId && raw.smartRouteId >= 0) {
                route.source = QStringLiteral("builtin");
                route.name = QStringLiteral("smart");
            } else if (raw.routeId == raw.whitelistRouteId && raw.whitelistRouteId >= 0) {
                route.source = QStringLiteral("builtin");
                route.name = QStringLiteral("whitelist");
            } else if (raw.routeRaw) {
                route.source = QStringLiteral("raw");
            } else if (raw.routeSourceGid >= 0) {
                const bool fromOwn = own.value(raw.groupUrls.value(raw.routeSourceGid), false);
                route.source = fromOwn ? QStringLiteral("own") : QStringLiteral("foreign");
                if (fromOwn) route.name = name;
            } else if (raw.routeRemote) {
                const bool fromOwn = own.value(raw.routeRemoteUrl, false);
                route.source = fromOwn ? QStringLiteral("own") : QStringLiteral("remote");
                if (fromOwn) route.name = name;
            } else {
                route.source = QStringLiteral("user");
            }
        }

        // The state this process last kept (an empty one: removed), over the file: the file may fail to be written or removed.
        // Unset until the first change; one check runs at a time.
        std::optional<std::optional<SnapshotQueue::State>> snapWritten;

        // Worker thread: the core's word on telemetry and ownership, the snapshot, the queue. The settings are read on the
        // main thread, and only while telemetry is on. Never throws.
        SnapshotQueue::Outcome snapshotRun(const QString &statePath, QString *note) {
            auto *client = ::API::defaultClient;
            bool ok = false;
            QString error;
            const auto status = Crown::API::Telemetry::Status(client, &ok, &error);
            if (!ok) {
                *note = error;
                return SnapshotQueue::Outcome::Failed;
            }
            if (!status.enabled.value_or(false)) {
                // Off: nothing is remembered, so the first snapshot after it goes on is sent at once.
                SnapshotQueue::Save(statePath, std::nullopt);
                snapWritten.emplace();
                return SnapshotQueue::Outcome::Off;
            }
            SnapshotRaw raw;
            runOnUiThread([&raw] { raw = snapshotGather(); }, true);

            QStringList urls;
            for (const auto &[url, group] : raw.groups) urls.append(url);
            if (!raw.routeRemoteUrl.isEmpty()) urls.append(raw.routeRemoteUrl);
            QHash<QString, bool> own;
            if (!urls.isEmpty()) {
                const auto answers = Crown::API::Telemetry::IsOwn(client, &ok, urls, &error);
                if (!ok) {
                    *note = error;
                    return SnapshotQueue::Outcome::Failed;
                }
                for (qsizetype i = 0; i < urls.size(); ++i) own.insert(urls.at(i), answers.value(i, false));
            }

            Snap::Input input;
            input.throne = Snap::ThroneValues(raw.values);
            input.crown = raw.crown;
            for (const auto &[url, group] : raw.groups) {
                if (!own.value(url, false)) continue;
                const auto sub = Snap::SubHash(url);
                // An own subscription without a shortUuid has no `sub` to file it under.
                if (!sub) continue;
                auto item = group;
                item.sub = *sub;
                input.groups.append(item);
            }
            if (raw.route) {
                auto route = *raw.route;
                snapshotRouteSource(route, raw, own);
                input.route = route;
            }
            input.builtinRuleSet = [](const QString &name) {
                return !Configs::is_rule_set_url(name) && !Configs::rule_set_list_url(name).isEmpty();
            };
            if (!raw.selectedExists) {
                input.selected = Snap::SelectedKind::None;
            } else if (raw.selectedAuto) {
                input.selected = Snap::SelectedKind::Auto;
            } else if (own.value(raw.groupUrls.value(raw.selectedGid), false)) {
                input.selected = Snap::SelectedKind::Own;
                input.selectedName = raw.selectedName;
            } else {
                input.selected = Snap::SelectedKind::Foreign;
            }

            const auto built = Snap::Build(input);
            if (!built) {
                *note = QStringLiteral("over the size limit");
                return SnapshotQueue::Outcome::Failed;
            }
            auto stored = snapWritten ? *snapWritten : SnapshotQueue::Load(statePath);
            const auto outcome = SnapshotQueue::Offer(&stored, built->hash, QDateTime::currentMSecsSinceEpoch(), [&]() -> std::optional<bool> {
                bool recorded = false;
                const bool queued = Crown::API::Telemetry::Record(client, &recorded, kSnapshotType, built->Fields(), &error);
                if (!recorded) return std::nullopt;
                return queued;
            });
            if (outcome == SnapshotQueue::Outcome::Queued || outcome == SnapshotQueue::Outcome::Off) {
                snapWritten = stored;
                // Never the path: it holds the user's name.
                if (!SnapshotQueue::Save(statePath, stored)) *note = QStringLiteral("cannot write the state file");
            }
            if (outcome == SnapshotQueue::Outcome::Failed) *note = error;
            if (note->isEmpty()) *note = built->hash.left(12);
            return outcome;
        }

        const char *snapshotOutcomeName(SnapshotQueue::Outcome outcome) {
            switch (outcome) {
                case SnapshotQueue::Outcome::Queued: return "queued";
                case SnapshotQueue::Outcome::Unchanged: return "unchanged";
                case SnapshotQueue::Outcome::Off: return "off";
                case SnapshotQueue::Outcome::Failed: return "failed";
            }
            return "?";
        }
    } // namespace

    TelemetrySnapshot *TelemetrySnapshot::instance() {
        static auto *snapshot = new TelemetrySnapshot(QCoreApplication::instance());
        return snapshot;
    }

    void TelemetrySnapshot::Install() {
        auto *self = instance();
        self->m_statePath = SnapshotQueue::StatePath(QDir::currentPath());
        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::settingsChanged, self, [self] { self->checkSoon(QStringLiteral("settings")); });
        connect(events, &Engine::EngineEvents::groupsChanged, self, [self] { self->checkSoon(QStringLiteral("groups")); });
        connect(events, &Engine::EngineEvents::routesChanged, self, [self] { self->checkSoon(QStringLiteral("routes")); });
        connect(CrownSettings::instance(), &CrownSettings::changed, self, [self] { self->checkSoon(QStringLiteral("crown settings")); });
        QTimer::singleShot(kSnapshotFirstMs, self, [self] { self->check(QStringLiteral("start")); });
        self->m_hourly.start(kSnapshotRetryMs);
    }

    TelemetrySnapshot::TelemetrySnapshot(QObject *parent) : QObject(parent) {
        m_soon.setSingleShot(true);
        m_soon.setInterval(kSnapshotSettleMs);
        connect(&m_soon, &QTimer::timeout, this, [this] { check(m_soonReason); });
        connect(&m_hourly, &QTimer::timeout, this, [this] { check(QStringLiteral("hourly")); });
    }

    void TelemetrySnapshot::checkSoon(const QString &reason) {
        m_soonReason = reason;
        m_soon.start();
    }

    void TelemetrySnapshot::check(const QString &reason) {
        if (Configs::dataManager == nullptr || ::API::defaultClient == nullptr) return;
        if (m_running) {
            // A change during a check: one more after it, with what is stored by then.
            m_again = true;
            return;
        }
        m_running = true;
        const QString statePath = m_statePath;
        QPointer<TelemetrySnapshot> guard(this);
        runOnNewThread([guard, statePath, reason] {
            QString note;
            const auto outcome = snapshotRun(statePath, &note);
            runOnUiThread([guard, outcome, note, reason] {
                if (guard == nullptr) return;
                guard->m_running = false;
                // Never the snapshot or the URLs: the outcome and the start of the hash, and an unchanged outcome once.
                const int code = static_cast<int>(outcome);
                if (outcome == SnapshotQueue::Outcome::Queued || code != guard->m_lastOutcome) {
                    qInfo().noquote() << "crown telemetry: settings snapshot (" + reason + "):" << snapshotOutcomeName(outcome) << note;
                }
                guard->m_lastOutcome = code;
                // Until telemetry is on (or the core answers), every few minutes: its first snapshot goes soon after.
                const bool on = outcome == SnapshotQueue::Outcome::Queued || outcome == SnapshotQueue::Outcome::Unchanged;
                const int interval = on ? kSnapshotHourMs : kSnapshotRetryMs;
                if (guard->m_hourly.interval() != interval) guard->m_hourly.start(interval);
                if (guard->m_again) {
                    guard->m_again = false;
                    guard->checkSoon(QStringLiteral("changed during a check"));
                }
            });
        });
    }

} // namespace Crown::Telemetry
