#include "src/crown/autoselector/ExhaustedPool.h"

#include "include/api/RPC.h"
#include "include/configs/AutoSelectorPlan.h"
#include "include/configs/outbounds/autoselector.h"
#include "include/crown/api/CrownApi.h"
#include "include/database/DatabaseManager.h"
#include "include/database/ProfilesRepo.h"
#include "include/database/entities/Profile.h"
#include "include/global/Utils.hpp"
#include "include/stats/autoselector/AutoSelectorMonitor.hpp"

#include <QCoreApplication>
#include <QDateTime>
#include <QMutex>
#include <QSet>

namespace Crown::AutoSelector {
    namespace {
        // Per running selector: what the generator left out of its last build, and whether the core is kept.
        struct CrownExhaustedState {
            QMutex mu;
            QHash<int, QList<int>> rejected;
            QSet<int> kept;
        };

        CrownExhaustedState &crownExhaustedState() {
            static auto *const state = new CrownExhaustedState;
            return *state;
        }

        QList<int> crownRejectedOf(int selectorID) {
            auto &s = crownExhaustedState();
            QMutexLocker lock(&s.mu);
            return s.rejected.value(selectorID);
        }

        QList<int> crownLastBuiltOf(const std::shared_ptr<Configs::Profile> &selector) {
            const auto *bean = selector != nullptr ? selector->AutoSelector() : nullptr;
            return bean != nullptr ? bean->lastBuilt : QList<int>{};
        }
    } // namespace

    bool BuildsSame(const Configs::AutoSelectorPlan &plan, const QList<int> &built, const QList<int> &rejected) {
        if (!plan.error.isEmpty()) return false;
        const QSet<int> refused(rejected.cbegin(), rejected.cend());
        QSet<int> next;
        for (int id : plan.build) {
            if (!refused.contains(id)) next.insert(id);
        }
        return next == QSet<int>(built.cbegin(), built.cend());
    }

    bool RebuildCanChange(const Configs::AutoSelectorPlan &plan, const QList<int> &built, const QList<int> &rejected) {
        return plan.error.isEmpty() && (plan.pool.size() > plan.build.size() || !BuildsSame(plan, built, rejected));
    }

    QList<int> Retested(const QList<int> &stale, const QHash<int, StoredResult> &results, int pauseS, qint64 nowS) {
        QList<int> retested;
        for (int id : stale) {
            const auto it = results.constFind(id);
            if (it == results.cend()) {
                retested << id;
                continue;
            }
            const qint64 ageS = nowS - it->atS;
            const bool freshFailure = Configs::Profile::IsUnavailable(it->latency) && it->atS > 0 && ageS >= 0 && ageS < pauseS;
            if (!freshFailure) retested << id;
        }
        return retested;
    }

    void NoteBuilt(int selectorID, const QList<int> &rejected) {
        auto &s = crownExhaustedState();
        QMutexLocker lock(&s.mu);
        s.rejected.insert(selectorID, rejected);
        s.kept.remove(selectorID);
    }

    Rebuild PlanRebuild(const std::shared_ptr<Configs::Profile> &selector, int pauseS) {
        Rebuild rebuild;
        if (selector == nullptr) return rebuild;
        const auto built = crownLastBuiltOf(selector);
        rebuild.canChange = RebuildCanChange(Configs::PlanAutoSelector(selector), built, crownRejectedOf(selector->id));
        if (!rebuild.canChange) return rebuild;
        if (pauseS <= 0 || built.isEmpty()) {
            rebuild.retested = built;
            return rebuild;
        }
        QHash<int, StoredResult> results;
        for (const auto &member : Configs::dataManager->profilesRepo->GetProfileBatch(built)) {
            if (member != nullptr) results.insert(member->id, StoredResult{member->latency, member->latency_at});
        }
        rebuild.retested = Retested(built, results, pauseS, QDateTime::currentSecsSinceEpoch());
        return rebuild;
    }

    bool RerankedSame(const std::shared_ptr<Configs::Profile> &selector) {
        if (selector == nullptr) return false;
        return BuildsSame(Configs::PlanAutoSelector(selector), crownLastBuiltOf(selector), crownRejectedOf(selector->id));
    }

    void KeepExhausted(int selectorID) {
        MW_show_log(QCoreApplication::translate("Crown::AutoSelector",
                                                "[Auto selector] Every profile is failing and no other one can be built — "
                                                "keeping the core and rechecking."));
        {
            auto &s = crownExhaustedState();
            QMutexLocker lock(&s.mu);
            s.kept.insert(selectorID);
        }
        Stats::autoSelectorMonitor->RequestRecheck();
    }

    void NoteAnswered(int selectorID) {
        auto &s = crownExhaustedState();
        QMutexLocker lock(&s.mu);
        if (selectorID < 0) s.kept.clear();
        else s.kept.remove(selectorID);
    }

    bool KeptExhausted(int selectorID) {
        auto &s = crownExhaustedState();
        QMutexLocker lock(&s.mu);
        return s.kept.contains(selectorID);
    }

    bool KeepForNoInternet() {
        bool ok = false;
        const auto state = Crown::API::QueryAutoState(::API::defaultClient, &ok);
        if (!ok || !state.network_unusable.value_or(false)) return false;
        MW_show_log(QCoreApplication::translate("Crown::AutoSelector",
                                                "[Auto selector] Every profile is failing, but the last network check found "
                                                "no internet — keeping the current pool."));
        return true;
    }
} // namespace Crown::AutoSelector
