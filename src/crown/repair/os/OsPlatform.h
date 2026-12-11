#pragma once

#include <QDeadlineTimer>
#include <QJsonObject>
#include <QList>
#include <QSet>
#include <QString>
#include <QStringList>

#include "src/crown/repair/os/ConflictCheck.h"
#include "src/crown/repair/os/OsCheck.h"
#include "src/crown/repair/os/ProxyPortCheck.h"

// Raw OS probes and actions behind the OS steps of «Починка», without any Throne state: the caller passes names and paths.
// Synchronous, for a worker thread (never the UI thread); each one returns within 10 s. OsPlatform.cpp holds the Windows
// service and firewall probes (#89) and the shared helpers; OsPlatform_win.cpp, _linux.cpp and _macos.cpp the per-OS half of
// ConflictCheck and ProxyPortCheck (#90). Internal to src/crown/repair/os.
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

    // A default route's interface: its name, and its description where the OS has one (Windows).
    struct RouteInterface {
        QString name;
        QString description;
    };

    // Up tunnel-kind interfaces carrying a default route (0/0, 0/1, 128/1, ::/0, ::/1, 8000::/1) in any table.
    QList<RouteInterface> DefaultRouteTunnels(const QDeadlineTimer &deadline);

    struct ProcessEntry {
        qint64 pid = 0;
        QString name; // the executable's file name, e.g. "Throne.exe" or "Throne"
    };

    QList<ProcessEntry> Processes(const QDeadlineTimer &deadline);

    // TCP listeners on these ports from the socket table (pid 0 where the owner is not visible). *tableRead, when given, is
    // false if the table itself could not be read: then an empty answer does not mean that nobody listens.
    QList<PortListener> Listeners(const QSet<int> &ports, const QDeadlineTimer &deadline, bool *tableRead = nullptr);

    QList<ProxySlot> ReadProxySlots(const QDeadlineTimer &deadline, QStringList &errors);

    // Switches the proxy of these slots off; returns {slot id: what to put back}, only for the slots it switched off.
    QJsonObject DisableProxySlots(const QStringList &ids, const QDeadlineTimer &deadline, QStringList &errors);

    // Whether a slot is still as DisableProxySlots left it.
    bool SlotStillDisabled(const QString &id, const QJsonObject &before, const QDeadlineTimer &deadline);

    QString RestoreProxySlot(const QString &id, const QJsonObject &before, const QDeadlineTimer &deadline);

    // Runs a tool, waiting no longer than deadline allows (and 4 s at most); stdout, or nullopt-like empty with ok false.
    QString RunTool(const QString &program, const QStringList &args, const QDeadlineTimer &deadline, bool *ok, QString *error = nullptr);

    // Parses one "host:port", "[v6]:port", "scheme://host:port" or "host port" (KDE) entry; port 0 when there is none.
    ProxyEndpoint ParseEndpoint(QString text, const QString &scheme);

} // namespace Crown::Repair::Os::Platform
