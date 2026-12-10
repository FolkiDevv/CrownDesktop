#pragma once

#include <QHash>
#include <QList>
#include <memory>

namespace Configs {
    class Profile;
    struct AutoSelectorPlan;
}

// An auto selector whose members all fail while the machine has a network (Throne's AutoSelectorMonitor::poolExhausted,
// AutoSelectorController::onPoolExhausted). A rebuild URL-tests members and restarts the core, which drops every
// connection; it only helps when it runs other members. The core keeps probing the members it runs and switches to one
// by itself once it answers. Ports S/autoselector/ExhaustedPool.kt of FolkiDevv/Crown (Crown#138).
namespace Crown::AutoSelector {
    // Whether plan builds exactly the members running now: built, the generator having left out rejected (it leaves
    // them out again). False when the plan failed.
    bool BuildsSame(const Configs::AutoSelectorPlan &plan, const QList<int> &built, const QList<int> &rejected);

    // Whether a rebuild of plan may run other members than built: the pool holds more than one build (the rule of the
    // rebuild behind hops), or the build already differs, e.g. a subscription added servers. A failed result only ranks
    // a member last, so a pool that fits in one build is built whole again.
    bool RebuildCanChange(const Configs::AutoSelectorPlan &plan, const QList<int> &built, const QList<int> &rejected);

    // A stored URL-test result: Profile::latency and its unix seconds (Profile::latency_at).
    struct StoredResult {
        int latency = 0;
        qint64 atS = 0;
    };

    // The members of stale a rebuild URL-tests again: all but those whose stored result is a failure recorded within
    // pauseS before nowS, the pause since the previous rebuild of this outage (0 on its first one). Their failure is
    // that recent because the core's probes found it (persisted health) or the last rebuild measured it.
    QList<int> Retested(const QList<int> &stale, const QHash<int, StoredResult> &results, int pauseS, qint64 nowS);

    // Any thread, from the start worker once the core accepted the config: the members of the plan's build the
    // generator left out (invalid, unfit for the hops). A new build also ends KeptExhausted.
    void NoteBuilt(int selectorID, const QList<int> &rejected);

    // What onPoolExhausted does with the running selector.
    struct Rebuild {
        // False: a rebuild would run the same members, so the core keeps running and rechecks them (KeepExhausted).
        bool canChange = false;
        // The members of the last build to URL-test again (Retested); the others keep their fresh failure.
        QList<int> retested;
    };

    // The selector thread of AutoSelectorController (it plans). pauseS: as for Retested.
    Rebuild PlanRebuild(const std::shared_ptr<Configs::Profile> &selector, int pauseS);

    // Off the main thread, after the ranking sweep of a rebuild: whether the reranked pool builds the members that ran,
    // so the restart would change nothing.
    bool RerankedSame(const std::shared_ptr<Configs::Profile> &selector);

    // Off the main thread (it calls the core): every member of selectorID fails and no other one can be built. The core
    // keeps running, so no connection drops, and probes them all now; KeptExhausted holds until a member answers.
    void KeepExhausted(int selectorID);

    // Any thread: a member of selectorID answered, or the selector stopped (-1: every selector).
    void NoteAnswered(int selectorID);

    // Any thread: whether the status window says that the core is kept and its members are checked again.
    bool KeptExhausted(int selectorID);

    // The monitor's thread, before it reports an exhausted pool: the «Авто» network check found no internet in the
    // network now a short while ago (CrownQueryAutoState.network_unusable, ruled by the core), so no server can answer
    // and no rebuild can help. Logs why when true.
    bool KeepForNoInternet();
} // namespace Crown::AutoSelector
