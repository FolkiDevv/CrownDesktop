#pragma once

#include "OsCheck.h"

#include <QJsonObject>
#include <QList>
#include <QSet>
#include <QString>

// «Починка», step `proxy_port` «Системный прокси и порт» (#90), and the fix primitives the run's journal (#91, #94) wraps:
// clearing a system proxy left on a dead local port (stale_proxy_cleared) and picking a free port (port_changed).
// A proxy another live app set is never touched. Synchronous, any thread but the UI one, each well within 10 s.
namespace Crown::Repair::Os {
    struct ProxyEndpoint {
        QString scheme; // "http", "https", "socks" or "" (one server for every protocol)
        QString host;
        int port = 0;

        bool isLocal() const;
    };

    // One place the OS keeps a system proxy: Windows — the LAN settings ("lan") and each dial-up/VPN connectoid
    // ("ras:<name>"); Linux — GNOME's gsettings ("gnome") and KDE's kioslaverc ("kde"); macOS — each enabled network
    // service and proxy kind ("<service>|web", "|secureweb", "|socks").
    struct ProxySlot {
        QString id;
        bool enabled = false;
        QList<ProxyEndpoint> endpoints;
    };

    struct PortListener {
        int port = 0;
        qint64 pid = 0; // 0 when the OS does not say (another user's process)
        QString process;
        QString path;
    };

    struct ProxyPortInputs {
        // Crown's local mixed/socks port and its listen address (Throne's inbound_socks_port, inbound_address).
        int port = 0;
        QString address = QStringLiteral("127.0.0.1");
        QString connectionMethod; // Method::Tun, Method::SystemProxy or Method::ProxyOnly
        bool vpnConnected = false;
        // Crown's running core (CoreProcess::EffectivePid(), the service's core); empty while none runs. Only these pids
        // and this process are Crown's; while Crown is connected, so is a listener on `port` whose owner the OS hides (a
        // root-owned core on Linux and macOS).
        QSet<qint64> ownPids;
    };

    // The system proxy as the OS has it now; error says what could not be read.
    QList<ProxySlot> ReadSystemProxy(QString *error = nullptr);

    // The TCP listeners on these ports, from the OS's socket table; a port that the table does not show but that accepts
    // a connection on 127.0.0.1 is listed with pid 0.
    QList<PortListener> ListenersOn(const QSet<int> &ports);

    // `proxy_port`:
    //  - port_busy (fail): another process listens on Crown's port; the note names it;
    //  - stale_proxy (fail): an enabled proxy points only at 127.0.0.1/localhost/::1 ports nobody listens on;
    //  - foreign_proxy (warn): an enabled proxy points at another live address (another host, or a local port another
    //    process holds); fail when the connection method is the system proxy and Crown is connected, as Crown's own
    //    proxy is then overridden;
    //  - system proxy method, connected, and no enabled proxy points at Crown's port: fail (the note says so).
    CheckResult CheckProxyPort(const ProxyPortInputs &inputs);

    // What ClearStaleProxy changed, to put back: platform data, kept as JSON so the journal can keep it on disk (#91).
    struct ProxySnapshot {
        QJsonObject data;

        bool isEmpty() const { return data.isEmpty(); }
        QJsonObject toJson() const { return data; }
        static ProxySnapshot fromJson(const QJsonObject &json) { return {json}; }
    };

    // Switches off each enabled proxy that is stale (every endpoint local and dead) and still points at the same servers
    // right before the write, leaving its server and the other settings as they are. Returns what it switched off with the values before; empty when there was
    // nothing stale. error: what failed (a slot that failed is not in the snapshot).
    ProxySnapshot ClearStaleProxy(QString *error = nullptr);

    // Whether every slot of snapshot is still as ClearStaleProxy left it (proxy off, same server): the journal's
    // compare-and-set puts the old value back only then.
    bool StillCleared(const ProxySnapshot &snapshot);

    // Switches the slots of snapshot back on; a slot that is no longer as ClearStaleProxy left it is skipped (its newer
    // value is kept). Returns what failed, empty on success.
    QString RestoreProxy(const ProxySnapshot &snapshot);

    // A free port for Crown's mixed inbound on address: the first port after `after` (up to 200 on) that no process
    // listens on and that binds, else one the OS picks; 0 when even that fails. The journal changes the setting (#91).
    int PickFreePort(const QString &address, int after);
} // namespace Crown::Repair::Os
