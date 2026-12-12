#include "src/crown/managed/ManagedProfiles.h"

#include <QCoreApplication>
#include <QJsonObject>
#include <QtDebug>

#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/entities/Group.h"
#include "include/database/entities/Profile.h"
#include "include/engine/services/GroupService.h"
#include "include/engine/services/ProfileService.h"
#include "src/crown/CrownSettings.h"

namespace {

    struct CrownManagedEntry {
        int id = -1;
        QString type;
    };

    CrownManagedEntry crownManagedEntry(const QString &key) {
        const auto object = Crown::CrownSettings::instance()->value(Crown::Managed::ProfilesKey).toObject().value(key).toObject();
        return {object.value(QStringLiteral("id")).toInt(-1), object.value(QStringLiteral("type")).toString()};
    }

    void crownManagedRemember(const QString &key, int id, const QString &type) {
        auto *settings = Crown::CrownSettings::instance();
        auto all = settings->value(Crown::Managed::ProfilesKey).toObject();
        all.insert(key, QJsonObject{{QStringLiteral("id"), id}, {QStringLiteral("type"), type}});
        settings->setValue(Crown::Managed::ProfilesKey, all);
    }

    // The service group, made when missing; -1 with error when it cannot be.
    int crownManagedGroup(QString *error) {
        if (const int gid = Crown::Managed::ServiceGroupId(); gid >= 0) return gid;
        int gid = -1;
        const auto name = QCoreApplication::translate("Crown::Managed", "Crown · service");
        if (auto refusal = Engine::GroupService::Add(Engine::GroupService::NewGroup{.name = name, .autoUpdate = false}, &gid)) {
            if (error != nullptr) *error = refusal->message;
            qWarning() << "crown managed: cannot add the service group:" << refusal->message;
            return -1;
        }
        Crown::CrownSettings::instance()->setValue(Crown::Managed::GroupKey, gid);
        return gid;
    }

}

namespace Crown::Managed {

    const QString ProfilesKey = QStringLiteral("managed_profiles");
    const QString GroupKey = QStringLiteral("managed_group");

    int ServiceGroupId() {
        const int gid = CrownSettings::instance()->value(GroupKey).toInt(-1);
        if (gid < 0) return -1;
        return Configs::dataManager->groupsRepo->GetGroup(gid) != nullptr ? gid : -1;
    }

    bool IsServiceGroup(int groupId) {
        return groupId >= 0 && groupId == ServiceGroupId();
    }

    int StoredId(const QString &key) {
        const auto entry = crownManagedEntry(key);
        if (entry.id < 0) return -1;
        const int gid = ServiceGroupId();
        if (gid < 0) return -1;
        const auto profile = Configs::dataManager->profilesRepo->GetProfile(entry.id);
        if (profile == nullptr || profile->gid != gid || profile->type != entry.type) return -1;
        return entry.id;
    }

    bool IsManaged(int profileId) {
        if (profileId < 0) return false;
        const auto all = CrownSettings::instance()->value(ProfilesKey).toObject();
        for (auto it = all.constBegin(); it != all.constEnd(); ++it) {
            if (it.value().toObject().value(QStringLiteral("id")).toInt(-1) == profileId) return true;
        }
        return false;
    }

    int Ensure(const ProfileSpec &spec, QString *error, bool *changed) {
        if (changed != nullptr) *changed = false;
        const int gid = crownManagedGroup(error);
        if (gid < 0) return -1;

        const auto entry = crownManagedEntry(spec.key);
        std::shared_ptr<Configs::Profile> profile;
        if (entry.id >= 0 && entry.type == spec.type) {
            profile = Configs::dataManager->profilesRepo->GetProfile(entry.id);
            if (profile != nullptr && (profile->gid != gid || profile->type != spec.type || profile->outbound == nullptr)) profile = nullptr;
        }

        if (profile != nullptr) {
            bool edited = false;
            if (profile->outbound->name != spec.name) {
                profile->outbound->name = spec.name;
                profile->name = spec.name;
                edited = true;
            }
            if (spec.apply && spec.apply(*profile)) edited = true;
            if (edited) {
                if (auto refusal = Engine::ProfileService::Save({profile})) {
                    if (error != nullptr) *error = refusal->message;
                    qWarning() << "crown managed: cannot restore" << spec.key << refusal->message;
                    return -1;
                }
                qInfo() << "crown managed: restored" << spec.key << "profile" << profile->id;
                if (changed != nullptr) *changed = true;
            }
            return profile->id;
        }

        // Gone, moved out or retyped in the classic interface: a new one in the service group.
        auto created = Configs::ProfilesRepo::NewProfile(spec.type);
        if (created == nullptr || created->outbound == nullptr) {
            if (error != nullptr) *error = QStringLiteral("Unknown profile type %1").arg(spec.type);
            return -1;
        }
        created->outbound->name = spec.name;
        created->name = spec.name;
        if (spec.apply) spec.apply(*created);
        if (auto refusal = Engine::ProfileService::Add(created, gid)) {
            if (error != nullptr) *error = refusal->message;
            qWarning() << "crown managed: cannot add" << spec.key << refusal->message;
            return -1;
        }
        crownManagedRemember(spec.key, created->id, spec.type);
        if (changed != nullptr) *changed = true;
        qInfo() << "crown managed: made" << spec.key << "profile" << created->id;
        return created->id;
    }

}
