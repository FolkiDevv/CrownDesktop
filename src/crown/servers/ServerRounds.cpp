#include "src/crown/servers/ServerRounds.h"

#include <algorithm>
#include <limits>

#include <QHash>

namespace {

    using Crown::Servers::ServerEntry;

    // Up to kPerCountry of one country: the kBest working fastest, then the never or longest untested.
    QList<ServerEntry> crownRoundPick(const QList<ServerEntry> &servers) {
        using namespace Crown::Servers;
        QList<ServerEntry> working;
        for (const auto &server : servers) {
            if (server.working()) working << server;
        }
        std::stable_sort(working.begin(), working.end(), [](const ServerEntry &a, const ServerEntry &b) {
            const int la = a.latency > 0 ? a.latency : std::numeric_limits<int>::max();
            const int lb = b.latency > 0 ? b.latency : std::numeric_limits<int>::max();
            return la < lb;
        });
        QList<ServerEntry> picked = working.mid(0, RoundPlan::kBest);
        QSet<int> taken;
        for (const auto &server : picked) taken.insert(server.id);
        QList<ServerEntry> rest;
        for (const auto &server : servers) {
            if (!taken.contains(server.id)) rest << server;
        }
        std::stable_sort(rest.begin(), rest.end(), [](const ServerEntry &a, const ServerEntry &b) { return a.testedAt < b.testedAt; });
        picked += rest.mid(0, RoundPlan::kPerCountry - picked.size());
        return picked;
    }

    void crownRoundAppend(QList<int> &out, QSet<int> &seen, int id, int limit) {
        if (out.size() >= limit || seen.contains(id)) return;
        seen.insert(id);
        out << id;
    }

    // sections with only the servers keep keeps; rows left empty are dropped.
    Crown::Servers::ServerSections crownRoundOnly(const Crown::Servers::ServerSections &sections, const std::function<bool(const ServerEntry &)> &keep) {
        Crown::Servers::ServerSections out;
        for (const auto &section : sections.subscriptions) {
            auto copy = section;
            copy.countries.clear();
            for (const auto &row : section.countries) {
                auto kept = row;
                kept.servers.clear();
                for (const auto &server : row.servers) {
                    if (keep(server)) kept.servers << server;
                }
                if (!kept.servers.isEmpty()) copy.countries << kept;
            }
            out.subscriptions << copy;
        }
        for (const auto &server : sections.mine) {
            if (keep(server)) out.mine << server;
        }
        for (const auto &server : sections.whitelist) {
            if (keep(server)) out.whitelist << server;
        }
        return out;
    }

}

namespace Crown::Servers {

    int LatencyFreshness::Shown(int latency, qint64 testedAt, qint64 nowSecs) {
        if (testedAt <= 0 || latency == kInconclusive) return 0;
        // A stamp from the future (the clock went back) reads as fresh rather than hiding every result.
        if (nowSecs - testedAt > kMaxAgeSecs) return 0;
        return latency;
    }

    bool RoundRecord::due(qint64 nowMs, qint64 intervalMs) const {
        return at <= 0 || nowMs < at || nowMs - at >= intervalMs;
    }

    QList<int> RoundPlan::Round(const ServerSections &sections, int limit) {
        QList<QList<ServerEntry>> picks;
        QList<ServerEntry> noCountry;
        for (const auto &section : sections.subscriptions) {
            for (const auto &row : section.countries) {
                if (row.code.isEmpty()) noCountry += row.servers;
                else picks << crownRoundPick(row.servers);
            }
        }
        std::stable_sort(noCountry.begin(), noCountry.end(), [](const ServerEntry &a, const ServerEntry &b) { return a.testedAt < b.testedAt; });
        noCountry = noCountry.mid(0, kNoCountry);

        QList<int> out;
        QSet<int> seen;
        for (const auto &pick : picks) {
            if (!pick.isEmpty()) crownRoundAppend(out, seen, pick.first().id, limit);
        }
        for (const auto &server : sections.mine) crownRoundAppend(out, seen, server.id, limit);
        for (const auto &server : noCountry) crownRoundAppend(out, seen, server.id, limit);
        for (const auto &server : sections.whitelist) crownRoundAppend(out, seen, server.id, limit);
        for (int k = 1; k < kPerCountry; ++k) {
            for (const auto &pick : picks) {
                if (k < pick.size()) crownRoundAppend(out, seen, pick.at(k).id, limit);
            }
        }
        return out;
    }

    QList<int> RoundPlan::FollowUp(const ServerSections &sections, const RoundRecord &record, qint64 sinceSecs,
                                   const QList<int> &wanted, int limit) {
        QHash<int, qint64> testedAt;
        for (const auto &server : sections.allServers()) testedAt.insert(server.id, server.testedAt);
        const auto open = [&testedAt, sinceSecs](int id) {
            const auto it = testedAt.constFind(id);
            return it != testedAt.constEnd() && *it < sinceSecs;
        };
        QList<int> out;
        QSet<int> seen;
        for (const int id : wanted) {
            if (open(id)) crownRoundAppend(out, seen, id, limit);
        }
        for (const int id : record.left) {
            if (open(id)) crownRoundAppend(out, seen, id, limit);
        }
        const auto added = crownRoundOnly(sections, [&record](const ServerEntry &server) { return !record.known.contains(server.id); });
        for (const int id : Round(added, limit)) crownRoundAppend(out, seen, id, limit);
        return out;
    }

}
