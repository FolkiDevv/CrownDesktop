#include "src/crown/servers/ServerChoice.h"

#include <algorithm>
#include <utility>

#include <QRegularExpression>
#include <QSet>
#include <QtDebug>

#include "include/configs/outbounds/autoselector.h"
#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/entities/Profile.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/stats/autoselector/AutoSelectorMonitor.hpp"
#include "src/crown/CrownSettings.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/managed/ManagedProfiles.h"
#include "src/crown/servers/Countries.h"
#include "src/crown/servers/CountryFromName.h"
#include "src/crown/servers/ServerRounds.h"
#include "src/crown/servers/WhitelistKeywords.h"

namespace {

    const QString kCrownAutoKey = QStringLiteral("servers.auto");
    const QString kCrownCountryKey = QStringLiteral("servers.country");
    const QString kCrownSelectorType = QStringLiteral("autoselector");

    bool crownSameTiers(const QList<Configs::autoSelector::Tier> &a, const QList<Configs::autoSelector::Tier> &b) {
        if (a.size() != b.size()) return false;
        for (int i = 0; i < a.size(); ++i) {
            if (a[i].gid != b[i].gid || a[i].nameFilter != b[i].nameFilter) return false;
        }
        return true;
    }

    // Sets what a managed selector owns; the rest (intervals, tolerance, passive checks…) stays as the classic editor left
    // it until the tuning of stage 2 (#28) owns it too.
    bool crownApplySelector(Configs::Profile &profile, const QList<int> &gids, const QString &nameFilter, const QString &strategy,
                            const QList<Configs::autoSelector::Tier> &tiers) {
        auto *selector = profile.AutoSelector();
        if (selector == nullptr) return false;
        bool changed = false;
        if (selector->gids != gids) {
            selector->gids = gids;
            changed = true;
        }
        if (selector->nameFilter != nameFilter) {
            selector->nameFilter = nameFilter;
            changed = true;
        }
        if (!selector->countryFilter.isEmpty()) {
            selector->countryFilter.clear();
            changed = true;
        }
        if (selector->strategy != strategy) {
            selector->strategy = strategy;
            changed = true;
        }
        if (!crownSameTiers(selector->tiers, tiers)) {
            selector->tiers = tiers;
            changed = true;
        }
        if (changed) {
            // A new membership invalidates the ranked pool; the next start ranks it again.
            selector->pool.clear();
            selector->poolRankedAt = 0;
            selector->pinnedID = -1;
        }
        return changed;
    }

    // «Авто»'s groups: every subscription with servers; without one, the own servers' groups. Empty groups stay out: an
    // empty subscription must not hide the own servers, and no servers at all is no «Авто».
    QList<int> crownAutoGroups(const Crown::Servers::ServerCatalog::Snapshot &snapshot) {
        QSet<int> filled;
        for (const auto &server : snapshot.servers) filled.insert(server.groupId);
        QList<int> subscriptions;
        QList<int> own;
        for (const auto &group : snapshot.groups) {
            if (filled.contains(group.id)) (group.subscription ? subscriptions : own) << group.id;
        }
        return subscriptions.isEmpty() ? own : subscriptions;
    }

}

namespace Crown::Servers {

    const QString ServerChoice::SettingsKey = QStringLiteral("server_choice");

    QString Choice::encode() const {
        switch (kind) {
            case Kind::Auto: return QStringLiteral("auto");
            case Kind::Country: return QStringLiteral("country:%1:%2").arg(groupId).arg(code);
            case Kind::Server: return QStringLiteral("server:%1").arg(serverId);
        }
        return QStringLiteral("auto");
    }

    Choice Choice::Parse(const QString &text) {
        const auto parts = text.split(QLatin1Char(':'));
        bool ok = false;
        if (parts.size() == 3 && parts[0] == QLatin1String("country")) {
            const int gid = parts[1].toInt(&ok);
            const auto code = parts[2].trimmed().toUpper();
            if (ok && gid >= 0 && Countries::IsIso(code)) return Country(gid, code);
        } else if (parts.size() == 2 && parts[0] == QLatin1String("server")) {
            const int id = parts[1].toInt(&ok);
            if (ok && id >= 0) return Server(id);
        }
        return Auto();
    }

    ServerChoice *ServerChoice::instance() {
        // Never destroyed, as ConnectionModel.
        static auto *choice = new ServerChoice;
        return choice;
    }

    ServerChoice::ServerChoice(QObject *parent) : QObject(parent) {
        if (Stats::autoSelectorMonitor != nullptr) {
            // Emitted on the monitor's poll thread: queued to this object's.
            connect(Stats::autoSelectorMonitor, &Stats::AutoSelectorMonitor::updated, this, [this] {
                const auto pick = runningPick();
                const int id = pick != nullptr ? pick->id : -1;
                if (id == m_lastPick) return;
                m_lastPick = id;
                emit runningPickChanged();
            }, Qt::QueuedConnection);
        }
        // The monitor says nothing when a connection ends: the pick is gone then, and the next connection's first one,
        // even the same server, is news.
        connect(Engine::host()->connection(), &Engine::ConnectionManager::connectionStateChanged, this, [this](Engine::ConnectionState state) {
            if (state == Engine::ConnectionState::Running || m_lastPick == -2) return;
            m_lastPick = -2;
            emit runningPickChanged();
        });
    }

    Choice ServerChoice::current() const {
        const auto choice = Choice::Parse(CrownSettings::instance()->stringValue(SettingsKey, QStringLiteral("auto")));
        switch (choice.kind) {
            case Choice::Kind::Server:
                if (Configs::dataManager->profilesRepo->GetProfile(choice.serverId) == nullptr) return Choice::Auto();
                break;
            case Choice::Kind::Country:
                if (Configs::dataManager->groupsRepo->GetGroup(choice.groupId) == nullptr) return Choice::Auto();
                break;
            case Choice::Kind::Auto:
                break;
        }
        return choice;
    }

    void ServerChoice::store(const Choice &choice) {
        CrownSettings::instance()->setValue(SettingsKey, choice.encode());
    }

    int ServerChoice::ensureAuto(const ServerCatalog::Snapshot &snapshot, QString *error, bool *changed) {
        const auto gids = crownAutoGroups(snapshot);
        if (gids.isEmpty()) {
            if (error != nullptr) *error = tr("There are no servers yet.");
            return -1;
        }
        const QList<Configs::autoSelector::Tier> tiers = {{-1, WhitelistKeywords::NotRegex(WhitelistKeywords::Keywords())}};
        Managed::ProfileSpec spec;
        spec.key = kCrownAutoKey;
        spec.type = kCrownSelectorType;
        spec.name = tr("Crown · Auto");
        spec.apply = [gids, tiers](Configs::Profile &profile) {
            return crownApplySelector(profile, gids, {}, QStringLiteral("priority"), tiers);
        };
        QString why;
        const int id = Managed::Ensure(spec, &why, changed);
        if (id < 0 && error != nullptr) *error = tr("Crown could not set up «Auto»: %1").arg(why);
        return id;
    }

    int ServerChoice::ensureCountry(const Choice &choice, const ServerCatalog::Snapshot &snapshot, QString *error, bool *changed) {
        // The selector tells its members apart by name only: a name another server of the group (another country, a
        // server for whitelists) also has would let that server in, so such names are left out.
        QList<ServerEntry> members;
        QStringList others;
        for (const auto &server : snapshot.servers) {
            if (server.groupId != choice.groupId) continue;
            if (!server.whitelist && server.country == choice.code) members << server;
            else others << server.matchName;
        }
        // Best first: if the names do not all fit in one filter, the fastest stay.
        const auto rank = [](const ServerEntry &server) {
            if (server.latency > 0) return std::pair{0, server.latency};
            if (server.latency == LatencyFreshness::kConnectOnly) return std::pair{1, 0};
            if (Configs::Profile::IsUnavailable(server.latency)) return std::pair{3, 0};
            return std::pair{2, 0};
        };
        std::stable_sort(members.begin(), members.end(), [&rank](const ServerEntry &a, const ServerEntry &b) { return rank(a) < rank(b); });
        QStringList chosen;
        for (const auto &server : members) chosen << server.matchName;
        const auto names = ServerList::ExclusiveNames(chosen, others);
        int used = 0;
        auto filter = ServerList::FittingNameFilter(names, &used);
        // The ranking only picks who fits: in ping order the filter would change with every ping round, and each change
        // rewrites the selector (its ranked pool lost, a reconnect on the same choice). The same names compile the same.
        // Only a country cut by the size limit still changes with the pings, as the cut moves.
        auto kept = names.mid(0, used);
        kept.sort();
        if (const auto stable = ServerList::ExactNameFilter(kept); QRegularExpression(stable, QRegularExpression::CaseInsensitiveOption).isValid()) {
            filter = stable;
        }
        if (used == 0) {
            if (error != nullptr) *error = tr("This country has no server Crown can choose from.");
            return -1;
        }
        if (used < names.size()) {
            qWarning() << "crown servers: the country" << choice.code << "keeps the best" << used << "of" << names.size()
                       << "servers: the rest do not fit in the selector's name filter";
        }
        const QList<int> gids = {choice.groupId};
        Managed::ProfileSpec spec;
        spec.key = kCrownCountryKey;
        spec.type = kCrownSelectorType;
        spec.name = tr("Crown · %1").arg(Countries::Name(choice.code));
        spec.apply = [gids, filter](Configs::Profile &profile) {
            return crownApplySelector(profile, gids, filter, QStringLiteral("latency"), {});
        };
        QString why;
        const int id = Managed::Ensure(spec, &why, changed);
        if (id < 0 && error != nullptr) *error = tr("Crown could not set up the country: %1").arg(why);
        return id;
    }

    int ServerChoice::ensure(const Choice &choice, QString *error, bool *changed) {
        if (changed != nullptr) *changed = false;
        switch (choice.kind) {
            case Choice::Kind::Server: {
                const auto profile = Configs::dataManager->profilesRepo->GetProfile(choice.serverId);
                if (profile == nullptr) {
                    if (error != nullptr) *error = tr("The server was deleted.");
                    return -1;
                }
                return profile->id;
            }
            case Choice::Kind::Country: return ensureCountry(choice, ServerCatalog::Load(), error, changed);
            case Choice::Kind::Auto: return ensureAuto(ServerCatalog::Load(), error, changed);
        }
        return -1;
    }

    bool ServerChoice::choose(const Choice &choice, QString *error) {
        bool rewritten = false;
        const int id = ensure(choice, error, &rewritten);
        if (id < 0) return false;
        const bool same = current() == choice;
        store(choice);

        auto *model = ConnectionModel::instance();
        const auto phase = model->phase();
        const bool on = phase == ConnectionModel::Phase::Connecting || phase == ConnectionModel::Phase::Protected ||
                        phase == ConnectionModel::Phase::Reconnecting;
        if (on) {
            // The same choice that already runs or starts, unchanged: nothing to restart. Another country reuses the
            // country selector's id, so a new choice restarts even then; so does a selector ensure() just rewrote (a new
            // subscription for «Авто», an edit in the classic interface put back): the running copy is the old one.
            const auto target = model->targetProfile();
            if (!same || rewritten || target == nullptr || target->id != id) model->reconnect(id);
        } else {
            // Off: the next connect's target, in place of a server «Починка» may have set, and the resume target.
            model->selectServer(id);
        }
        emit changed();
        return true;
    }

    int ServerChoice::prepareTarget() {
        const auto choice = current();
        QString error;
        int id = ensure(choice, &error);
        if (id < 0 && choice.kind != Choice::Kind::Auto) {
            // The chosen country lost its servers: «Авто» takes over, as on Android.
            qInfo() << "crown servers: the choice" << choice.encode() << "cannot run (" << error << "), «Авто» instead";
            store(Choice::Auto());
            id = ensure(Choice::Auto(), &error);
            emit changed();
        }
        return id;
    }

    int ServerChoice::storedTarget() const {
        const auto choice = current();
        switch (choice.kind) {
            case Choice::Kind::Server: return choice.serverId;
            case Choice::Kind::Country: return Managed::StoredId(kCrownCountryKey);
            case Choice::Kind::Auto: return Managed::StoredId(kCrownAutoKey);
        }
        return -1;
    }

    int ServerChoice::autoProfileId() const {
        return Managed::StoredId(kCrownAutoKey);
    }

    int ServerChoice::countryProfileId() const {
        return Managed::StoredId(kCrownCountryKey);
    }

    bool ServerChoice::isManagedSelector(int profileId) const {
        return profileId >= 0 && (profileId == autoProfileId() || profileId == countryProfileId());
    }

    QString ServerChoice::displayName(const std::shared_ptr<Configs::Profile> &profile) const {
        if (profile == nullptr) return {};
        if (profile->id == autoProfileId()) return tr("Auto");
        if (profile->id == countryProfileId()) {
            const auto choice = current();
            if (choice.kind == Choice::Kind::Country) return Countries::Name(choice.code);
        }
        const auto name = CountryFromName::Tidy(profile->outbound != nullptr ? profile->outbound->name : profile->name);
        return name.isEmpty() ? ServerCatalog::UnnamedServer() : name;
    }

    std::shared_ptr<Configs::Profile> ServerChoice::runningPick() const {
        auto *monitor = Stats::autoSelectorMonitor;
        if (monitor == nullptr || !monitor->Active()) return nullptr;
        const auto view = monitor->Snapshot();
        if (!view.valid || view.selectedProfileID < 0 || !isManagedSelector(view.profileID)) return nullptr;
        return Configs::dataManager->profilesRepo->GetProfile(view.selectedProfileID);
    }

    int ServerChoice::autoServerCount(const ServerCatalog::Snapshot &snapshot) const {
        const auto gids = crownAutoGroups(snapshot);
        int count = 0;
        for (const auto &server : snapshot.servers) {
            if (!server.whitelist && gids.contains(server.groupId)) ++count;
        }
        return count;
    }

    QList<ServerChoice::Option> ServerChoice::options() const {
        const auto snapshot = ServerCatalog::Load();
        const auto chosen = current();
        const auto latencyOf = [](int latency) -> std::optional<int> {
            if (latency == 0) return std::nullopt;
            return latency;
        };
        QList<Option> out;
        out << Option{Option::Section::Auto, Choice::Auto(), tr("Auto"), {}, std::nullopt, chosen.kind == Choice::Kind::Auto};
        const bool manySubscriptions = snapshot.sections.subscriptions.size() > 1;
        for (const auto &section : snapshot.sections.subscriptions) {
            for (const auto &row : section.countries) {
                if (row.code.isEmpty()) continue;
                const auto choice = Choice::Country(row.groupId, row.code);
                out << Option{Option::Section::Country, choice, Countries::Flag(row.code) + QLatin1Char(' ') + Countries::Name(row.code),
                              manySubscriptions ? section.group.name : QString(), row.bestLatency(), chosen == choice};
            }
        }
        for (const auto &server : snapshot.sections.mine) {
            const auto choice = Choice::Server(server.id);
            out << Option{Option::Section::Mine, choice, server.name, {}, latencyOf(server.latency), chosen == choice};
        }
        for (const auto &server : snapshot.sections.whitelist) {
            const auto choice = Choice::Server(server.id);
            out << Option{Option::Section::Whitelist, choice, server.name, snapshot.groupName(server.groupId), latencyOf(server.latency),
                          chosen == choice};
        }
        return out;
    }

}
