#include "src/crown/servers/ServerCatalog.h"

#include <QCoreApplication>
#include <QDateTime>

#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/entities/Group.h"
#include "include/database/entities/Profile.h"
#include "src/crown/managed/ManagedProfiles.h"
#include "src/crown/servers/Countries.h"
#include "src/crown/servers/CountryFromName.h"
#include "src/crown/servers/ServerRounds.h"
#include "src/crown/servers/WhitelistKeywords.h"
#include "src/crown/subscriptions/NoticeBoard.h"

static_assert(Crown::Servers::LatencyFreshness::kConnectOnly == Configs::kLatencyConnectOnly);
static_assert(Crown::Servers::LatencyFreshness::kInconclusive == Configs::kLatencyInconclusive);

namespace {

    bool crownCatalogListed(const std::shared_ptr<Configs::Profile> &profile) {
        return profile != nullptr && profile->outbound != nullptr && profile->type != QLatin1String("autoselector");
    }

    Crown::Servers::ServerEntry crownCatalogEntry(const Configs::Profile &profile, qint64 now) {
        using namespace Crown::Servers;
        ServerEntry entry;
        entry.id = profile.id;
        entry.groupId = profile.gid;
        const auto own = profile.outbound->name;
        entry.name = CountryFromName::Tidy(own);
        if (entry.name.isEmpty()) entry.name = ServerCatalog::UnnamedServer();
        entry.matchName = profile.outbound->DisplayName();
        entry.latency = LatencyFreshness::Shown(profile.latency, profile.latency_at, now);
        entry.testedAt = profile.latency_at;
        entry.country = CountryFromName::Resolve(own, profile.test_country);
        entry.whitelist = WhitelistKeywords::IsWhitelistServer(own);
        return entry;
    }

}

namespace Crown::Servers::ServerCatalog {

    QString Snapshot::groupName(int groupId) const {
        for (const auto &group : groups) {
            if (group.id == groupId) return group.name;
        }
        return {};
    }

    QString UnnamedServer() {
        return QCoreApplication::translate("Crown::Servers", "Unnamed server");
    }

    Snapshot Load() {
        Snapshot out;
        const auto &groupsRepo = Configs::dataManager->groupsRepo;
        const auto &profilesRepo = Configs::dataManager->profilesRepo;
        const int service = Managed::ServiceGroupId();
        const qint64 now = QDateTime::currentSecsSinceEpoch();
        for (const int gid : groupsRepo->GetGroupsTabOrder()) {
            if (gid == service) continue;
            const auto group = groupsRepo->GetGroup(gid);
            if (group == nullptr || group->archive) continue;
            const bool subscription = !group->url.trimmed().isEmpty();
            out.groups << GroupEntry{group->id, group->name, subscription, group->sub_last_update};
            for (const auto &profile : profilesRepo->GetProfileBatch(group->Profiles())) {
                if (!crownCatalogListed(profile)) continue;
                if (subscription && Subscriptions::IsPlaceholderProfile(*profile)) out.placeholders << crownCatalogEntry(*profile, now);
                else out.servers << crownCatalogEntry(*profile, now);
            }
        }
        out.sections = ServerList::Build(out.groups, out.servers, [](const QString &code) { return Countries::Name(code); });
        return out;
    }

    bool Entry(int profileId, ServerEntry *entry) {
        const auto profile = Configs::dataManager->profilesRepo->GetProfile(profileId);
        if (!crownCatalogListed(profile) || Managed::IsServiceGroup(profile->gid)) return false;
        if (Subscriptions::IsPlaceholderProfile(*profile)) {
            const auto group = Configs::dataManager->groupsRepo->GetGroup(profile->gid);
            if (group != nullptr && !group->url.trimmed().isEmpty()) return false;
        }
        *entry = crownCatalogEntry(*profile, QDateTime::currentSecsSinceEpoch());
        return true;
    }

}
