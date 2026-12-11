#pragma once

#include <memory>

#include <QString>

namespace Configs {
    class BuildConfigResult;
    class Profile;
}

// What the client tells the core about a config before it starts it (CrownPrepareStart, core/crown/api/crown.proto).
// The hook in Throne's StartCoordinator calls it right before every Start, so each Start gets its own request and none
// is left over for the next one.
namespace Crown::Connection {

    // The triggers of an «Авто» rebuild (CrownPrepareStart.auto_rebuild, core/crown/telemetry/connection): the reason
    // AutoSelectorController restarts a running selector, carried by Engine::StartRequest::autoRebuild.
    inline constexpr auto kRebuildExhausted = "exhausted";
    inline constexpr auto kRebuildGroupChanged = "group_changed";
    inline constexpr auto kRebuildFinishEarly = "finish_early";

    // Any thread (the start worker): sends CrownPrepareStart for the config in result, built for ent.
    // - managed_selector_tags names the groups of the managed «Авто» and «Авто · белые списки» built into it (#32), so
    //   the core tunes their checks (core/crown/autotune); auto_selector_tag and auto_whitelist_selector_tag say which
    //   is which.
    // - For the connection events (#139) it names the outbound the connection runs (server_tag) and the own servers
    //   among the started server and the members of its auto-selector (own_servers, CrownTelemetryIsOwn). restart: this
    //   Start follows the Stop the engine itself made to switch the running profile (a reconnect after a change of
    //   settings, mode or server, an «Авто» rebuild), so the core goes on with the session. autoRebuild: the trigger of
    //   the «Авто» rebuild this Start is, "" for none.
    // A core that does not answer only logs: the Start goes on untuned, its servers foreign.
    void PrepareStart(const Configs::BuildConfigResult &result, const std::shared_ptr<Configs::Profile> &ent, bool restart,
                      const QString &autoRebuild);

}
