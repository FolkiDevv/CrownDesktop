#include "src/crown/servers/ServerChoice.h"

#include <algorithm>
#include <utility>

#include <QJsonObject>
#include <QRegularExpression>
#include <QSet>
#include <QTimer>
#include <QtDebug>

#include "include/configs/outbounds/autoselector.h"
#include "include/database/DatabaseManager.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/SettingsRepo.h"
#include "include/database/entities/Profile.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/stats/autoselector/AutoSelectorMonitor.hpp"
#include "include/engine/EngineEvents.h"
#include "src/crown/CheckConfig.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/autoselector/WarmCutoff.h"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/managed/ManagedProfiles.h"
#include "src/crown/modes/AutoMode.h"
#include "src/crown/modes/TrafficModes.h"
#include "src/crown/servers/Countries.h"
#include "src/crown/autoselector/OwnSelector.h"
#include "src/crown/servers/CountryFromName.h"
#include "src/crown/servers/ServerRounds.h"
#include "src/crown/servers/WhitelistKeywords.h"

namespace {

    const QString kCrownAutoKey = QStringLiteral("servers.auto");
    const QString kCrownAutoWhitelistKey = QStringLiteral("servers.auto_whitelist");
    const QString kCrownCountryKey = QString::fromLatin1(Crown::AutoSelector::kCountryProfileKey);
    const QString kCrownSelectorType = QStringLiteral("autoselector");

    // CrownSettings: per managed «Авто» key, the profile id whose check settings were last moved and to which version
    // ({"servers.auto": {"id": 12, "version": 1}}). Crown for Android's ManagedAuto.TUNING_VERSION and "_tuning" keys.
    const QString kCrownAutoTuningKey = QStringLiteral("managed_auto_tuning");
    // Raised when the check settings a managed «Авто» is moved to change; each selector is moved once per version, so a
    // value the user sets in the classic interface afterwards stays.
    constexpr int kCrownAutoTuningVersion = 1;

    // Whether the managed «Авто» under key still needs its check settings moved: a new profile (no id yet), or one made
    // before this version (by #40, or by an older build) or put back under another id.
    bool crownAutoNeedsTuning(const QString &key, int profileId) {
        if (profileId < 0) return true;
        const auto tuned = Crown::CrownSettings::instance()->value(kCrownAutoTuningKey).toObject().value(key).toObject();
        return tuned.value(QStringLiteral("id")).toInt(-1) != profileId ||
               tuned.value(QStringLiteral("version")).toInt(0) < kCrownAutoTuningVersion;
    }

    void crownAutoTuned(const QString &key, int profileId) {
        auto *settings = Crown::CrownSettings::instance();
        auto all = settings->value(kCrownAutoTuningKey).toObject();
        all.insert(key, QJsonObject{{QStringLiteral("id"), profileId}, {QStringLiteral("version"), kCrownAutoTuningVersion}});
        settings->setValue(kCrownAutoTuningKey, all);
    }

    bool crownSameTiers(const QList<Configs::autoSelector::Tier> &a, const QList<Configs::autoSelector::Tier> &b) {
        if (a.size() != b.size()) return false;
        for (int i = 0; i < a.size(); ++i) {
            if (a[i].gid != b[i].gid || a[i].nameFilter != b[i].nameFilter) return false;
        }
        return true;
    }

    // Sets what a managed selector owns; the rest (intervals, tolerance…) stays as the classic editor left it. The core
    // tunes the check of the managed «Авто» at each Start (core/crown/autotune, CrownPrepareStart.managed_selector_tags);
    // their passive checks move once (crownAutoNeedsTuning).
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

    // The mode «Белые списки» is in effect: its routing profile is the global one. The managed selectors sit in the
    // service group, which has no routing profile of its own, so this is TrafficModes::current() for them; read without
    // TrafficModes::instance(), whose constructor asks ConnectionModel::targetProfile() and so this.
    bool crownWhitelistMode() {
        return Crown::TrafficModes::Resolve(Configs::dataManager->settingsRepo->current_route_id, Crown::TrafficModes::SmartRouteId(),
                                            Crown::TrafficModes::WhitelistRouteId()) == Crown::TrafficModes::Mode::Whitelist;
    }

    // For the warm cutoff (#34) and the core's tuning (StartPrepare): which profile is a managed «Авто». A selector that
    // could not be saved names the stored one while it is still Crown's, else none: never a deleted profile.
    void crownRememberAuto(const char *settingsKey, const QString &managedKey, int id) {
        if (id < 0) id = Crown::Managed::StoredId(managedKey);
        Crown::CrownSettings::instance()->setValue(QString::fromLatin1(settingsKey), id >= 0 ? QJsonValue(id) : QJsonValue());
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
            connect(Stats::autoSelectorMonitor, &Stats::AutoSelectorMonitor::updated, this, &ServerChoice::refreshRunningPick,
                    Qt::QueuedConnection);
        }
        // The monitor says nothing when a connection ends: the pick is gone then, and the next connection's first one,
        // even the same server, is news.
        connect(Engine::host()->connection(), &Engine::ConnectionManager::connectionStateChanged, this, [this](Engine::ConnectionState state) {
            if (state == Engine::ConnectionState::Running || m_lastPick == -2) return;
            m_lastPick = -2;
            emit runningPickChanged();
        });
        // The managed «Авто» follow the subscriptions and the «Конфигурация проверок» (#32): a new subscription or a
        // deleted group changes their groups, a new configuration their tiers. A running core keeps the old definition
        // until its next start: Crown never restarts it for this.
        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::subscriptionFinished, this, [this] { scheduleEnsure(); });
        connect(events, &Engine::EngineEvents::groupsChanged, this, [this] { scheduleEnsure(); });
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == CheckConfig::SettingsKey) scheduleEnsure();
        });
        // Every start between dispatch (before its ranking) and its one startFinished, a boot start of the engine too.
        auto *connection = Engine::host()->connection();
        connect(connection, &Engine::ConnectionManager::startDispatching, this,
                [this](quint64 serial, int) { m_startsInFlight.insert(serial); }, Qt::DirectConnection);
        connect(connection, &Engine::ConnectionManager::startFinished, this, [this](quint64 serial, int, Engine::StartOutcome, const QString &) {
            m_startsInFlight.remove(serial);
            if (m_ensureHeld) scheduleEnsure();
        });
        connect(connection, &Engine::ConnectionManager::connectionStateChanged, this, [this](Engine::ConnectionState state) {
            if (state == Engine::ConnectionState::Idle && m_ensureHeld) scheduleEnsure();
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

    int ServerChoice::ensureAutoSelector(bool whitelist, const QList<int> &gids, QString *error, bool *changed) {
        const QString key = whitelist ? kCrownAutoWhitelistKey : kCrownAutoKey;
        const QList<Configs::autoSelector::Tier> tiers = {{-1, whitelist ? CheckConfig::WhitelistTierPattern() : CheckConfig::OrdinaryTierPattern()}};
        Managed::ProfileSpec spec;
        spec.key = key;
        spec.type = kCrownSelectorType;
        spec.name = whitelist ? tr("Crown · Auto · whitelists") : tr("Crown · Auto");
        spec.apply = [key, gids, tiers](Configs::Profile &profile) {
            bool edited = crownApplySelector(profile, gids, {}, QStringLiteral("priority"), tiers);
            // Passive checks move on once (Crown's ManagedAuto.update): switched off afterwards in the classic interface,
            // they stay off.
            if (auto *selector = profile.AutoSelector(); selector != nullptr && !selector->passive && crownAutoNeedsTuning(key, profile.id)) {
                selector->passive = true;
                edited = true;
            }
            return edited;
        };
        const int id = Managed::Ensure(spec, error, changed);
        if (id >= 0 && crownAutoNeedsTuning(key, id)) crownAutoTuned(key, id);
        crownRememberAuto(whitelist ? AutoSelector::kManagedAutoWhitelistKey : AutoSelector::kManagedAutoKey, key, id);
        return id;
    }

    ServerChoice::AutoPair ServerChoice::ensureAutoPair(const ServerCatalog::Snapshot &snapshot, QString *error) {
        AutoPair pair;
        // «Авто»'s groups for both (#40): a server for whitelists runs in «Авто» as its last tier, in «Авто · белые
        // списки» as its first.
        // Both settings keys are written on every way out (crownRememberAuto, in ensureAutoSelector too).
        const auto gids = crownAutoGroups(snapshot);
        if (gids.isEmpty()) {
            crownRememberAuto(AutoSelector::kManagedAutoKey, kCrownAutoKey, -1);
            crownRememberAuto(AutoSelector::kManagedAutoWhitelistKey, kCrownAutoWhitelistKey, -1);
            if (error != nullptr) *error = tr("There are no servers yet.");
            return pair;
        }
        QString why;
        pair.autoId = ensureAutoSelector(false, gids, &why, &pair.autoChanged);
        if (pair.autoId < 0) {
            crownRememberAuto(AutoSelector::kManagedAutoWhitelistKey, kCrownAutoWhitelistKey, -1);
            if (error != nullptr) *error = tr("Crown could not set up «Auto»: %1").arg(why);
            return pair;
        }
        pair.whitelistId = ensureAutoSelector(true, gids, &why, &pair.whitelistChanged);
        if (pair.whitelistId < 0) qWarning() << "crown servers: cannot set up «Авто · белые списки», «Авто» runs instead:" << why;
        return pair;
    }

    int ServerChoice::ensureAuto(const ServerCatalog::Snapshot &snapshot, QString *error, bool *changed) {
        const auto pair = ensureAutoPair(snapshot, error);
        if (pair.autoId < 0) return -1;
        // «Авто · белые списки» in the mode «Белые списки», «Авто» in the others (Crown's TrafficModePlan.server).
        const bool whitelist = crownWhitelistMode() && pair.whitelistId >= 0;
        if (changed != nullptr) *changed = whitelist ? pair.whitelistChanged : pair.autoChanged;
        return whitelist ? pair.whitelistId : pair.autoId;
    }

    void ServerChoice::ensureManaged() {
        const auto snapshot = ServerCatalog::Load();
        // Without a server the selectors would stand for nothing: they come with the first one, as on Android.
        if (crownAutoGroups(snapshot).isEmpty()) return;
        QString error;
        if (ensureAutoPair(snapshot, &error).autoId < 0) qWarning() << "crown servers:" << error;
    }

    bool ServerChoice::engineBusy() const {
        return !m_startsInFlight.isEmpty() || Engine::host()->connection()->connectionState() != Engine::ConnectionState::Idle;
    }

    void ServerChoice::scheduleEnsure() {
        if (m_ensureQueued) return;
        m_ensureQueued = true;
        QTimer::singleShot(0, this, [this] {
            m_ensureQueued = false;
            // A start ranks and builds the live selector on worker threads, and a running selector is ranked again
            // there: rewriting it now would race them. The connection's own start ensures its selector first
            // (prepareTarget), so a running one needs nothing until then; the rest waits for the engine to go idle.
            if (engineBusy()) {
                m_ensureHeld = true;
                return;
            }
            m_ensureHeld = false;
            ensureManaged();
        });
    }

    int ServerChoice::autoTargetForMode(bool whitelistMode, int runningId) {
        if (current().kind != Choice::Kind::Auto) return -1;
        // Only the selector the mode switches to is made or refreshed: the switch starts it with a reconnection that
        // skips prepareTarget, and a refresh held while the engine was busy (scheduleEnsure) would otherwise wait for
        // the next disconnection. The running one is never touched: its sweeps read it on worker threads.
        int target = Managed::StoredId(whitelistMode ? kCrownAutoWhitelistKey : kCrownAutoKey);
        if (target != runningId) {
            const auto gids = crownAutoGroups(ServerCatalog::Load());
            if (!gids.isEmpty()) {
                QString why;
                target = ensureAutoSelector(whitelistMode, gids, &why, nullptr);
                if (target < 0) qWarning() << "crown servers: cannot set up the «Авто» of the mode:" << why;
            }
        }
        if (target >= 0) return target;
        // «Белые списки» without its selector runs «Авто» as it is (ensureAuto).
        return whitelistMode ? Managed::StoredId(kCrownAutoKey) : -1;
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
        for (const auto &placeholder : snapshot.placeholders) {
            if (placeholder.groupId == choice.groupId) others << placeholder.matchName;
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
        // #33: the core learns whether a plain server for whitelists runs now, and checks the network for one.
        AutoMode::instance()->afterChoice(false);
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
            case Choice::Kind::Auto: {
                const int whitelist = autoWhitelistProfileId();
                return crownWhitelistMode() && whitelist >= 0 ? whitelist : autoProfileId();
            }
        }
        return -1;
    }

    int ServerChoice::autoProfileId() const {
        return Managed::StoredId(kCrownAutoKey);
    }

    int ServerChoice::autoWhitelistProfileId() const {
        return Managed::StoredId(kCrownAutoWhitelistKey);
    }

    bool ServerChoice::isAutoSelector(int profileId) const {
        return profileId >= 0 && (profileId == autoProfileId() || profileId == autoWhitelistProfileId());
    }

    int ServerChoice::countryProfileId() const {
        return Managed::StoredId(kCrownCountryKey);
    }

    bool ServerChoice::isManagedSelector(int profileId) const {
        return profileId >= 0 && (isAutoSelector(profileId) || profileId == countryProfileId());
    }

    QString ServerChoice::displayName(const std::shared_ptr<Configs::Profile> &profile) const {
        if (profile == nullptr) return {};
        if (isAutoSelector(profile->id)) return tr("Auto");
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
        if (!view.valid || !isManagedSelector(view.profileID)) return nullptr;
        int selected = view.selectedProfileID;
        // The whitelist rules of «Авто» go through the core's copy of it, servers for whitelists first: its pick is the
        // server while they run.
        if (const auto copy = AutoMode::instance()->whitelistSelector(); !copy.isEmpty() && view.profileID == autoProfileId()) {
            selected = view.otherSelectedProfileIDs.value(copy, -1);
        }
        if (selected < 0) return nullptr;
        return Configs::dataManager->profilesRepo->GetProfile(selected);
    }

    void ServerChoice::refreshRunningPick() {
        const auto pick = runningPick();
        const int id = pick != nullptr ? pick->id : -1;
        if (id == m_lastPick) return;
        m_lastPick = id;
        emit runningPickChanged();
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
