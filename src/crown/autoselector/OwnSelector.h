#pragma once

// Crown's own auto-select in the core (ADR 0013, #205): with the flag on, the auto-selectors Crown builds («Авто»,
// «Авто · белые списки», the chosen country) run on the core's crown-auto-selector instead of auto-selector
// (CrownPrepareStart.crown_auto_selector, country_selector_tags). The flag lives in CrownSettings without a switch in the
// interface: it is for the measurements of the epic #201 and goes once the type becomes the main one (#208).
namespace Crown::AutoSelector {
    // CrownSettings key: true turns the flag on; absent or anything else leaves it off.
    inline constexpr auto kOwnSelectorKey = "crown_auto_selector";
    // The Crown::Managed key of the country selector (Crown::Servers::ServerChoice).
    inline constexpr auto kCountryProfileKey = "servers.country";

    // Main thread, once at startup: reads the flag and the country selector's id and follows their changes.
    void InstallOwnSelector();

    // Any thread: whether the flag is on.
    bool OwnSelectorOn();

    // Any thread: whether selectorID is the country selector.
    bool IsCountry(int selectorID);
} // namespace Crown::AutoSelector
