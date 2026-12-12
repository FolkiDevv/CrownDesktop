#pragma once

#include "src/crown/repair/os/OsCheck.h"

// «Брандмауэр» (step `firewall`). Synchronous: call it from a worker thread, never the UI thread; returns within 10 s.
//
// Windows: an enabled Windows Firewall rule (INetFwPolicy2, the local store) that blocks outbound traffic of Crown.exe, its
// ThroneCore.exe or the protected core copy of the elevation grant, in a current profile whose firewall is on: fail /
// firewall_block, the rule names in note. A policy that cannot be read: warn. Linux and macOS: skipped / unsupported_os.
// There is no fix: changing the firewall is the user's decision.
namespace Crown::Repair::Os {

    CheckResult CheckFirewall();

} // namespace Crown::Repair::Os
