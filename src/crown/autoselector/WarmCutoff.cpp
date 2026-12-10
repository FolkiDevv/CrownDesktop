#include "src/crown/autoselector/WarmCutoff.h"

#include "include/api/RPC.h"
#include "include/crown/api/CrownApi.h"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"

#include <QCoreApplication>
#include <QHash>
#include <QMutex>
#include <QSet>

#include <algorithm>

namespace Crown::AutoSelector {
    namespace {
        struct CrownManagedState {
            QMutex mu;
            QSet<int> ids;
            // The network_since_ms each selector's cutoff was last logged for: one line per network, not per plan.
            QHash<int, qint64> logged;
        };

        CrownManagedState &crownManagedState() {
            static auto *const state = new CrownManagedState;
            return *state;
        }

        void crownLoadManaged() {
            auto *settings = Crown::CrownSettings::instance();
            QSet<int> ids;
            for (const auto *key : {kManagedAutoKey, kManagedAutoWhitelistKey}) {
                if (const int id = settings->value(QString::fromLatin1(key)).toInt(-1); id >= 0) ids.insert(id);
            }
            auto &s = crownManagedState();
            QMutexLocker lock(&s.mu);
            s.ids = ids;
        }
    } // namespace

    void InstallManaged() {
        crownLoadManaged();
        QObject::connect(Crown::CrownSettings::instance(), &Crown::CrownSettings::changed, Crown::CrownSettings::instance(),
                         [](const QString &key) {
                             if (key == QLatin1String(kManagedAutoKey) || key == QLatin1String(kManagedAutoWhitelistKey)) {
                                 crownLoadManaged();
                             }
                         });
    }

    bool IsManaged(int selectorID) {
        auto &s = crownManagedState();
        QMutexLocker lock(&s.mu);
        return s.ids.contains(selectorID);
    }

    qint64 WarmCutoffOf(qint64 networkSinceMs, qint64 nowS) {
        // After every result, even one of this very second.
        if (networkSinceMs <= 0) return nowS + 1;
        return std::min(networkSinceMs / 1000, nowS);
    }

    qint64 WarmCutoff(int selectorID, qint64 nowS) {
        if (!IsManaged(selectorID)) return 0;
        bool ok = false;
        QString error;
        const auto state = Crown::API::QueryAutoState(::API::defaultClient, &ok, 0, 0, &error);
        if (!ok) {
            // Without the core's word the plan ranks as Throne does.
            MW_show_log(QCoreApplication::translate("Crown::AutoSelector",
                                                    "[Auto selector] Could not read the network of the «Auto» check (%1); "
                                                    "ranking by every stored result.")
                            .arg(error));
            return 0;
        }
        const qint64 sinceMs = state.network_since_ms.value_or(0);
        const qint64 cutoff = WarmCutoffOf(sinceMs, nowS);
        {
            auto &s = crownManagedState();
            QMutexLocker lock(&s.mu);
            if (const auto it = s.logged.constFind(selectorID); it != s.logged.cend() && *it == sinceMs) return cutoff;
            s.logged.insert(selectorID, sinceMs);
        }
        MW_show_log(sinceMs > 0
                        ? QCoreApplication::translate("Crown::AutoSelector",
                                                      "[Auto selector] Ranking by the results taken since this network "
                                                      "appeared %1 s ago.")
                              .arg(nowS - cutoff)
                        : QCoreApplication::translate("Crown::AutoSelector",
                                                      "[Auto selector] The network is new or unknown: no stored result "
                                                      "counts, the order is the group's."));
        return cutoff;
    }
} // namespace Crown::AutoSelector
