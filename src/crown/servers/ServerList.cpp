#include "src/crown/servers/ServerList.h"

#include <algorithm>

#include <QHash>
#include <QRegularExpression>
#include <QSet>

#include "src/crown/servers/CountryFromName.h"
#include "src/crown/servers/ServerRounds.h"

namespace {

    bool crownServerLess(const Crown::Servers::ServerEntry &a, const Crown::Servers::ServerEntry &b) {
        using namespace Crown::Servers;
        const int byName = ServerList::NaturalCompare(CountryFromName::WithoutLeadingFlag(a.name), CountryFromName::WithoutLeadingFlag(b.name));
        if (byName != 0) return byName < 0;
        return a.id < b.id;
    }

}

namespace Crown::Servers {

    bool ServerEntry::working() const {
        return latency > 0 || latency == LatencyFreshness::kConnectOnly;
    }

    std::optional<int> CountryRow::bestLatency() const {
        std::optional<int> best;
        for (const auto &server : servers) {
            if (server.latency > 0 && (!best.has_value() || server.latency < *best)) best = server.latency;
        }
        return best;
    }

    QString CountryRow::key() const {
        return QStringLiteral("%1:%2").arg(groupId).arg(code.isEmpty() ? QStringLiteral("?") : code);
    }

    int SubscriptionSection::serverCount() const {
        int count = 0;
        for (const auto &row : countries) count += static_cast<int>(row.servers.size());
        return count;
    }

    int SubscriptionSection::countryCount() const {
        int count = 0;
        for (const auto &row : countries) {
            if (!row.code.isEmpty()) ++count;
        }
        return count;
    }

    bool ServerSections::isEmpty() const {
        for (const auto &section : subscriptions) {
            if (!section.countries.isEmpty()) return false;
        }
        return mine.isEmpty() && whitelist.isEmpty();
    }

    QList<ServerEntry> ServerSections::allServers() const {
        QList<ServerEntry> out;
        for (const auto &section : subscriptions) {
            for (const auto &row : section.countries) out += row.servers;
        }
        out += mine;
        out += whitelist;
        return out;
    }

    const ServerEntry *ServerSections::find(int id) const {
        for (const auto &section : subscriptions) {
            for (const auto &row : section.countries) {
                for (const auto &server : row.servers) {
                    if (server.id == id) return &server;
                }
            }
        }
        for (const auto &server : mine) {
            if (server.id == id) return &server;
        }
        for (const auto &server : whitelist) {
            if (server.id == id) return &server;
        }
        return nullptr;
    }

    const CountryRow *ServerSections::findCountry(int groupId, const QString &code) const {
        for (const auto &section : subscriptions) {
            if (section.group.id != groupId) continue;
            for (const auto &row : section.countries) {
                if (row.code == code) return &row;
            }
        }
        return nullptr;
    }

    namespace ServerList {

        ServerSections Build(const QList<GroupEntry> &groups, const QList<ServerEntry> &servers,
                             const std::function<QString(const QString &)> &countryName) {
            QHash<int, QList<ServerEntry>> byGroup;
            QSet<int> listed;
            for (const auto &group : groups) listed.insert(group.id);
            ServerSections out;
            for (const auto &server : servers) {
                if (!listed.contains(server.groupId)) continue;
                if (server.whitelist) out.whitelist << server;
                else byGroup[server.groupId] << server;
            }
            std::sort(out.whitelist.begin(), out.whitelist.end(), crownServerLess);
            for (const auto &group : groups) {
                const auto members = byGroup.value(group.id);
                if (!group.subscription) {
                    out.mine += members;
                    continue;
                }
                SubscriptionSection section;
                section.group = group;
                for (const auto &server : servers) {
                    if (server.groupId == group.id && server.whitelist) ++section.whitelistCount;
                }
                QHash<QString, QList<ServerEntry>> byCountry;
                QList<ServerEntry> unknown;
                for (const auto &server : members) {
                    if (server.country.isEmpty()) unknown << server;
                    else byCountry[server.country] << server;
                }
                QStringList codes = byCountry.keys();
                QHash<QString, QString> names;
                for (const auto &code : codes) names.insert(code, countryName ? countryName(code) : code);
                std::sort(codes.begin(), codes.end(), [&names](const QString &a, const QString &b) {
                    const int byName = NaturalCompare(names.value(a), names.value(b));
                    return byName != 0 ? byName < 0 : a < b;
                });
                for (const auto &code : codes) {
                    CountryRow row{group.id, code, byCountry.value(code)};
                    std::sort(row.servers.begin(), row.servers.end(), crownServerLess);
                    section.countries << row;
                }
                if (!unknown.isEmpty()) {
                    CountryRow row{group.id, {}, unknown};
                    std::sort(row.servers.begin(), row.servers.end(), crownServerLess);
                    section.countries << row;
                }
                out.subscriptions << section;
            }
            std::sort(out.mine.begin(), out.mine.end(), crownServerLess);
            return out;
        }

        int NaturalCompare(const QString &a, const QString &b) {
            qsizetype i = 0;
            qsizetype j = 0;
            while (i < a.size() && j < b.size()) {
                const QChar ca = a.at(i);
                const QChar cb = b.at(j);
                if (ca.isDigit() && cb.isDigit()) {
                    const qsizetype startA = i;
                    const qsizetype startB = j;
                    while (i < a.size() && a.at(i).isDigit()) ++i;
                    while (j < b.size() && b.at(j).isDigit()) ++j;
                    QString numA = a.mid(startA, i - startA);
                    QString numB = b.mid(startB, j - startB);
                    while (numA.size() > 1 && numA.startsWith(QLatin1Char('0'))) numA.remove(0, 1);
                    while (numB.size() > 1 && numB.startsWith(QLatin1Char('0'))) numB.remove(0, 1);
                    if (numA.size() != numB.size()) return numA.size() < numB.size() ? -1 : 1;
                    if (const int c = numA.compare(numB); c != 0) return c;
                } else {
                    const QChar la = ca.toLower();
                    const QChar lb = cb.toLower();
                    if (la != lb) return la < lb ? -1 : 1;
                    ++i;
                    ++j;
                }
            }
            const qsizetype restA = a.size() - i;
            const qsizetype restB = b.size() - j;
            return restA == restB ? 0 : (restA < restB ? -1 : 1);
        }

        QStringList ExclusiveNames(const QStringList &chosen, const QStringList &others) {
            const QSet<QString> taken(others.cbegin(), others.cend());
            QStringList out;
            QSet<QString> seen;
            for (const auto &name : chosen) {
                if (name.isEmpty() || taken.contains(name) || seen.contains(name)) continue;
                seen.insert(name);
                out << name;
            }
            return out;
        }

        QString ExactNameFilter(const QStringList &names) {
            QStringList quoted;
            QSet<QString> seen;
            for (const auto &name : names) {
                if (name.isEmpty() || seen.contains(name)) continue;
                seen.insert(name);
                quoted << QRegularExpression::escape(name);
            }
            if (quoted.isEmpty()) return QStringLiteral("(?!)");
            // \A and \z: the very start and end of the name ($ would also match before a final line break).
            return QStringLiteral("(?-i:\\A(?:%1)\\z)").arg(quoted.join(QLatin1Char('|')));
        }

        QString FittingNameFilter(const QStringList &names, int *used) {
            // As the selector compiles it (AutoSelectorPlan buildFilters).
            const auto compiles = [&names](qsizetype count) {
                return QRegularExpression(ExactNameFilter(names.mid(0, count)), QRegularExpression::CaseInsensitiveOption).isValid();
            };
            qsizetype fit = names.size();
            if (!compiles(fit)) {
                // The largest count that compiles: lo always does, hi never.
                qsizetype lo = 0;
                qsizetype hi = fit;
                while (hi - lo > 1) {
                    const qsizetype mid = lo + (hi - lo) / 2;
                    (compiles(mid) ? lo : hi) = mid;
                }
                fit = lo;
            }
            if (used != nullptr) *used = static_cast<int>(fit);
            return ExactNameFilter(names.mid(0, fit));
        }

    }

}
