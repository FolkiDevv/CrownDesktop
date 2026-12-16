#pragma once

// The country selector of the simple interface (Crown::Servers::ServerChoice): the start names it to the core
// (CrownPrepareStart.country_selector_tags), which runs it on crown-auto-selector like the managed «Авто» (ADR 0013).
namespace Crown::AutoSelector {
    // The Crown::Managed key of the country selector (Crown::Servers::ServerChoice).
    inline constexpr auto kCountryProfileKey = "servers.country";

    // Main thread, once at startup: reads the country selector's id and follows its changes.
    void InstallCountry();

    // Any thread: whether selectorID is the country selector.
    bool IsCountry(int selectorID);
} // namespace Crown::AutoSelector
