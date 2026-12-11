#include "OsPlatform.h"

#include <QFileInfo>
#include <QHash>
#include <QRegularExpression>

namespace Crown::Repair::Os::Platform {
    namespace {
        constexpr char kMacNetworksetup[] = "/usr/sbin/networksetup";

        struct MacProxyKind {
            const char *slot;
            const char *get;
            const char *setState;
            const char *scheme;
        };

        constexpr MacProxyKind kMacProxyKinds[] = {
            {"web", "-getwebproxy", "-setwebproxystate", "http"},
            {"secureweb", "-getsecurewebproxy", "-setsecurewebproxystate", "https"},
            {"socks", "-getsocksfirewallproxy", "-setsocksfirewallproxystate", "socks"},
        };

        const MacProxyKind *macKindOf(const QString &id, QString *service) {
            const auto bar = id.lastIndexOf('|');
            if (bar < 0) return nullptr;
            *service = id.left(bar);
            for (const auto &kind : kMacProxyKinds) {
                if (id.mid(bar + 1) == QLatin1String(kind.slot)) return &kind;
            }
            return nullptr;
        }

        // The first line is a legend; a leading '*' marks a disabled service.
        QStringList macServices(const QDeadlineTimer &deadline, QStringList &errors) {
            bool ok = false;
            QString error;
            const auto output = RunTool(QLatin1String(kMacNetworksetup), {QStringLiteral("-listallnetworkservices")}, deadline, &ok, &error);
            if (!ok) {
                errors << error;
                return {};
            }
            const auto lines = output.split('\n', Qt::SkipEmptyParts);
            QStringList services;
            for (qsizetype i = 1; i < lines.size(); ++i) {
                if (!lines[i].startsWith('*')) services << lines[i];
            }
            return services;
        }

        struct MacProxy {
            bool ok = false;
            bool enabled = false;
            QString server;
            int port = 0;
        };

        // "Enabled: Yes\nServer: 127.0.0.1\nPort: 2080\nAuthenticated Proxy Enabled: 0".
        MacProxy macReadProxy(const QString &service, const MacProxyKind &kind, const QDeadlineTimer &deadline, QString *error = nullptr) {
            MacProxy proxy;
            const auto output = RunTool(QLatin1String(kMacNetworksetup), {QLatin1String(kind.get), service}, deadline, &proxy.ok, error);
            for (const auto &line : output.split('\n', Qt::SkipEmptyParts)) {
                const auto colon = line.indexOf(':');
                if (colon < 0) continue;
                const auto key = line.left(colon).trimmed();
                const auto value = line.mid(colon + 1).trimmed();
                if (key == QLatin1String("Enabled")) proxy.enabled = value == QLatin1String("Yes");
                else if (key == QLatin1String("Server")) proxy.server = value;
                else if (key == QLatin1String("Port")) proxy.port = value.toInt();
            }
            return proxy;
        }

        QString macSetState(const QString &service, const MacProxyKind &kind, const char *state, const QDeadlineTimer &deadline) {
            bool ok = false;
            QString error;
            RunTool(QLatin1String(kMacNetworksetup), {QLatin1String(kind.setState), service, QLatin1String(state)}, deadline, &ok, &error);
            return ok ? QString() : error;
        }
    } // namespace

    QList<RouteInterface> DefaultRouteTunnels(const QDeadlineTimer &deadline) {
        QList<RouteInterface> tunnels;
        bool ok = false;
        const auto output = RunTool(QStringLiteral("/usr/sbin/netstat"), {QStringLiteral("-rn")}, deadline, &ok);
        if (!ok) return tunnels;
        static const QSet<QString> defaults{QStringLiteral("default"), QStringLiteral("0/1"), QStringLiteral("128.0/1"),
                                            QStringLiteral("::/1"), QStringLiteral("8000::/1")};
        static const QRegularExpression tunnelName(QStringLiteral("^(utun|tun|tap|wg|ipsec)"));
        QSet<QString> seen;
        // A PPP default route is a VPN (L2TP) only beside another default route; alone it is the internet connection
        // itself (PPPoE).
        QList<RouteInterface> ppp;
        bool otherDefault = false;
        // "Destination Gateway Flags Netif [Expire]".
        for (const auto &line : output.split('\n', Qt::SkipEmptyParts)) {
            const auto fields = line.split(QRegularExpression(QStringLiteral("\\s+")), Qt::SkipEmptyParts);
            if (fields.size() < 4 || !defaults.contains(fields[0])) continue;
            const auto &netif = fields[3];
            const bool isPpp = netif.startsWith(QLatin1String("ppp"));
            const bool tunnel = !isPpp && tunnelName.match(netif).hasMatch();
            // The non-primary uplink keeps its default route scoped (I), and still counts as another default route.
            if (!isPpp && !tunnel) {
                otherDefault = true;
                continue;
            }
            // 'I': a route scoped to its interface (macOS keeps such IPv6 defaults on its own utuns), not the default.
            if (fields[2].contains('I') || seen.contains(netif)) continue;
            seen << netif;
            (isPpp ? ppp : tunnels) << RouteInterface{netif, {}};
        }
        if (otherDefault) tunnels << ppp;
        return tunnels;
    }

    QList<ProcessEntry> Processes(const QDeadlineTimer &deadline) {
        QList<ProcessEntry> processes;
        bool ok = false;
        const auto output = RunTool(QStringLiteral("/bin/ps"), {QStringLiteral("-axo"), QStringLiteral("pid=,comm=")}, deadline, &ok);
        for (const auto &line : output.split('\n', Qt::SkipEmptyParts)) {
            const auto trimmed = line.trimmed();
            const auto space = trimmed.indexOf(' ');
            if (space <= 0) continue;
            processes << ProcessEntry{trimmed.left(space).toLongLong(), QFileInfo(trimmed.mid(space + 1).trimmed()).fileName()};
        }
        return processes;
    }

    QList<PortListener> Listeners(const QSet<int> &ports, const QDeadlineTimer &deadline, bool *tableRead) {
        // lsof sees this user's sockets only; ProxyPortCheck asks a connection for the ports it does not show.
        QList<PortListener> listeners;
        bool ok = false;
        const auto output = RunTool(QStringLiteral("/usr/sbin/lsof"), {"-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn"}, deadline, &ok);
        // lsof also exits 1 when nothing listens, so this is a hint: ProxyPortCheck's connection decides.
        if (tableRead != nullptr) *tableRead = ok;
        qint64 pid = 0;
        QString command;
        QSet<QPair<int, qint64>> seen;
        for (const auto &line : output.split('\n', Qt::SkipEmptyParts)) {
            const auto field = line.at(0);
            const auto value = line.mid(1);
            if (field == 'p') pid = value.toLongLong();
            else if (field == 'c') command = value;
            else if (field == 'n') {
                const int port = value.mid(value.lastIndexOf(':') + 1).toInt();
                if (port <= 0 || (!ports.isEmpty() && !ports.contains(port)) || seen.contains({port, pid})) continue;
                seen.insert({port, pid});
                listeners << PortListener{port, pid, command, {}};
            }
        }
        return listeners;
    }

    QList<ProxySlot> ReadProxySlots(const QDeadlineTimer &deadline, QStringList &errors) {
        QList<ProxySlot> slotList;
        for (const auto &service : macServices(deadline, errors)) {
            for (const auto &kind : kMacProxyKinds) {
                QString error;
                const auto proxy = macReadProxy(service, kind, deadline, &error);
                if (!proxy.ok) {
                    errors << error;
                    continue;
                }
                ProxySlot slot;
                slot.id = service + '|' + QLatin1String(kind.slot);
                slot.enabled = proxy.enabled && !proxy.server.isEmpty();
                if (!proxy.server.isEmpty()) {
                    auto endpoint = ParseEndpoint(proxy.server, QLatin1String(kind.scheme));
                    if (proxy.port > 0) endpoint.port = proxy.port;
                    slot.endpoints << endpoint;
                }
                slotList << slot;
            }
        }
        return slotList;
    }

    QJsonObject DisableProxySlots(const QStringList &ids, const QDeadlineTimer &deadline, QStringList &errors) {
        QJsonObject before;
        for (const auto &id : ids) {
            QString service;
            const auto *kind = macKindOf(id, &service);
            if (kind == nullptr) continue;
            const auto proxy = macReadProxy(service, *kind, deadline);
            if (!proxy.ok || !proxy.enabled) continue;
            if (auto e = macSetState(service, *kind, "off", deadline); !e.isEmpty()) {
                errors << e;
                continue;
            }
            before[id] = QJsonObject{{"server", proxy.server}, {"port", proxy.port}};
        }
        return before;
    }

    bool SlotStillDisabled(const QString &id, const QJsonObject &before, const QDeadlineTimer &deadline) {
        QString service;
        const auto *kind = macKindOf(id, &service);
        if (kind == nullptr) return false;
        const auto proxy = macReadProxy(service, *kind, deadline);
        return proxy.ok && !proxy.enabled && proxy.server == before.value("server").toString() && proxy.port == before.value("port").toInt();
    }

    QString RestoreProxySlot(const QString &id, const QJsonObject &, const QDeadlineTimer &deadline) {
        QString service;
        const auto *kind = macKindOf(id, &service);
        if (kind == nullptr) return QStringLiteral("%1: unknown proxy setting").arg(id);
        return macSetState(service, *kind, "on", deadline);
    }
} // namespace Crown::Repair::Os::Platform
