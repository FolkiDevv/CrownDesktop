#pragma once

namespace Configs {
    class BuildConfigResult;
}

// What the client tells the core about a config before it starts it (CrownPrepareStart, core/crown/api/crown.proto).
// The hook in Throne's StartCoordinator calls it right before every Start, so each Start gets its own request and none
// is left over for the next one.
namespace Crown::Connection {

    // Any thread (the start worker): sends CrownPrepareStart for the config in result. managed_selector_tags names the
    // groups of the managed «Авто» and «Авто · белые списки» built into it (#32), so the core tunes their checks
    // (core/crown/autotune); auto_selector_tag and auto_whitelist_selector_tag say which is which. A config without
    // them gets an empty request: the core runs it as it is. A core that does not answer only logs: the Start goes on
    // untuned.
    void PrepareStart(const Configs::BuildConfigResult &result);

}
