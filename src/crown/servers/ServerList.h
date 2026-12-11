#pragma once

#include <functional>
#include <optional>

#include <QList>
#include <QString>
#include <QStringList>

// The pure layout of «Серверы» (simple-ui spec «Структура списка серверов»), ported from Crown for Android's
// ServerList.kt: the subscriptions with their servers by country, «Мои серверы», «Для белых списков». No protocol,
// address or port anywhere (spec «Скрытие технических деталей»). Qt Core only.
namespace Crown::Servers {

    // One server of the list.
    struct ServerEntry {
        int id = -1;
        int groupId = -1;
        // As the list shows it: tidied, never the address.
        QString name;
        // The name the auto-selector matches (the outbound's display name), for its name filters.
        QString matchName;
        // The latest URL test as shown: > 0 ms, < 0 failed, 0 not tested (or too old, see LatencyFreshness).
        int latency = 0;
        // ISO code, empty when neither the name nor an exit IP test gives one.
        QString country;
        bool whitelist = false;
        // When the latency was measured (Profile::latency_at, epoch seconds), 0 never.
        qint64 testedAt = 0;

        bool working() const;
    };

    // A group as the list needs it, in the tab order.
    struct GroupEntry {
        int id = -1;
        QString name;
        bool subscription = false;
        // The last update of a subscription (Group::sub_last_update, epoch seconds), 0 never.
        qint64 updatedAt = 0;
    };

    // The servers of one subscription in one country; an empty code holds those whose country is not known
    // («Другие»). Only a known country can be chosen as a whole.
    struct CountryRow {
        int groupId = -1;
        QString code;
        QList<ServerEntry> servers;

        // The best measured delay of the country's servers, none when none answered.
        std::optional<int> bestLatency() const;
        QString key() const;
    };

    struct SubscriptionSection {
        GroupEntry group;
        QList<CountryRow> countries;
        // Not counting its servers for whitelists, which «Для белых списков» shows.
        int serverCount() const;
        // Known countries only.
        int countryCount() const;
        int whitelistCount = 0;
    };

    struct ServerSections {
        QList<SubscriptionSection> subscriptions;
        // «Мои серверы»: the servers of groups that are no subscription, flat, by name.
        QList<ServerEntry> mine;
        // «Для белых списков»: every server recognised by the keywords, whatever its group, and in no other section.
        QList<ServerEntry> whitelist;

        bool isEmpty() const;
        QList<ServerEntry> allServers() const;
        const ServerEntry *find(int id) const;
        const CountryRow *findCountry(int groupId, const QString &code) const;
    };

    namespace ServerList {

        // Lays servers out by groups (their order is kept; servers of a group not listed are left out). Countries are
        // ordered by countryName (the name in the interface language), the servers without a known country come last;
        // servers by name, numbers in names by value («Germany 2» before «Germany 10»).
        ServerSections Build(const QList<GroupEntry> &groups, const QList<ServerEntry> &servers,
                             const std::function<QString(const QString &)> &countryName);

        // Case-insensitive, with runs of digits compared by value; < 0, 0, > 0.
        int NaturalCompare(const QString &a, const QString &b);

        // The names of chosen that none of others has (compared exactly), once each: the members a name filter can
        // admit without admitting a server it must not.
        QStringList ExclusiveNames(const QStringList &chosen, const QStringList &others);

        // An auto-selector name filter that matches exactly these names. The selector compiles its filters
        // case-insensitively and searches the whole name; \A, \z and (?-i:…) make it an exact, case-sensitive match, so
        // «Edge» does not admit «edge» or «Edge 2». No name: matches nothing.
        QString ExactNameFilter(const QStringList &names);

        // ExactNameFilter of the longest prefix of names that still compiles: a pattern over the regex size limit is
        // invalid, and the selector reads an invalid filter as none, letting in the whole group. used: how many names it
        // took (0: none fit, the filter matches nothing). Order names best first.
        QString FittingNameFilter(const QStringList &names, int *used = nullptr);

    }

}
