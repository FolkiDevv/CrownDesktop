#pragma once

#ifndef Q_MOC_RUN
#include <core/crown/api/crown.pb.h>
#endif

#include <vector>

#include <QString>

// repair_run of telemetry (#109; Crown S/telemetry/RepairRunEvent.kt record): a run of «Починка» that ended, finished or
// stopped, goes to the core (CrownRepairRecordRun), which queues it while telemetry is on. The core takes the verdict
// over the results and keeps only enums, numbers and the names of own servers; the client gives it the URLs of its
// subscriptions and, for each server the results name, its name and the URL of its subscription, so the core can tell
// own from foreign by the build's hosts.
namespace Crown::Repair {

    // "user" (the screen) or "remote" (the remote change run_repair).
    inline constexpr const char *kRunTriggerUser = "user";
    inline constexpr const char *kRunTriggerRemote = "remote";

    // Sends the run off the main thread and returns at once; what the core answered goes to the log only. Main thread.
    void RecordRun(const QString &trigger, const std::vector<crown::RepairStepResult> &results, bool stopped);

} // namespace Crown::Repair
