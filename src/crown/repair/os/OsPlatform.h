#pragma once

#include <QString>
#include <QStringList>

#include "src/crown/repair/os/OsCheck.h"

// Raw Windows probes and actions behind the OS steps of «Починка», without any Throne state: the caller passes names and paths.
// Synchronous, for a worker thread (never the UI thread); each one returns within 10 s.
namespace Crown::Repair::Os::Platform {

#ifdef Q_OS_WIN
    // A task in the Task Scheduler root folder: Missing, Stopped (disabled), Running (enabled: ready or running), or Unknown.
    ServiceProbe ScheduledTask(const QString &name);

    // Enables or disables that task as the calling user, without UAC. Empty on success; otherwise a machine word
    // ("task_missing", "access_denied", "not_saved", "hresult 0x…").
    QString SetScheduledTaskEnabled(const QString &name, bool enabled);

    // Names of the Windows Firewall rules (INetFwPolicy2, the local store) that are enabled, block outbound traffic, name one
    // of programs (any case, environment variables expanded) and apply to a current profile whose firewall is on. *error is
    // set when the policy could not be read.
    QStringList FirewallOutboundBlocks(const QStringList &programs, QString *error);
#endif

} // namespace Crown::Repair::Os::Platform
