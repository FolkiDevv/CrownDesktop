#pragma once

#include <QList>
#include <QSet>

#include "src/crown/servers/ServerList.h"

// The warm pings of «Серверы» (simple-ui spec «Фоновая проверка серверов»), the pure part: which stored results are
// shown and which servers a round tests. Ported from Crown for Android's LatencyFreshness.kt and ServerRounds.kt.
namespace Crown::Servers {

    namespace LatencyFreshness {
        // Configs::kLatencyConnectOnly and kLatencyInconclusive, without the database headers (ServerCatalog checks
        // they agree).
        constexpr int kConnectOnly = -2;
        constexpr int kInconclusive = -3;

        // A result older than this is not shown.
        constexpr qint64 kMaxAgeSecs = 10 * 60;

        // latency as shown at nowSecs: 0 (not tested) when it was measured more than kMaxAgeSecs ago, never, or while
        // the local network was down (kInconclusive), which says nothing about the server. The desktop does not track the
        // physical network here (Android also hides the results of another network): stage 2 brings the network
        // events (#21) to the client.
        int Shown(int latency, qint64 testedAt, qint64 nowSecs);
    }

    // What the last round covered: at — when it started (ms since the epoch); known — every listed server then (and
    // those tested since); left — servers picked for it that were not tested yet (a round stopped when the section hid).
    struct RoundRecord {
        qint64 at = 0;
        QSet<int> known;
        QSet<int> left;

        // A new round is due: none yet, the interval is over, or the clock went back past at.
        bool due(qint64 nowMs, qint64 intervalMs) const;
    };

    namespace RoundPlan {
        // At most this many servers per round, whatever the list holds.
        constexpr int kLimit = 150;
        // Per country of a subscription: the best by the last results, then the never or longest untested.
        constexpr int kPerCountry = 3;
        constexpr int kBest = 2;
        // Servers without a known country per round.
        constexpr int kNoCountry = 30;

        // A full round over sections, at most limit servers in this order: the first pick of every country, the own
        // servers, those without a known country (never or longest untested first, at most kNoCountry), the servers for
        // whitelists, then the other picks of each country. Each server once.
        QList<int> Round(const ServerSections &sections, int limit = kLimit);

        // Within the interval of record: first wanted (rows the user looks at) and what record left untested, both only
        // while not tested since the round started (sinceSecs, as latency_at), then a round over the servers added
        // since (Round of those not in record.known); at most limit in all.
        QList<int> FollowUp(const ServerSections &sections, const RoundRecord &record, qint64 sinceSecs,
                            const QList<int> &wanted, int limit = kLimit);
    }

}
