#pragma once

#include <memory>
#include <optional>

#include <QList>
#include <QObject>
#include <QSet>
#include <QString>

#include "src/crown/servers/ServerCatalog.h"

namespace Configs {
    class Profile;
}

namespace Crown::Servers {

    // What the user chose in «Серверы» (simple-ui spec «Выбор сервера в списке»): «Авто», the best server of a
    // subscription's country, or one server. Stored in CrownSettings as "auto", "country:<gid>:<CC>" or "server:<id>".
    struct Choice {
        enum class Kind { Auto, Country, Server };

        Kind kind = Kind::Auto;
        // Country: the subscription and the ISO code.
        int groupId = -1;
        QString code;
        // Server: the profile.
        int serverId = -1;

        static Choice Auto() { return {}; }
        static Choice Country(int groupId, const QString &code) { return {Kind::Country, groupId, code, -1}; }
        static Choice Server(int profileId) { return {Kind::Server, -1, {}, profileId}; }

        QString encode() const;
        // Auto for anything unreadable.
        static Choice Parse(const QString &text);

        bool operator==(const Choice &other) const = default;
    };

    // The server choice of the simple interface, one per process, main thread only. It owns the managed auto-selectors
    // behind «Авто» and the chosen country (Crown::Managed, keys "servers.auto", "servers.auto_whitelist" and
    // "servers.country"):
    // - «Авто» runs the ordinary servers of every subscription in the priority strategy, the «Серверы для БС» as its last
    //   tier (the implicit tier of the members that match no tier); without any subscription, the own servers.
    // - «Авто · белые списки» (#32) runs the same servers the other way round: the servers for whitelists first. The
    //   choice «Авто» runs it in the mode «Белые списки», «Авто» in the others (Crown's TrafficModePlan.server).
    //   Both tier filters come from the «Конфигурация проверок» of the core (CheckConfig); both have passive checks, and
    //   the core tunes their check at each Start (core/crown/autotune).
    // - A country runs the servers of that subscription in that country that a name filter can tell apart.
    // The two «Авто» are ensured at startup, after a subscription update or a group change and when the configuration
    // changes, once the engine is idle (no start in flight, no connection); a selector deleted or edited in the classic
    // interface comes back then, or at the next connection. A routing profile switched in the classic interface
    // restarts the running selector as it is: the other «Авто» takes over at the next connection.
    // Choosing applies at once: while VPN is on, Crown::ConnectionModel reconnects; while off, the next connection uses it.
    class ServerChoice : public QObject {
        Q_OBJECT

    public:
        static ServerChoice *instance();

        // The stored choice; a server since deleted reads as «Авто».
        Choice current() const;

        // Remembers and applies the choice. False, with a message for the user, when it cannot run: a country with no
        // server a name filter can tell apart, a deleted server, a selector Crown cannot save.
        bool choose(const Choice &choice, QString *error = nullptr);

        // The profile a connection starts (ConnectionModel::connectNow): the managed selector made or put back as the
        // choice needs it, or the chosen server; -1 when nothing can run.
        int prepareTarget();
        // The same without making or changing anything: -1 when the selector does not exist yet.
        int storedTarget() const;

        // The managed «Авто» to run in a mode: made or refreshed unless it is runningId, which is never touched; -1 when
        // the choice is not «Авто» or nothing can run. whitelistMode: the mode «Белые списки».
        int autoTargetForMode(bool whitelistMode, int runningId);

        // Makes or puts back the two managed «Авто» when there are servers; scheduleEnsure() does it once on the next
        // turn of the event loop, however often it is asked before.
        void ensureManaged();
        void scheduleEnsure();

        int autoProfileId() const;
        int autoWhitelistProfileId() const;
        // One of the two managed «Авто».
        bool isAutoSelector(int profileId) const;
        int countryProfileId() const;
        bool isManagedSelector(int profileId) const;

        // How the simple interface names a profile: «Авто» for the managed «Авто», the country for the country selector,
        // otherwise the server's name (never its address).
        QString displayName(const std::shared_ptr<Configs::Profile> &profile) const;

        // The server a running managed selector uses now, as the core reports it; none while unknown. While the whitelist
        // rules of «Авто» run, the pick of the core's copy of «Авто» that carries them (AutoMode::whitelistSelector).
        std::shared_ptr<Configs::Profile> runningPick() const;
        // Emits runningPickChanged when runningPick changed: the monitor polled, or the whitelist rules started or ended.
        void refreshRunningPick();

        // How many servers «Авто» chooses from (its ordinary servers; the servers for whitelists come on top).
        int autoServerCount(const ServerCatalog::Snapshot &snapshot) const;

        // For the tray (#45): the choices «Серверы» offers, in its order, with the latest pings.
        struct Option {
            enum class Section { Auto, Country, Mine, Whitelist };
            Section section = Section::Auto;
            Choice choice;
            // «Авто», «🇩🇪 Германия», a server's name.
            QString title;
            // The subscription of a country (when there is more than one) or of a server for whitelists.
            QString subtitle;
            // ms, none when not measured or too old (LatencyFreshness); < 0: no answer.
            std::optional<int> latency;
            bool selected = false;
        };
        QList<Option> options() const;

        static const QString SettingsKey;

    signals:
        // The choice or what it names (a country's servers, the managed selectors) changed.
        void changed();
        // A running managed selector switched servers.
        void runningPickChanged();

    private:
        explicit ServerChoice(QObject *parent = nullptr);

        struct AutoPair {
            int autoId = -1;
            int whitelistId = -1;
            bool autoChanged = false;
            bool whitelistChanged = false;
        };
        // Both managed «Авто»; autoId -1 with error when there are no servers or «Авто» cannot be saved. A failed
        // «Авто · белые списки» leaves whitelistId -1, and «Авто» stands in for it.
        AutoPair ensureAutoPair(const ServerCatalog::Snapshot &snapshot, QString *error);
        // One managed «Авто»: «Авто · белые списки» when whitelist, with its name and first tier.
        int ensureAutoSelector(bool whitelist, const QList<int> &gids, QString *error, bool *changed);
        // changed: the selector's stored definition is new (Managed::Ensure).
        int ensureAuto(const ServerCatalog::Snapshot &snapshot, QString *error, bool *changed = nullptr);
        int ensureCountry(const Choice &choice, const ServerCatalog::Snapshot &snapshot, QString *error, bool *changed = nullptr);
        int ensure(const Choice &choice, QString *error, bool *changed = nullptr);
        void store(const Choice &choice);

        // The last pick runningPickChanged() reported; -2 = none since the last connection.
        int m_lastPick = -2;
        bool m_ensureQueued = false;
        // An ensure asked while the engine was busy, run once it is idle.
        bool m_ensureHeld = false;
        // The serials of the starts dispatched and not finished yet.
        QSet<quint64> m_startsInFlight;
        bool engineBusy() const;
    };

}
