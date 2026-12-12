#include "OsPlatform.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QHash>
#include <QRegularExpression>
#include <QStandardPaths>

namespace Crown::Repair::Os::Platform {
    namespace {
        constexpr char kLinuxGnomeSlot[] = "gnome";
        constexpr char kLinuxKdeSlot[] = "kde";
        // /proc/net/tcp state TCP_LISTEN.
        constexpr char kLinuxTcpListen[] = "0A";

        QByteArray linuxReadFile(const QString &path) {
            QFile file(path);
            if (!file.open(QIODevice::ReadOnly)) return {};
            return file.readAll();
        }

        QString linuxSysNet(const QString &name, const char *attribute) {
            return QString::fromLatin1(linuxReadFile(QStringLiteral("/sys/class/net/%1/%2").arg(name, QLatin1String(attribute)))).trimmed();
        }

        bool linuxTunnelKind(const QString &name) {
            if (QFileInfo::exists(QStringLiteral("/sys/class/net/%1/tun_flags").arg(name))) return true; // tun/tap
            const int type = linuxSysNet(name, "type").toInt();
            if (type == 65534 /* ARPHRD_NONE: WireGuard, tun */) return true;
            static const QRegularExpression prefixes(QStringLiteral("^(tun|tap|wg|utun)"));
            return prefixes.match(name).hasMatch();
        }

        bool linuxPpp(const QString &name) {
            return linuxSysNet(name, "type").toInt() == 512 /* ARPHRD_PPP */ || name.startsWith(QLatin1String("ppp"));
        }

        bool linuxUp(const QString &name) {
            bool ok = false;
            const auto flags = linuxSysNet(name, "flags").toUInt(&ok, 16);
            return ok && (flags & 0x1) != 0; // IFF_UP
        }

        bool linuxDefaultDestination(const QString &destination) {
            static const QSet<QString> defaults{QStringLiteral("default"), QStringLiteral("0.0.0.0/0"), QStringLiteral("0.0.0.0/1"),
                                                QStringLiteral("128.0.0.0/1"), QStringLiteral("::/0"), QStringLiteral("::/1"),
                                                QStringLiteral("8000::/1")};
            return defaults.contains(destination);
        }

        // "ip route show table all": every routing table, so sing-box's and WireGuard's policy tables count too.
        QSet<QString> linuxDefaultRouteDevices(const QDeadlineTimer &deadline) {
            QSet<QString> devices;
            const auto ip = QStandardPaths::findExecutable(QStringLiteral("ip"));
            bool any = false;
            if (!ip.isEmpty()) {
                for (const auto &family : {QStringLiteral("-4"), QStringLiteral("-6")}) {
                    bool ok = false;
                    const auto output = RunTool(ip, {family, QStringLiteral("-o"), QStringLiteral("route"), QStringLiteral("show"), QStringLiteral("table"), QStringLiteral("all")},
                                                deadline, &ok);
                    if (!ok) continue;
                    any = true;
                    for (const auto &line : output.split('\n', Qt::SkipEmptyParts)) {
                        auto words = line.split(' ', Qt::SkipEmptyParts);
                        if (!words.isEmpty() && words.first() == QLatin1String("unicast")) words.removeFirst();
                        if (words.isEmpty() || !linuxDefaultDestination(words.first())) continue;
                        const auto dev = words.indexOf(QLatin1String("dev"));
                        if (dev >= 0 && dev + 1 < words.size()) devices << words[dev + 1];
                    }
                }
            }
            if (any) return devices;
            // Without iproute2: the main IPv4 table.
            const auto lines = QString::fromLatin1(linuxReadFile(QStringLiteral("/proc/net/route"))).split('\n', Qt::SkipEmptyParts);
            for (qsizetype i = 1; i < lines.size(); ++i) {
                const auto fields = lines[i].split(QRegularExpression(QStringLiteral("\\s+")), Qt::SkipEmptyParts);
                if (fields.size() < 8) continue;
                const auto destination = fields[1].toUInt(nullptr, 16);
                const auto mask = fields[7].toUInt(nullptr, 16);
                // Little-endian hex: 128.0.0.0 is 00000080.
                if ((destination == 0 && mask == 0) || (mask == 0x80 && (destination == 0 || destination == 0x80))) devices << fields[0];
            }
            return devices;
        }

        QString linuxProcessName(qint64 pid) {
            const auto exe = QFileInfo(QStringLiteral("/proc/%1/exe").arg(pid)).symLinkTarget();
            // A binary replaced while it runs reads "<path> (deleted)".
            if (!exe.isEmpty()) return QFileInfo(exe.endsWith(QLatin1String(" (deleted)")) ? exe.chopped(10) : exe).fileName();
            return QString::fromUtf8(linuxReadFile(QStringLiteral("/proc/%1/comm").arg(pid))).trimmed();
        }

        QList<qint64> linuxPids() {
            QList<qint64> pids;
            for (const auto &entry : QDir(QStringLiteral("/proc")).entryList(QDir::Dirs | QDir::NoDotAndDotDot)) {
                bool ok = false;
                const auto pid = entry.toLongLong(&ok);
                if (ok) pids << pid;
            }
            return pids;
        }

        // gsettings list-recursively org.gnome.system.proxy: "<schema> <key> <value>" lines.
        QHash<QString, QString> linuxGnomeProxy(const QDeadlineTimer &deadline, QStringList &errors, bool *available) {
            QHash<QString, QString> values;
            *available = false;
            const auto gsettings = QStandardPaths::findExecutable(QStringLiteral("gsettings"));
            if (gsettings.isEmpty()) return values;
            bool ok = false;
            QString error;
            const auto output = RunTool(gsettings, {QStringLiteral("list-recursively"), QStringLiteral("org.gnome.system.proxy")}, deadline, &ok, &error);
            if (!ok) {
                errors << error;
                return values;
            }
            *available = true;
            for (const auto &line : output.split('\n', Qt::SkipEmptyParts)) {
                const auto first = line.indexOf(' ');
                const auto second = line.indexOf(' ', first + 1);
                if (first < 0 || second < 0) continue;
                auto value = line.mid(second + 1).trimmed();
                if (value.size() >= 2 && value.startsWith('\'') && value.endsWith('\'')) value = value.mid(1, value.size() - 2);
                values.insert(line.left(first) + '.' + line.mid(first + 1, second - first - 1), value);
            }
            return values;
        }

        bool linuxKdeSession() {
            const auto desktops = qEnvironmentVariable("XDG_CURRENT_DESKTOP").split(':');
            return desktops.contains(QLatin1String("KDE")) || desktops.contains(QLatin1String("Trinity"));
        }

        QString linuxKioslaverc() {
            return QStandardPaths::writableLocation(QStandardPaths::GenericConfigLocation) + QStringLiteral("/kioslaverc");
        }

        // The [Proxy Settings] group of kioslaverc.
        QHash<QString, QString> linuxKdeProxy() {
            QHash<QString, QString> values;
            bool inGroup = false;
            for (auto line : QString::fromUtf8(linuxReadFile(linuxKioslaverc())).split('\n')) {
                line = line.trimmed();
                if (line.startsWith('[')) {
                    inGroup = line == QLatin1String("[Proxy Settings]");
                    continue;
                }
                const auto equals = line.indexOf('=');
                if (!inGroup || equals <= 0) continue;
                auto key = line.left(equals).trimmed();
                // "key[$e]": a shell-expanded value; the key is the same.
                if (const auto bracket = key.indexOf('['); bracket > 0) key.truncate(bracket);
                values.insert(key, line.mid(equals + 1).trimmed());
            }
            return values;
        }

        QString linuxKwriteconfig() {
            for (const auto *name : {"kwriteconfig6", "kwriteconfig5", "kwriteconfig"}) {
                const auto path = QStandardPaths::findExecutable(QLatin1String(name));
                if (!path.isEmpty()) return path;
            }
            return {};
        }

        QString linuxSetKdeProxyType(const QString &type, const QDeadlineTimer &deadline) {
            const auto kwriteconfig = linuxKwriteconfig();
            if (kwriteconfig.isEmpty()) return QStringLiteral("kwriteconfig not found");
            bool ok = false;
            QString error;
            RunTool(kwriteconfig, {"--file", linuxKioslaverc(), "--group", "Proxy Settings", "--key", "ProxyType", type}, deadline, &ok, &error);
            if (!ok) return error;
            // Running KIO workers reread the file on this signal; without dbus-send they pick it up on restart.
            const auto dbusSend = QStandardPaths::findExecutable(QStringLiteral("dbus-send"));
            if (!dbusSend.isEmpty()) RunTool(dbusSend, {"--type=signal", "/KIO/Scheduler", "org.kde.KIO.Scheduler.reparseSlaveConfiguration", "string:''"}, deadline, &ok);
            return {};
        }

        QString linuxGnomeMode(const QDeadlineTimer &deadline, bool *ok) {
            const auto gsettings = QStandardPaths::findExecutable(QStringLiteral("gsettings"));
            *ok = false;
            if (gsettings.isEmpty()) return {};
            auto mode = RunTool(gsettings, {"get", "org.gnome.system.proxy", "mode"}, deadline, ok).trimmed();
            if (mode.size() >= 2 && mode.startsWith('\'')) mode = mode.mid(1, mode.size() - 2);
            return mode;
        }

        QString linuxSetGnomeMode(const QString &mode, const QDeadlineTimer &deadline) {
            const auto gsettings = QStandardPaths::findExecutable(QStringLiteral("gsettings"));
            if (gsettings.isEmpty()) return QStringLiteral("gsettings not found");
            bool ok = false;
            QString error;
            RunTool(gsettings, {"set", "org.gnome.system.proxy", "mode", mode}, deadline, &ok, &error);
            return ok ? QString() : error;
        }
    } // namespace

    QList<RouteInterface> DefaultRouteTunnels(const QDeadlineTimer &deadline) {
        QList<RouteInterface> tunnels;
        // A PPP default route is a VPN (PPTP, L2TP) only beside another default route; alone it is the internet
        // connection itself (PPPoE).
        QList<RouteInterface> ppp;
        bool otherDefault = false;
        for (const auto &device : linuxDefaultRouteDevices(deadline)) {
            if (device == QLatin1String("lo") || !linuxUp(device)) continue;
            if (linuxPpp(device)) ppp << RouteInterface{device, {}};
            else if (linuxTunnelKind(device)) tunnels << RouteInterface{device, {}};
            else otherDefault = true;
        }
        if (otherDefault) tunnels << ppp;
        return tunnels;
    }

    QList<ProcessEntry> Processes(const QDeadlineTimer &deadline) {
        QList<ProcessEntry> processes;
        for (const auto pid : linuxPids()) {
            if (deadline.hasExpired()) break;
            const auto name = linuxProcessName(pid);
            if (!name.isEmpty()) processes << ProcessEntry{pid, name};
        }
        return processes;
    }

    QList<PortListener> Listeners(const QSet<int> &ports, const QDeadlineTimer &deadline, bool *tableRead) {
        // Every socket of the network namespace is in /proc/net/tcp{,6}; only their owners need /proc/<pid>/fd access.
        QHash<QString, int> inodes; // socket inode -> port
        if (tableRead != nullptr) *tableRead = true;
        for (const auto *table : {"/proc/net/tcp", "/proc/net/tcp6"}) {
            const auto lines = QString::fromLatin1(linuxReadFile(QLatin1String(table))).split('\n', Qt::SkipEmptyParts);
            // Each table has a header line; /proc/net/tcp6 is missing only without IPv6.
            if (lines.isEmpty() && tableRead != nullptr && QFileInfo::exists(QLatin1String(table))) *tableRead = false;
            for (qsizetype i = 1; i < lines.size(); ++i) {
                const auto fields = lines[i].split(' ', Qt::SkipEmptyParts);
                if (fields.size() < 10 || fields[3] != QLatin1String(kLinuxTcpListen)) continue;
                const auto colon = fields[1].lastIndexOf(':');
                const int port = fields[1].mid(colon + 1).toInt(nullptr, 16);
                if (!ports.isEmpty() && !ports.contains(port)) continue;
                inodes.insert(fields[9], port);
            }
        }
        QList<PortListener> listeners;
        if (inodes.isEmpty()) return listeners;
        QHash<int, bool> owned;
        for (const auto pid : linuxPids()) {
            if (deadline.hasExpired()) break;
            const QDir fds(QStringLiteral("/proc/%1/fd").arg(pid));
            for (const auto &fd : fds.entryList(QDir::System | QDir::NoDotAndDotDot)) {
                if (deadline.hasExpired()) break;
                const auto target = QFile::symLinkTarget(fds.filePath(fd));
                const auto open = target.lastIndexOf('[');
                if (open < 0 || !target.contains(QLatin1String("socket:"))) continue;
                const auto inode = target.mid(open + 1, target.size() - open - 2);
                if (!inodes.contains(inode)) continue;
                const int port = inodes.value(inode);
                owned[port] = true;
                listeners << PortListener{port, pid, linuxProcessName(pid), QFileInfo(QStringLiteral("/proc/%1/exe").arg(pid)).symLinkTarget()};
            }
        }
        // Another user's (or root's) socket: listening, owner unknown.
        for (auto it = inodes.cbegin(); it != inodes.cend(); ++it) {
            if (!owned.contains(it.value())) {
                owned[it.value()] = true;
                listeners << PortListener{it.value(), 0, {}, {}};
            }
        }
        return listeners;
    }

    QList<ProxySlot> ReadProxySlots(const QDeadlineTimer &deadline, QStringList &errors) {
        QList<ProxySlot> slotList;
        bool gnome = false;
        const auto values = linuxGnomeProxy(deadline, errors, &gnome);
        if (gnome) {
            ProxySlot slot;
            slot.id = QLatin1String(kLinuxGnomeSlot);
            for (const auto *protocol : {"http", "https", "socks"}) {
                const auto prefix = QStringLiteral("org.gnome.system.proxy.%1.").arg(QLatin1String(protocol));
                const auto host = values.value(prefix + "host");
                const int port = values.value(prefix + "port").toInt();
                if (host.isEmpty() || port <= 0) continue;
                auto endpoint = ParseEndpoint(host, QLatin1String(protocol));
                endpoint.port = port;
                slot.endpoints << endpoint;
            }
            slot.enabled = values.value(QStringLiteral("org.gnome.system.proxy.mode")) == QLatin1String("manual") && !slot.endpoints.isEmpty();
            slotList << slot;
        }
        if (linuxKdeSession()) {
            const auto kde = linuxKdeProxy();
            ProxySlot slot;
            slot.id = QLatin1String(kLinuxKdeSlot);
            for (const auto *key : {"httpProxy", "httpsProxy", "socksProxy"}) {
                const auto value = kde.value(QLatin1String(key));
                if (value.isEmpty()) continue;
                const auto endpoint = ParseEndpoint(value, {});
                if (!endpoint.host.isEmpty()) slot.endpoints << endpoint;
            }
            slot.enabled = kde.value(QStringLiteral("ProxyType")) == QLatin1String("1") && !slot.endpoints.isEmpty();
            slotList << slot;
        }
        return slotList;
    }

    QJsonObject DisableProxySlots(const QStringList &ids, const QDeadlineTimer &deadline, QStringList &errors) {
        QJsonObject before;
        if (ids.contains(QLatin1String(kLinuxGnomeSlot))) {
            bool ok = false;
            const auto mode = linuxGnomeMode(deadline, &ok);
            if (ok && mode == QLatin1String("manual")) {
                if (auto e = linuxSetGnomeMode(QStringLiteral("none"), deadline); e.isEmpty()) before[kLinuxGnomeSlot] = QJsonObject{{"mode", mode}};
                else errors << e;
            }
        }
        if (ids.contains(QLatin1String(kLinuxKdeSlot))) {
            const auto type = linuxKdeProxy().value(QStringLiteral("ProxyType"));
            if (type == QLatin1String("1")) {
                if (auto e = linuxSetKdeProxyType(QStringLiteral("0"), deadline); e.isEmpty()) before[kLinuxKdeSlot] = QJsonObject{{"type", type}};
                else errors << e;
            }
        }
        return before;
    }

    bool SlotStillDisabled(const QString &id, const QJsonObject &, const QDeadlineTimer &deadline) {
        if (id == QLatin1String(kLinuxGnomeSlot)) {
            bool ok = false;
            return linuxGnomeMode(deadline, &ok) == QLatin1String("none") && ok;
        }
        if (id == QLatin1String(kLinuxKdeSlot)) return linuxKdeProxy().value(QStringLiteral("ProxyType")) == QLatin1String("0");
        return false;
    }

    QString RestoreProxySlot(const QString &id, const QJsonObject &, const QDeadlineTimer &deadline) {
        // Only what DisableProxySlots switched off goes back on (it does so only from manual), whatever the snapshot says.
        if (id == QLatin1String(kLinuxGnomeSlot)) return linuxSetGnomeMode(QStringLiteral("manual"), deadline);
        if (id == QLatin1String(kLinuxKdeSlot)) return linuxSetKdeProxyType(QStringLiteral("1"), deadline);
        return QStringLiteral("%1: unknown proxy setting").arg(id);
    }
} // namespace Crown::Repair::Os::Platform
