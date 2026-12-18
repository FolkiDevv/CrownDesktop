#include "src/crown/modes/TrafficModes.h"

#include <QCoreApplication>
#include <QCryptographicHash>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QTimer>
#include <QtDebug>

#include "include/configs/ProcessRules.h"
#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/RoutesRepo.h"
#include "include/database/entities/Group.h"
#include "include/database/entities/Profile.h"
#include "include/database/entities/RouteProfile.h"
#include "include/engine/EditLocks.h"
#include "include/engine/EngineEvents.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/engine/services/GroupService.h"
#include "include/global/RunningProfiles.hpp"
#include "include/global/Utils.hpp"
#include "src/crown/CheckConfig.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/AutoMode.h"
#include "src/crown/modes/ManagedRoutes.h"
#include "src/crown/modes/SmartRoute.h"
#include "src/crown/routing/RoutingSettings.h"
#include "src/crown/servers/ServerChoice.h"

namespace {

    const QString kCrownModeAuto = QStringLiteral("auto");
    const QString kCrownModeSmart = QStringLiteral("smart");
    const QString kCrownModeWhitelist = QStringLiteral("whitelist");

    QString crownSmartRouteName() {
        return QCoreApplication::translate("Crown::TrafficModes", "Crown · Standard");
    }

    QString crownWhitelistRouteName() {
        return QCoreApplication::translate("Crown::TrafficModes", "Crown · Whitelists");
    }

    // «Белые списки» as Crown for Android builds it (TrafficModes.whitelistRules): DNS into the DNS module, private
    // networks direct, everything else through the proxy. Its own DNS keeps remote lookups in the tunnel and resolves
    // the server addresses with the whitelisted DNS servers of the «Конфигурация проверок»; the global DNS settings
    // stay as they are. Built through the share format, as «Умный» is, so both compare the same way.
    std::shared_ptr<Configs::RouteProfile> crownWhitelistTemplate() {
        const QJsonArray rules{
            QJsonObject{{"type", "custom"}, {"name", "Route DNS"}, {"action", "hijack-dns"}, {"protocol", "dns"}},
            QJsonObject{{"type", "custom"}, {"name", "Private networks"}, {"action", "route"}, {"ip_is_private", true}, {"outbound", "direct"}},
        };
        const QJsonObject share{
            {"kind", "throne-route-profile"},
            {"v", 1},
            {"name", crownWhitelistRouteName()},
            {"default_outbound", "proxy"},
            {"rules", rules},
        };
        QString fatal;
        QString warnings;
        bool wasOldArray = false;
        auto profile = Configs::RouteProfile::FromShareInput(QString::fromUtf8(QJsonDocument(share).toJson(QJsonDocument::Compact)),
                                                             &fatal, &warnings, &wasOldArray, false);
        if (profile == nullptr) {
            qWarning() << "crown traffic modes: cannot build the whitelist routing profile:" << fatal;
            return nullptr;
        }
        profile->id = -1;
        auto dns = Configs::RouteDns::Global();
        if (const auto &whitelistDns = Crown::CheckConfig::WhitelistDns(); !whitelistDns.isEmpty()) dns.direct_dns = whitelistDns.join(", ");
        dns.dns_final_out = QStringLiteral("remote");
        profile->customDns = true;
        profile->dns = dns;
        return profile;
    }

    // The digest of the content of «Умный» Crown wrote last (crownSmartTemplate). A profile that still has it was not changed
    // in the classic interface, so a new list of services, a new Bypass_Russia or a change made while Crown was closed
    // may rewrite it without asking.
    const QString kCrownSmartTemplateKey = QStringLiteral("routing_smart_template");

    QString crownSmartDigest(const Configs::RouteProfile &profile) {
        return QString::fromLatin1(QCryptographicHash::hash(Crown::ManagedRoutes::Fingerprint(profile), QCryptographicHash::Sha256).toHex());
    }

    // «Умный» (#163): Bypass_Russia with «Свои правила» and the «Сервисы маршрутизации» put in (Routing::ComposeRules),
    // built through the share format as the whitelist profile is. nullptr with *error when the link of Bypass_Russia does
    // not parse; Bypass_Russia alone when the additions do not (the mode keeps working). *note: what to log when this
    // template is written, empty when all went in.
    std::shared_ptr<Configs::RouteProfile> crownSmartTemplate(QString *error, QString *note = nullptr) {
        auto base = Crown::SmartRoute::Parse(Crown::SmartRoute::CurrentLink(), crownSmartRouteName(), error);
        if (base == nullptr) return nullptr;
        QJsonArray baseRules;
        for (const auto &rule : std::as_const(base->Rules)) {
            if (const auto json = rule->to_share_json(); !json.isEmpty()) baseRules << json;
        }
        const Crown::Routing::ComposeHooks hooks{
            [](const QString &name) { return !Configs::rule_set_list_url(name).isEmpty(); },
            [](const QString &path) { return Crown::Routing::RoutingSettings::ProgramPattern(path); },
        };
        const auto *routing = Crown::Routing::RoutingSettings::instance();
        const QJsonObject share{
            {"kind", "throne-route-profile"},
            {"v", 1},
            {"name", crownSmartRouteName()},
            {"default_outbound", "proxy"},
            {"rules", Crown::Routing::ComposeRules(baseRules, routing->services(), routing->choices(), routing->ownRules(), hooks)},
        };
        QString fatal;
        QString warnings;
        bool wasOldArray = false;
        auto profile = Configs::RouteProfile::FromShareInput(QString::fromUtf8(QJsonDocument(share).toJson(QJsonDocument::Compact)),
                                                             &fatal, &warnings, &wasOldArray, false);
        if (profile == nullptr) {
            if (note != nullptr) *note = QStringLiteral("[Crown] Services and own rules left out of the smart mode: %1").arg(fatal);
            return base;
        }
        // A value the core cannot match is dropped with a warning; the others only warn (a path in another letter case).
        // The count only: the values are the user's programs and sites.
        if (const auto count = warnings.trimmed().split(u'\n', Qt::SkipEmptyParts).size(); count > 0 && note != nullptr) {
            *note = QStringLiteral("[Crown] Services and own rules of the smart mode: %1 warnings, values left out or adjusted").arg(count);
        }
        profile->id = -1;
        return profile;
    }

    Crown::ManagedRoutes::Ensured crownEnsureSmart() {
        QString error;
        QString note;
        const auto desired = crownSmartTemplate(&error, &note);
        if (desired == nullptr) {
            qWarning() << "crown traffic modes: the smart routing profile does not parse:" << error;
            return {-1, false, QCoreApplication::translate("Crown::TrafficModes", "The routing profile of Standard mode is damaged.")};
        }
        const auto ensured = Crown::ManagedRoutes::Ensure(Crown::TrafficModes::SmartRouteKey, *desired);
        if (ensured.id >= 0) Crown::CrownSettings::instance()->setValue(kCrownSmartTemplateKey, crownSmartDigest(*desired));
        if (ensured.changed && !note.isEmpty()) MW_show_log(note);
        return ensured;
    }

    // Whether the profile of «Умный» is as Crown wrote it last. One written before #163 has no digest: it is the bare
    // Bypass_Russia of the current link.
    bool crownSmartUntouched(const Configs::RouteProfile &existing) {
        const QString stored = Crown::CrownSettings::instance()->stringValue(kCrownSmartTemplateKey, {});
        if (!stored.isEmpty()) return crownSmartDigest(existing) == stored;
        const auto bare = Crown::SmartRoute::Parse(Crown::SmartRoute::CurrentLink(), crownSmartRouteName(), nullptr);
        return bare != nullptr && Crown::ManagedRoutes::Fingerprint(*bare) == Crown::ManagedRoutes::Fingerprint(existing);
    }

    Crown::ManagedRoutes::Ensured crownEnsureWhitelist() {
        const auto desired = crownWhitelistTemplate();
        if (desired == nullptr) {
            return {-1, false, QCoreApplication::translate("Crown::TrafficModes", "The routing profile of the whitelist mode is damaged.")};
        }
        return Crown::ManagedRoutes::Ensure(Crown::TrafficModes::WhitelistRouteKey, *desired);
    }

}

namespace Crown {

    const QString TrafficModes::ModeKey = QStringLiteral("traffic_mode");
    const QString TrafficModes::SmartRouteKey = QStringLiteral("managed_route_smart");
    const QString TrafficModes::WhitelistRouteKey = QStringLiteral("managed_route_whitelist");

    TrafficModes *TrafficModes::instance() {
        // Never destroyed: the engine it listens to outlives the app object too.
        static auto *modes = new TrafficModes;
        return modes;
    }

    TrafficModes::TrafficModes(QObject *parent) : QObject(parent) {
        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::routesChanged, this, &TrafficModes::refresh);
        connect(events, &Engine::EngineEvents::groupsChanged, this, &TrafficModes::refresh);
        connect(events, &Engine::EngineEvents::settingsChanged, this, [this] { refresh(); });
        // A routing profile chosen in the classic interface's menu reports nothing else.
        connect(Engine::host()->connection(), &Engine::ConnectionManager::statusChanged, this, &TrafficModes::refresh);
        connect(ConnectionModel::instance(), &ConnectionModel::targetChanged, this, &TrafficModes::refresh);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &TrafficModes::refresh);
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == ModeKey || key == SmartRouteKey || key == WhitelistRouteKey) refresh();
        });
        refresh();
        // After the window is built: a first start applies «Умный», which may log and save.
        QTimer::singleShot(0, this, &TrafficModes::start);
    }

    void TrafficModes::start() {
        SmartRoute::UpdateIfDue(this, [this](const QString &) { syncSmartRoute(); });
        applyFirstMode();
        // A profile from before #163, or crown.json changed while Crown was closed.
        syncSmartRoute();
    }

    bool TrafficModes::Busy() {
        const auto phase = ConnectionModel::instance()->phase();
        return phase == ConnectionModel::Phase::Connecting || phase == ConnectionModel::Phase::Reconnecting ||
               phase == ConnectionModel::Phase::Disconnecting;
    }

    bool TrafficModes::Untouched() {
        // Throne's fresh database holds one routing profile, its default chain as created (Configs.cpp), and no group
        // has a routing profile of its own.
        auto *routes = Configs::dataManager->routesRepo.get();
        const auto ids = routes->GetAllRouteProfileIds();
        if (ids.size() > 1) return false;
        if (ids.size() == 1) {
            const auto only = routes->GetRouteProfile(ids.first());
            if (only == nullptr || !only->endpointProfileIDs.isEmpty()) return false;
            // By content: a renamed default chain still routes as the default one.
            auto fresh = Configs::RouteProfile::GetDefaultChain();
            fresh->name = only->name;
            if (ManagedRoutes::Fingerprint(*only) != ManagedRoutes::Fingerprint(*fresh)) return false;
        }
        for (const int gid : Configs::dataManager->groupsRepo->GetGroupsTabOrder()) {
            const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
            if (group != nullptr && group->route_id >= 0) return false;
        }
        return true;
    }

    void TrafficModes::applyFirstMode() {
        if (!CrownSettings::instance()->value(ModeKey).isUndefined()) return;
        // Routing the user set up in the classic interface before Crown chose a mode stays «Свои правила».
        if (!Untouched()) {
            MW_show_log(QStringLiteral("[Crown] Routing profiles of the classic interface found: the traffic mode stays as it is"));
            CrownSettings::instance()->setValue(ModeKey, QStringLiteral("custom"));
            return;
        }
        // A connection on start may be on its way: choose once it settled.
        if (Busy()) {
            auto *once = new QObject(this);
            connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, once, [this, once] {
                if (Busy()) return;
                once->deleteLater();
                applyFirstMode();
            });
            return;
        }
        // «Авто» is the default mode (traffic-modes «Набор режимов трафика»).
        QString error;
        if (!select(Mode::Auto, &error)) MW_show_log(QStringLiteral("[Crown] Could not set up the auto mode: %1").arg(error));
    }

    void TrafficModes::syncSmartRoute() {
        const int id = SmartRouteId();
        if (id < 0) return;
        const auto existing = Configs::dataManager->routesRepo->GetRouteProfile(id);
        if (existing == nullptr) return;
        QString error;
        const auto desired = crownSmartTemplate(&error);
        if (desired == nullptr) return;
        if (ManagedRoutes::Fingerprint(*existing) == ManagedRoutes::Fingerprint(*desired)) {
            CrownSettings::instance()->setValue(kCrownSmartTemplateKey, crownSmartDigest(*desired));
            return;
        }
        // A profile edited in the classic interface stays as it is until the user applies a mode again.
        if (!crownSmartUntouched(*existing)) return;
        // Saved now, in effect from the next connection: a running core keeps its config.
        if (const auto ensured = crownEnsureSmart(); ensured.id < 0) {
            MW_show_log(QStringLiteral("[Crown] The new smart mode routing profile waits for the next application of the mode: %1").arg(ensured.error));
        }
    }

    bool TrafficModes::applyRouting(QString *error) {
        refresh();
        // «Белые списки» and «Свои правила» do not run on «Умный»: its profile follows, without a reconnection, if untouched.
        if (m_current != Mode::Auto && m_current != Mode::Smart) {
            syncSmartRoute();
            return true;
        }
        auto *model = ConnectionModel::instance();
        // A start in flight may have built its config already: applied once it settled, with a reconnection if it runs.
        if (Busy()) {
            if (m_routingPending) return true;
            m_routingPending = true;
            auto *once = new QObject(this);
            connect(model, &ConnectionModel::phaseChanged, once, [this, once] {
                if (Busy()) return;
                once->deleteLater();
                m_routingPending = false;
                if (QString why; !applyRouting(&why)) {
                    MW_show_log(QStringLiteral("[Crown] The routing change waits for the next application of the mode: %1").arg(why));
                }
            });
            return true;
        }
        if (Engine::IsBeingEdited(Engine::EditTarget::Routes)) {
            if (error != nullptr) *error = tr("Close the routing settings of the classic interface first, then choose the mode again.");
            return false;
        }
        const auto ensured = crownEnsureSmart();
        if (ensured.id < 0) {
            if (error != nullptr) *error = ensured.error;
            return false;
        }
        // New content of the routing profile in effect: the running config is stale, as on a change of the mode.
        if (const auto running = model->targetProfile(); ensured.changed && model->phase() == ConnectionModel::Phase::Protected && running != nullptr) {
            model->reconnect(running->id);
        }
        return true;
    }

    QList<TrafficModes::Option> TrafficModes::options() const {
        return {
            {Mode::Auto, title(Mode::Auto), description(Mode::Auto)},
            {Mode::Smart, title(Mode::Smart), description(Mode::Smart)},
            {Mode::Whitelist, title(Mode::Whitelist), description(Mode::Whitelist)},
        };
    }

    QString TrafficModes::title(Mode mode) {
        switch (mode) {
            case Mode::Auto: return tr("Intelligence");
            case Mode::Smart: return tr("Standard");
            case Mode::Whitelist: return tr("Whitelists");
            case Mode::Custom: return tr("Own rules");
        }
        return {};
    }

    QString TrafficModes::description(Mode mode) {
        switch (mode) {
            case Mode::Auto: return tr("«Standard» on an ordinary network, «Whitelists» where they are found. Switches by itself.");
            case Mode::Smart: return tr("Russian sites go direct, the rest through the VPN.");
            case Mode::Whitelist: return tr("Everything through the VPN except the local network. For networks where only allowed sites open.");
            case Mode::Custom: return tr("Your own rules from the classic interface are in effect now. Choose a mode to go back to it.");
        }
        return {};
    }

    TrafficModes::Mode TrafficModes::Resolve(int effectiveRouteId, int smartRouteId, int whitelistRouteId, bool autoChosen) {
        if (effectiveRouteId >= 0 && effectiveRouteId == smartRouteId) return autoChosen ? Mode::Auto : Mode::Smart;
        if (effectiveRouteId >= 0 && effectiveRouteId == whitelistRouteId) return Mode::Whitelist;
        return Mode::Custom;
    }

    void TrafficModes::refresh() {
        // The routing profile the server Crown would run is built with: its group's own one, else the global choice.
        const auto target = ConnectionModel::instance()->targetProfile();
        const int effective = target != nullptr ? Configs::RouteIdFor(target->gid) : Configs::dataManager->settingsRepo->current_route_id;
        const bool autoChosen = CrownSettings::instance()->value(ModeKey).toString() == kCrownModeAuto;
        const Mode next = Resolve(effective, SmartRouteId(), WhitelistRouteId(), autoChosen);
        if (next == m_current) return;
        m_current = next;
        emit changed();
    }

    int TrafficModes::SmartRouteId() {
        return ManagedRoutes::Id(SmartRouteKey);
    }

    int TrafficModes::WhitelistRouteId() {
        return ManagedRoutes::Id(WhitelistRouteKey);
    }

    int TrafficModes::EnsureSmartRoute(QString *error) {
        const auto ensured = crownEnsureSmart();
        if (ensured.id < 0 && error != nullptr) *error = ensured.error;
        return ensured.id;
    }

    int TrafficModes::EnsureWhitelistRoute(QString *error) {
        const auto ensured = crownEnsureWhitelist();
        if (ensured.id < 0 && error != nullptr) *error = ensured.error;
        return ensured.id;
    }

    bool TrafficModes::select(Mode mode, QString *error, bool replaceWhitelistServer) {
        const auto fail = [this, error](const QString &why) {
            if (error != nullptr) *error = why;
            refresh();
            return false;
        };
        // The core gets the new mode (AutoMode) and, for «Авто» or a configuration for whitelists, checks the network.
        const auto done = [this, mode] {
            refresh();
            AutoMode::instance()->afterChoice(mode == Mode::Auto);
            return true;
        };
        if (mode == Mode::Custom) return fail(tr("Own rules are set in the classic interface."));

        auto *model = ConnectionModel::instance();
        // A start or stop in flight may have built its config already, and chooseRoute would not restart it.
        if (Busy()) return fail(tr("Wait until the connection is set up or stopped, then choose the mode."));
        const auto target = model->targetProfile();
        auto group = target != nullptr ? Configs::dataManager->groupsRepo->GetGroup(target->gid) : nullptr;
        const bool ownGroupRoute = group != nullptr && group->route_id >= 0 && Configs::dataManager->routesRepo->HasRouteProfile(group->route_id);
        // Checked before anything changes: the open editors write the routing profiles and the group back on OK, and
        // chooseRoute refuses while the routing settings are open.
        if (Engine::IsBeingEdited(Engine::EditTarget::Routes)) return fail(tr("Close the routing settings of the classic interface first."));
        if (ownGroupRoute && Engine::IsBeingEdited(Engine::EditTarget::Group, group->id)) {
            return fail(tr("Close the group settings of the classic interface first."));
        }

        // «Авто» runs on the routing profile of «Умный»: its config carries the whitelist rules for the core to switch to.
        const auto ensured = mode == Mode::Whitelist ? crownEnsureWhitelist() : crownEnsureSmart();
        if (ensured.id < 0) return fail(ensured.error);

        // The server group's own routing profile would win over the mode's.
        bool groupChanged = false;
        if (ownGroupRoute && group->route_id != ensured.id) {
            group->route_id = -1;
            if (const auto saveError = Engine::GroupService::Save(group)) return fail(saveError->message);
            groupChanged = true;
            MW_show_log(QStringLiteral("[Crown] The group \"%1\" follows the traffic mode instead of its own routing profile").arg(group->name));
        }

        // The choice «Авто» runs another managed selector in the new mode (#32): «Авто · белые списки» in «Белые
        // списки», «Авто» in the others. It is swapped with the routing, in the same reconnection.
        const auto targetNow = model->targetProfile();
        auto *servers = Servers::ServerChoice::instance();
        const int autoTarget = targetNow != nullptr && servers->isAutoSelector(targetNow->id) ? servers->autoTargetForMode(mode == Mode::Whitelist, targetNow->id) : -1;
        const bool swapSelector = autoTarget >= 0 && autoTarget != targetNow->id;
        // The hint outside the whitelist zone: a plain server for whitelists gives way to the choice «Авто».
        const bool replaceServer = replaceWhitelistServer && AutoMode::PlainWhitelistServer(targetNow);

        CrownSettings::instance()->setValue(ModeKey, mode == Mode::Auto    ? kCrownModeAuto
                                                     : mode == Mode::Smart ? kCrownModeSmart
                                                                           : kCrownModeWhitelist);

        // A new routing profile means a new core config, so a running VPN reconnects («Переподключение…»). «Авто» ↔ «Умный»
        // keep the routing profile: the running core switches its clash mode (#22) once AutoMode sends it the new mode.
        const bool live = model->phase() == ConnectionModel::Phase::Protected;
        bool restarted = false;
        bool switched = false;
        if (swapSelector || replaceServer) {
            // chooseRoute would restart the old selector: the routing is saved as it saves it, and the new selector
            // starts with it (selectServer reconnects while on and is the next target while off).
            if (auto &settings = Configs::dataManager->settingsRepo; settings->current_route_id != ensured.id) {
                settings->current_route_id = ensured.id;
                settings->Save();
            }
            if (replaceServer) {
                // The managed «Авто» of the new routing (#32), in the same reconnection while on.
                if (QString chooseError; !servers->choose(Servers::Choice::Auto(), &chooseError)) return fail(chooseError);
            } else {
                model->selectServer(autoTarget);
            }
            return done();
        }
        if (Configs::dataManager->settingsRepo->current_route_id != ensured.id) {
            const int routeId = ensured.id;
            restarted = model->reconnectThrough([routeId](quint64 serial) {
                return Engine::host()->connection()->chooseRoute(routeId, false, serial);
            });
            if (Configs::dataManager->settingsRepo->current_route_id != ensured.id) return fail(tr("Could not switch the routing profile."));
            switched = true;
        }
        // A switch the engine did not restart for, the same routing profile with new content, or the group without its own
        // one: the running config is stale.
        // Read again: saving the group and the profile emits engine signals before this point.
        if (const auto running = model->targetProfile(); !restarted && live && running != nullptr && (switched || ensured.changed || groupChanged)) {
            model->reconnect(running->id);
        }
        return done();
    }

}
