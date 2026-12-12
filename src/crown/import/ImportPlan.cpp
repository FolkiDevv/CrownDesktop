#include "src/crown/import/ImportPlan.h"

#include <exception>

#include <QCryptographicHash>
#include <QJsonDocument>
#include <QJsonObject>

#include "include/configs/sub/SubscriptionParser.hpp"
#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/global/Logger.hpp"
#include "src/crown/import/CrownLinks.h"
#include "src/crown/import/ImportText.h"

namespace {

    // A server without its display name: the same server has the same key whatever it is called.
    QByteArray crownPlanServerKey(const Configs::Profile &profile) {
        if (profile.outbound == nullptr) return {};
        QJsonObject json = profile.outbound->ExportToJson();
        json.remove(QStringLiteral("tag"));
        json.remove(QStringLiteral("name"));
        return QCryptographicHash::hash(profile.type.toUtf8() + '|' + QJsonDocument(json).toJson(QJsonDocument::Compact),
                                        QCryptographicHash::Sha256);
    }

    bool crownPlanSubscriptionAdded(const QString &url) {
        const QString wanted = Crown::Import::Text::Normalize(url);
        const auto &groups = Configs::dataManager->groupsRepo;
        for (const int gid : groups->GetAllGroupIds()) {
            const auto group = groups->GetGroup(gid);
            if (group != nullptr && !group->url.isEmpty() && Crown::Import::Text::Normalize(group->url) == wanted) return true;
        }
        return false;
    }

    bool crownPlanServersAdded(const QSet<QByteArray> &keys) {
        const auto &profiles = Configs::dataManager->profilesRepo;
        QSet<QByteArray> missing = keys;
        for (const auto &profile : profiles->GetProfileBatch(profiles->GetAllProfileIds())) {
            if (profile != nullptr) missing.remove(crownPlanServerKey(*profile));
            if (missing.isEmpty()) return true;
        }
        return false;
    }

    Crown::Import::Plan crownPlanOf(const QString &text) {
        using Crown::Import::Plan;
        namespace T = Crown::Import::Text;
        Plan plan;
        plan.text = text.trimmed();
        switch (T::KindOf(plan.text)) {
            case T::Kind::Empty:
                plan.kind = Plan::Kind::Empty;
                return plan;
            case T::Kind::SubscriptionUrl:
                plan.kind = Plan::Kind::Subscription;
                plan.url = plan.text;
                plan.added = crownPlanSubscriptionAdded(plan.url);
                return plan;
            case T::Kind::SubscribeLink: {
                const auto link = Crown::Import::Links::SubscribeLink(plan.text);
                if (!link || !T::IsHttpUrl(link->url)) {
                    plan.kind = Plan::Kind::NotRecognized;
                    return plan;
                }
                plan.kind = Plan::Kind::Subscription;
                plan.url = link->url;
                plan.name = link->name;
                plan.added = crownPlanSubscriptionAdded(plan.url);
                return plan;
            }
            case T::Kind::RouteLink:
                plan.kind = Plan::Kind::Route;
                return plan;
            case T::Kind::Content:
                break;
        }
        QSet<QByteArray> keys;
        bool keyed = true;
        Subscription::ParseText(plan.text, {
            [&](std::shared_ptr<Configs::Profile> profile) {
                if (profile == nullptr) return;
                plan.count++;
                const QByteArray key = crownPlanServerKey(*profile);
                if (key.isEmpty()) keyed = false;
                else keys.insert(key);
            },
            {},
        });
        plan.kind = plan.count > 0 ? Plan::Kind::Servers : Plan::Kind::NotRecognized;
        plan.added = plan.count > 0 && keyed && crownPlanServersAdded(keys);
        return plan;
    }

}

namespace Crown::Import {

    Plan MakePlan(const QString &text) {
        try {
            return crownPlanOf(Links::ToThrone(text));
        } catch (...) {
            // No exception text: it may quote the input, a subscription token included.
            LOG_WARN(QStringLiteral("crown import: reading the text failed"));
        }
        Plan plan;
        plan.kind = Plan::Kind::NotRecognized;
        return plan;
    }

    int MyServersGroup() {
        const auto &groups = Configs::dataManager->groupsRepo;
        for (const int gid : groups->GetGroupsTabOrder()) {
            const auto group = groups->GetGroup(gid);
            if (group != nullptr && group->url.isEmpty() && !group->archive) return gid;
        }
        return -1;
    }

}
