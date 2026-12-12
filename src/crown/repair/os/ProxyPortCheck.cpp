#include "ProxyPortCheck.h"
#include "OsPlatform.h"

#include <QCoreApplication>
#include <QHash>
#include <QHostAddress>
#include <QTcpServer>
#include <QTcpSocket>

#include <algorithm>

namespace Crown::Repair::Os {
    namespace {
        constexpr int kProxyCheckBudgetMs = 9000;
        constexpr int kProxyCheckFreePortSpan = 200;

        // Whether something accepts a TCP connection on the loopback port: the socket table of macOS (lsof) does not
        // show other users' sockets. Windows and Linux tables show every socket, and a refused loopback connection takes
        // Windows ~2 s of SYN retries, so it is not asked there.
#ifdef Q_OS_MACOS
        enum class ProxyCheckProbe { Listening, Refused, Unknown };

        ProxyCheckProbe proxyCheckAccepts(int port, const QDeadlineTimer &deadline) {
            for (const auto &address : {QHostAddress(QHostAddress::LocalHost), QHostAddress(QHostAddress::LocalHostIPv6)}) {
                const auto waitMs = std::clamp<qint64>(deadline.remainingTime(), 0, 700);
                if (waitMs <= 0) return ProxyCheckProbe::Unknown;
                QTcpSocket socket;
                socket.connectToHost(address, static_cast<quint16>(port));
                const bool connected = socket.waitForConnected(static_cast<int>(waitMs));
                const auto socketError = socket.error();
                socket.abort();
                if (connected) return ProxyCheckProbe::Listening;
                // A timeout or any other error says nothing; only a refusal means nobody listens there.
                if (socketError != QAbstractSocket::ConnectionRefusedError) return ProxyCheckProbe::Unknown;
            }
            return ProxyCheckProbe::Refused;
        }
#endif

        // The listeners on ports; complete is false when it is not known whether some port has one (the socket table
        // could not be read, or the connection that decides on macOS did not get an answer): then nobody may be judged
        // gone, so no stale_proxy and nothing switched off.
        struct ProxyCheckScan {
            QList<PortListener> listeners;
            bool complete = true;
        };

        ProxyCheckScan proxyCheckListeners(const QSet<int> &ports, const QDeadlineTimer &deadline) {
            ProxyCheckScan scan;
            // An empty set would ask the platform for every listener.
            if (ports.isEmpty()) return scan;
            bool tableRead = true;
            scan.listeners = Platform::Listeners(ports, deadline, &tableRead);
#ifdef Q_OS_MACOS
            Q_UNUSED(tableRead)
            QSet<int> seen;
            for (const auto &listener : scan.listeners) seen << listener.port;
            for (const int port : ports) {
                if (seen.contains(port)) continue;
                const auto probe = proxyCheckAccepts(port, deadline);
                if (probe == ProxyCheckProbe::Listening) scan.listeners << PortListener{port, 0, {}, {}};
                else if (probe == ProxyCheckProbe::Unknown) scan.complete = false;
            }
#else
            scan.complete = tableRead;
#endif
            return scan;
        }

        bool proxyCheckOwnListener(const PortListener &listener, const ProxyPortInputs &inputs) {
            // A root-owned socket (the setuid core on Linux, the TUN core on macOS) has no visible owner: on Crown's own
            // port it is Crown's while Crown is connected, as the core listens there only then.
            if (listener.pid == 0) return listener.port == inputs.port && inputs.vpnConnected && !inputs.ownPids.isEmpty();
            return listener.pid == QCoreApplication::applicationPid() || inputs.ownPids.contains(listener.pid);
        }

        QString proxyCheckDescribe(const PortListener &listener) {
            if (listener.pid == 0) return QStringLiteral("a process this user cannot see");
            return QStringLiteral("%1 (pid %2)").arg(listener.process.isEmpty() ? QStringLiteral("?") : listener.process).arg(listener.pid);
        }

        QString proxyCheckEndpointText(const ProxyEndpoint &endpoint) {
            const auto host = endpoint.host.contains(':') ? QStringLiteral("[%1]").arg(endpoint.host) : endpoint.host;
            return QStringLiteral("%1:%2").arg(host).arg(endpoint.port);
        }

        // The local ports the enabled proxySlots point at, plus extra.
        QSet<int> proxyCheckLocalPorts(const QList<ProxySlot> &proxySlots, int extra) {
            QSet<int> ports;
            if (extra > 0) ports << extra;
            for (const auto &slot : proxySlots) {
                if (!slot.enabled) continue;
                for (const auto &endpoint : slot.endpoints) {
                    if (endpoint.isLocal() && endpoint.port > 0) ports << endpoint.port;
                }
            }
            return ports;
        }

        // An enabled slot whose endpoints are all local ports nobody listens on: what ClearStaleProxy may switch off.
        bool proxyCheckSlotStale(const ProxySlot &slot, const QHash<int, QList<PortListener>> &byPort) {
            if (!slot.enabled || slot.endpoints.isEmpty()) return false;
            return std::all_of(slot.endpoints.cbegin(), slot.endpoints.cend(), [&byPort](const ProxyEndpoint &endpoint) {
                return endpoint.isLocal() && byPort.value(endpoint.port).isEmpty();
            });
        }

        // A slot's servers, in a form to compare and keep: "scheme host:port" lines in order.
        QString proxyCheckEndpointsKey(const QList<ProxyEndpoint> &endpoints) {
            QStringList parts;
            for (const auto &endpoint : endpoints) parts << endpoint.scheme + ' ' + proxyCheckEndpointText(endpoint);
            return parts.join('\n');
        }

        QHash<QString, QString> proxyCheckEndpointsById(const QList<ProxySlot> &proxySlots) {
            QHash<QString, QString> keys;
            for (const auto &slot : proxySlots) keys.insert(slot.id, proxyCheckEndpointsKey(slot.endpoints));
            return keys;
        }

        QHash<int, QList<PortListener>> proxyCheckByPort(const QList<PortListener> &listeners) {
            QHash<int, QList<PortListener>> byPort;
            for (const auto &listener : listeners) byPort[listener.port] << listener;
            return byPort;
        }
    } // namespace

    bool ProxyEndpoint::isLocal() const {
        if (host.compare(QLatin1String("localhost"), Qt::CaseInsensitive) == 0) return true;
        const QHostAddress address(host);
        return !address.isNull() && address.isLoopback();
    }

    QList<ProxySlot> ReadSystemProxy(QString *error) {
        const QDeadlineTimer deadline(kProxyCheckBudgetMs);
        QStringList errors;
        auto proxySlots = Platform::ReadProxySlots(deadline, errors);
        if (error != nullptr) *error = errors.join("; ");
        return proxySlots;
    }

    QList<PortListener> ListenersOn(const QSet<int> &ports) {
        return proxyCheckListeners(ports, QDeadlineTimer(kProxyCheckBudgetMs)).listeners;
    }

    CheckResult CheckProxyPort(const ProxyPortInputs &inputs) {
        const QDeadlineTimer deadline(kProxyCheckBudgetMs);
        QStringList errors;
        const auto proxySlots = Platform::ReadProxySlots(deadline, errors);
        const auto scan = proxyCheckListeners(proxyCheckLocalPorts(proxySlots, inputs.port), deadline);
        const auto byPort = proxyCheckByPort(scan.listeners);
        const auto own = [&inputs](const PortListener &listener) { return proxyCheckOwnListener(listener, inputs); };

        CheckResult result;
        QStringList notes;

        QStringList holders;
        for (const auto &listener : byPort.value(inputs.port)) {
            if (!own(listener)) holders << proxyCheckDescribe(listener);
        }
        const bool portBusy = !holders.isEmpty();
        if (portBusy) {
            result.findings << QLatin1String(Key::PortBusy);
            notes << QStringLiteral("port %1 is held by %2").arg(inputs.port).arg(holders.join(", "));
        }

        bool stale = false;
        bool foreign = false;
        bool pointsAtOwn = false;
        for (const auto &slot : proxySlots) {
            if (!slot.enabled || slot.endpoints.isEmpty()) continue;
            if (scan.complete && proxyCheckSlotStale(slot, byPort)) {
                stale = true;
                QStringList dead;
                for (const auto &endpoint : slot.endpoints) dead << proxyCheckEndpointText(endpoint);
                dead.removeDuplicates();
                notes << QStringLiteral("system proxy %1 points at %2, where nothing listens").arg(slot.id, dead.join(", "));
                continue;
            }
            QStringList others;
            for (const auto &endpoint : slot.endpoints) {
                if (!endpoint.isLocal()) {
                    others << proxyCheckEndpointText(endpoint);
                    continue;
                }
                const auto listeners = byPort.value(endpoint.port);
                if (listeners.isEmpty()) continue;
                if (std::any_of(listeners.cbegin(), listeners.cend(), own)) {
                    if (endpoint.port == inputs.port) pointsAtOwn = true;
                    continue;
                }
                others << QStringLiteral("%1 (%2)").arg(proxyCheckEndpointText(endpoint), proxyCheckDescribe(listeners.first()));
            }
            if (!others.isEmpty()) {
                foreign = true;
                others.removeDuplicates();
                notes << QStringLiteral("system proxy %1 points at another app's proxy: %2").arg(slot.id, others.join(", "));
            }
        }
        if (stale) result.findings << QLatin1String(Key::StaleProxy);
        if (foreign) result.findings << QLatin1String(Key::ForeignProxy);

        const bool ownProxyMissing = inputs.connectionMethod == QLatin1String(Method::SystemProxy) && inputs.vpnConnected && !pointsAtOwn;
        if (ownProxyMissing) notes << QStringLiteral("the system proxy does not point at Crown's port %1 while Crown is connected").arg(inputs.port);

        if (portBusy || stale || ownProxyMissing) result.status = QLatin1String(Key::Fail);
        else if (foreign) result.status = QLatin1String(Key::Warn);
        if (!scan.complete) notes << QStringLiteral("the listening sockets could not be read: a stale system proxy is not judged");
        if (!errors.isEmpty()) notes << QStringLiteral("not read: ") + errors.join("; ");
        result.note = notes.join("; ");
        return result;
    }

    ProxySnapshot ClearStaleProxy(QString *error) {
        const QDeadlineTimer deadline(kProxyCheckBudgetMs);
        QStringList errors;
        const auto proxySlots = Platform::ReadProxySlots(deadline, errors);
        const auto scan = proxyCheckListeners(proxyCheckLocalPorts(proxySlots, 0), deadline);
        if (!scan.complete) errors << QStringLiteral("the listening sockets could not be read: nothing switched off");
        const auto byPort = proxyCheckByPort(scan.listeners);
        QHash<QString, QString> stale; // slot id -> the endpoints judged dead
        for (const auto &slot : proxySlots) {
            if (scan.complete && proxyCheckSlotStale(slot, byPort)) stale.insert(slot.id, proxyCheckEndpointsKey(slot.endpoints));
        }
        ProxySnapshot snapshot;
        if (stale.isEmpty()) {
            if (error != nullptr) *error = errors.join("; ");
            return snapshot;
        }
        // The listener scan takes a while: a slot another app switched to its own proxy meanwhile, or whose port an app
        // (often the one that left it) listens on again, is not touched.
        QList<ProxySlot> still;
        for (const auto &slot : Platform::ReadProxySlots(deadline, errors)) {
            if (slot.enabled && stale.contains(slot.id) && stale.value(slot.id) == proxyCheckEndpointsKey(slot.endpoints)) still << slot;
        }
        const auto scanNow = proxyCheckListeners(proxyCheckLocalPorts(still, 0), deadline);
        if (!scanNow.complete) errors << QStringLiteral("the listening sockets could not be read again: nothing switched off");
        const auto byPortNow = proxyCheckByPort(scanNow.listeners);
        QStringList ids;
        for (const auto &slot : still) {
            if (scanNow.complete && proxyCheckSlotStale(slot, byPortNow)) ids << slot.id;
        }
        if (!ids.isEmpty()) snapshot.data = Platform::DisableProxySlots(ids, deadline, errors);
        for (auto it = snapshot.data.begin(); it != snapshot.data.end(); ++it) {
            auto before = it.value().toObject();
            before[QStringLiteral("endpoints")] = stale.value(it.key());
            it.value() = before;
        }
        if (error != nullptr) *error = errors.join("; ");
        return snapshot;
    }

    bool StillCleared(const ProxySnapshot &snapshot) {
        const QDeadlineTimer deadline(kProxyCheckBudgetMs);
        QStringList errors;
        const auto current = proxyCheckEndpointsById(Platform::ReadProxySlots(deadline, errors));
        for (auto it = snapshot.data.constBegin(); it != snapshot.data.constEnd(); ++it) {
            const auto before = it.value().toObject();
            if (!current.contains(it.key()) || current.value(it.key()) != before.value(QStringLiteral("endpoints")).toString()) return false;
            if (!Platform::SlotStillDisabled(it.key(), before, deadline)) return false;
        }
        return true;
    }

    QString RestoreProxy(const ProxySnapshot &snapshot) {
        const QDeadlineTimer deadline(kProxyCheckBudgetMs);
        QStringList errors;
        const auto current = proxyCheckEndpointsById(Platform::ReadProxySlots(deadline, errors));
        for (auto it = snapshot.data.constBegin(); it != snapshot.data.constEnd(); ++it) {
            const auto before = it.value().toObject();
            // Compare and set: a slot whose server or state changed since keeps the newer value.
            if (!current.contains(it.key()) || current.value(it.key()) != before.value(QStringLiteral("endpoints")).toString()) continue;
            if (!Platform::SlotStillDisabled(it.key(), before, deadline)) continue;
            if (auto e = Platform::RestoreProxySlot(it.key(), before, deadline); !e.isEmpty()) errors << e;
        }
        return errors.join("; ");
    }

    int PickFreePort(const QString &address, int after) {
        const QDeadlineTimer deadline(kProxyCheckBudgetMs);
        QHostAddress host(address);
        if (host.isNull()) host = QHostAddress(QHostAddress::LocalHost);
        const int first = std::max(after + 1, 1024);
        const int last = std::min(first + kProxyCheckFreePortSpan - 1, 65535);
        QSet<int> candidates;
        for (int port = first; port <= last; ++port) candidates << port;
        QSet<int> busy;
        for (const auto &listener : Platform::Listeners(candidates, deadline)) busy << listener.port;
        for (int port = first; port <= last && !deadline.hasExpired(); ++port) {
            if (busy.contains(port)) continue;
            QTcpServer server;
            if (server.listen(host, static_cast<quint16>(port))) {
                server.close();
                return port;
            }
        }
        QTcpServer server;
        if (!server.listen(host, 0)) return 0;
        const int port = server.serverPort();
        server.close();
        return port;
    }
} // namespace Crown::Repair::Os
