#pragma once

// A test driver for the OS checks of «Починка» (#90), for the live checks in the test VM; built only with
// -DCROWN_REPAIR_OS_PROBE=ON, never in a release. The app never runs it on its
// own. With CROWN_REPAIR_OS_PROBE set, Crown runs its commands in order instead of starting, appends one JSON line per
// command to CROWN_REPAIR_OS_PROBE_OUT (default: repair-os-probe.jsonl next to the executable) and exits.
//
// Commands (comma-separated): other_vpn, proxy_port, read_proxy, clear, still_cleared, restore, pick_port,
// set_proxy=<host>:<port> (SystemProxy_Apply, as a crashed Crown or Throne would leave it). clear keeps its snapshot in
// <out>.snapshot.json for a later restore. Inputs: Crown's port and address from its settings (or
// CROWN_REPAIR_OS_PROBE_PORT), CROWN_REPAIR_OS_PROBE_METHOD (tun | system_proxy), CROWN_REPAIR_OS_PROBE_CONNECTED=1,
// CROWN_REPAIR_OS_PROBE_OWN_TUN=1.
namespace Crown::Repair::Os {
    // Before the engine starts: true when the probe ran, and the caller then exits without starting the app.
    bool RunProbeFromEnvironment();
} // namespace Crown::Repair::Os
