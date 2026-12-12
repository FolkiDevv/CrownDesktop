#include "src/crown/modes/ManagedRoutes.h"

#include <QCoreApplication>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>

#include "include/database/DatabaseManager.h"
#include "include/database/RoutesRepo.h"
#include "include/database/entities/RouteProfile.h"
#include "include/engine/EditLocks.h"
#include "include/engine/services/RouteService.h"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"

namespace {

    int crownManagedRouteStoredId(const QString &key) {
        const auto value = Crown::CrownSettings::instance()->value(key);
        return value.isDouble() ? value.toInt(-1) : -1;
    }

}

namespace Crown::ManagedRoutes {

    QByteArray Fingerprint(const Configs::RouteProfile &profile) {
        QJsonArray rules;
        for (const auto &rule : profile.Rules) rules << rule->to_share_json();
        const auto dns = profile.ActiveDns();
        const QJsonObject object{
            {"name", profile.name},
            {"default", profile.defaultOutboundID},
            {"raw", profile.isRaw},
            {"rawRoute", profile.rawRoute},
            {"rules", rules},
            {"dns", dns ? QJsonValue(dns->ToJson()) : QJsonValue()},
        };
        return QJsonDocument(object).toJson(QJsonDocument::Compact);
    }

    int Id(const QString &key) {
        const int id = crownManagedRouteStoredId(key);
        return id >= 0 && Configs::dataManager->routesRepo->HasRouteProfile(id) ? id : -1;
    }

    Ensured Ensure(const QString &key, const Configs::RouteProfile &desired) {
        auto *routes = Configs::dataManager->routesRepo.get();
        const int stored = crownManagedRouteStoredId(key);
        const auto existing = stored >= 0 ? routes->GetRouteProfile(stored) : nullptr;
        if (existing != nullptr && Fingerprint(*existing) == Fingerprint(desired)) return {stored, false, {}};

        // The routing settings window writes every profile back on OK, which would undo this.
        if (Engine::IsBeingEdited(Engine::EditTarget::Routes)) {
            return {-1, false, QCoreApplication::translate("Crown::ManagedRoutes", "Close the routing settings of the classic interface first.")};
        }

        if (existing == nullptr) {
            auto created = std::make_shared<Configs::RouteProfile>(desired);
            created->id = -1;
            if (const auto error = Engine::RouteService::Add(created); error.has_value() || created->id < 0) {
                return {-1, false, QCoreApplication::translate("Crown::ManagedRoutes", "Could not create the routing profile \"%1\".").arg(desired.name)};
            }
            CrownSettings::instance()->setValue(key, created->id);
            MW_show_log(QStringLiteral("[Crown] Created the routing profile \"%1\" (%2)").arg(created->name).arg(created->id));
            return {created->id, true, {}};
        }

        // A copy, as the window's editors do: the live profile changes only once the save went through.
        auto restored = std::make_shared<Configs::RouteProfile>(*existing);
        const Configs::RouteProfile fresh(desired);
        restored->name = fresh.name;
        restored->Rules = fresh.Rules;
        restored->defaultOutboundID = fresh.defaultOutboundID;
        restored->isRaw = fresh.isRaw;
        restored->rawRoute = fresh.rawRoute;
        restored->preventModifications = false;
        restored->customDns = fresh.customDns;
        restored->dns = fresh.dns;
        restored->endpointProfileIDs.clear();
        restored->innerHopEndpointIDs.clear();
        if (const auto error = Engine::RouteService::Save(restored)) {
            return {-1, false, QCoreApplication::translate("Crown::ManagedRoutes", "Could not restore the routing profile \"%1\".").arg(desired.name)};
        }
        MW_show_log(QStringLiteral("[Crown] Restored the routing profile \"%1\" (%2)").arg(restored->name).arg(restored->id));
        return {restored->id, true, {}};
    }

}
