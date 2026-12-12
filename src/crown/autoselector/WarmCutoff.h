#pragma once

#include <QtGlobal>

// Which stored server results the managed «Авто» selectors rank by. A result says nothing about which servers work in
// another physical network, so only results taken in the network the machine is in now count, for the order of the
// pool and of the build (Configs::PlanAutoSelector). The core cuts the warm results of the same selectors at Start
// (core/crown/autotune, CrownPrepareStart.managed_selector_tags). Ports S/autoselector/WarmCutoff.kt of FolkiDevv/Crown
// (Crown#142 for Crown#126).
namespace Crown::AutoSelector {
    // CrownSettings keys: the profile ids of the managed «Авто» and «Авто · белые списки» selectors, absent for none.
    // The client that creates them (#32) writes them.
    inline constexpr auto kManagedAutoKey = "managed_auto_selector";
    inline constexpr auto kManagedAutoWhitelistKey = "managed_auto_whitelist_selector";

    // Main thread, once at startup: reads the keys and follows their changes.
    void InstallManaged();

    // Any thread: whether selectorID is one of the managed selectors.
    bool IsManaged(int selectorID);

    // Any thread: which of the managed selectors selectorID is.
    enum class ManagedKind { None, Auto, AutoWhitelist };
    ManagedKind KindOf(int selectorID);

    // Unix seconds before which a result was taken in another network, at nowS. networkSinceMs is
    // CrownQueryAutoState.network_since_ms: when the core's «Авто» session saw the physical network it is in now arrive,
    // 0 without a session or a network. Then the network is new or unknown, and no stored result counts (nowS + 1).
    qint64 WarmCutoffOf(qint64 networkSinceMs, qint64 nowS);

    // Any thread but the main one for a managed selector (it calls the core): the cutoff of selectorID at nowS, 0 when
    // every result counts (the selector is not managed, or the core did not answer).
    qint64 WarmCutoff(int selectorID, qint64 nowS);
} // namespace Crown::AutoSelector
