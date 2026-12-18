#include "OsPlatform.h"

#include <QHash>
#include <QJsonValue>
#include <QRegularExpression>

#include <algorithm>
#include <iterator>
#include <string>
#include <vector>

#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <iphlpapi.h>
#include <netioapi.h>
#include <tlhelp32.h>
#include <wininet.h>
#include <ras.h>
#include <raserror.h>

namespace Crown::Repair::Os::Platform {
    namespace {
        constexpr char kWinLanSlot[] = "lan";
        constexpr char kWinRasPrefix[] = "ras:";

        // Adapters of the kind VPNs install; IF_TYPE_TUNNEL also covers the OS's own Teredo/6to4/IP-HTTPS/ISATAP ones.
        // netwatch keeps such an adapter from being the physical network by the same words (core/crown/netwatch/adapter.go,
        // whose test reads both lists from here): change them together.
        bool winTunnelKind(const IP_ADAPTER_ADDRESSES &adapter) {
            const auto description = QString::fromWCharArray(adapter.Description).toLower();
            const auto name = QString::fromWCharArray(adapter.FriendlyName).toLower();
            for (const auto *system : {"teredo", "6to4", "isatap", "ip-https", "hyper-v", "loopback"}) {
                if (description.contains(QLatin1String(system))) return false;
            }
            if (adapter.IfType == IF_TYPE_PROP_VIRTUAL || adapter.IfType == IF_TYPE_TUNNEL) return true;
            for (const auto *word : {"wintun", "wireguard", "tap-windows", "tap-win32", "openvpn", "vpn", "tunnel"}) {
                if (description.contains(QLatin1String(word)) || name.contains(QLatin1String(word))) return true;
            }
            return false;
        }

        bool winDefaultPrefix(const IP_ADDRESS_PREFIX &prefix) {
            const auto &address = prefix.Prefix;
            if (prefix.PrefixLength == 0) return true;
            if (prefix.PrefixLength != 1) return false;
            // 0/1 and 128/1, ::/1 and 8000::/1: the halves VPNs install to win over the physical default route.
            // Only the top bit may be set; the next hop is not checked, since TUN routes are on-link.
            const unsigned char *bytes = nullptr;
            int size = 0;
            if (address.si_family == AF_INET) {
                bytes = reinterpret_cast<const unsigned char *>(&address.Ipv4.sin_addr);
                size = 4;
            } else if (address.si_family == AF_INET6) {
                bytes = address.Ipv6.sin6_addr.u.Byte;
                size = 16;
            } else {
                return false;
            }
            if ((bytes[0] & 0x7f) != 0) return false;
            return std::all_of(bytes + 1, bytes + size, [](unsigned char b) { return b == 0; });
        }

        std::vector<std::wstring> winRasConnections(QStringList &errors) {
            std::vector<std::wstring> names;
            DWORD bytes = 0;
            DWORD count = 0;
            std::vector<RASENTRYNAMEW> entries;
            DWORD ret = RasEnumEntriesW(nullptr, nullptr, nullptr, &bytes, &count);
            if (ret == ERROR_BUFFER_TOO_SMALL) {
                entries.resize(bytes / sizeof(RASENTRYNAMEW) + 1);
                entries[0].dwSize = sizeof(RASENTRYNAMEW);
                bytes = static_cast<DWORD>(entries.size() * sizeof(RASENTRYNAMEW));
                ret = RasEnumEntriesW(nullptr, nullptr, entries.data(), &bytes, &count);
            }
            if (ret != ERROR_SUCCESS) {
                errors << QString("RasEnumEntries failed (%1)").arg(ret);
                return names;
            }
            for (DWORD i = 0; i < count; ++i) names.emplace_back(entries[i].szEntryName);
            return names;
        }

        std::wstring winConnectionOf(const QString &id) {
            if (id == QLatin1String(kWinLanSlot)) return {};
            return id.mid(int(std::char_traits<char>::length(kWinRasPrefix))).toStdWString();
        }

        QString winSlotOf(const std::wstring &connection) {
            return connection.empty() ? QString(kWinLanSlot) : QString(kWinRasPrefix) + QString::fromStdWString(connection);
        }

        struct WinProxyOptions {
            bool ok = false;
            DWORD error = 0;
            DWORD flags = 0;
            QString server;
        };

        // FLAGS is what WinINet applies; the user-interface FLAGS_UI may differ only in the auto-detect bit.
        WinProxyOptions winReadOptions(std::wstring connection) {
            INTERNET_PER_CONN_OPTIONW options[2]{};
            options[0].dwOption = INTERNET_PER_CONN_FLAGS;
            options[1].dwOption = INTERNET_PER_CONN_PROXY_SERVER;
            INTERNET_PER_CONN_OPTION_LISTW list{};
            list.dwSize = sizeof(list);
            list.pszConnection = connection.empty() ? nullptr : connection.data();
            list.dwOptionCount = 2;
            list.pOptions = options;
            DWORD size = sizeof(list);
            WinProxyOptions result;
            if (!InternetQueryOptionW(nullptr, INTERNET_OPTION_PER_CONNECTION_OPTION, &list, &size)) {
                result.error = GetLastError();
                return result;
            }
            result.ok = true;
            result.flags = options[0].Value.dwValue;
            if (options[1].Value.pszValue != nullptr) {
                result.server = QString::fromWCharArray(options[1].Value.pszValue);
                GlobalFree(options[1].Value.pszValue);
            }
            return result;
        }

        // The error of the write, 0 on success.
        DWORD winWriteFlags(std::wstring connection, DWORD flags) {
            INTERNET_PER_CONN_OPTIONW option{};
            option.dwOption = INTERNET_PER_CONN_FLAGS;
            option.Value.dwValue = flags;
            INTERNET_PER_CONN_OPTION_LISTW list{};
            list.dwSize = sizeof(list);
            list.pszConnection = connection.empty() ? nullptr : connection.data();
            list.dwOptionCount = 1;
            list.pOptions = &option;
            const DWORD error = InternetSetOptionW(nullptr, INTERNET_OPTION_PER_CONNECTION_OPTION, &list, sizeof(list)) ? 0 : GetLastError();
            InternetSetOptionW(nullptr, INTERNET_OPTION_SETTINGS_CHANGED, nullptr, 0);
            InternetSetOptionW(nullptr, INTERNET_OPTION_PROXY_SETTINGS_CHANGED, nullptr, 0);
            InternetSetOptionW(nullptr, INTERNET_OPTION_REFRESH, nullptr, 0);
            return error;
        }

        // "host:port", "http=host:port;https=host:port;socks=host:port", "http://host:port".
        QList<ProxyEndpoint> winEndpoints(const QString &server) {
            QList<ProxyEndpoint> endpoints;
            for (const auto &part : server.split(QRegularExpression("[;\\s]+"), Qt::SkipEmptyParts)) {
                const auto equals = part.indexOf('=');
                if (equals > 0) endpoints << ParseEndpoint(part.mid(equals + 1), part.left(equals).toLower());
                else endpoints << ParseEndpoint(part, {});
            }
            return endpoints;
        }

        QHash<qint64, QString> winProcessNames() {
            QHash<qint64, QString> names;
            const HANDLE snapshot = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
            if (snapshot == INVALID_HANDLE_VALUE) return names;
            PROCESSENTRY32W entry{};
            entry.dwSize = sizeof(entry);
            for (BOOL more = Process32FirstW(snapshot, &entry); more; more = Process32NextW(snapshot, &entry)) {
                names.insert(entry.th32ProcessID, QString::fromWCharArray(entry.szExeFile));
            }
            CloseHandle(snapshot);
            return names;
        }

        template <typename Table, typename Row>
        bool winCollectListeners(ULONG family, const QSet<int> &ports, QList<PortListener> &out, const QHash<qint64, QString> &names) {
            DWORD size = 0;
            std::vector<char> buffer;
            DWORD ret = ERROR_INSUFFICIENT_BUFFER;
            for (int attempt = 0; attempt < 3 && ret == ERROR_INSUFFICIENT_BUFFER; ++attempt) {
                buffer.resize(size);
                ret = GetExtendedTcpTable(size == 0 ? nullptr : buffer.data(), &size, FALSE, family, TCP_TABLE_OWNER_PID_LISTENER, 0);
            }
            if (ret != NO_ERROR) return false;
            const auto *table = reinterpret_cast<const Table *>(buffer.data());
            for (DWORD i = 0; i < table->dwNumEntries; ++i) {
                const Row &row = table->table[i];
                const int port = ntohs(static_cast<u_short>(row.dwLocalPort));
                if (!ports.isEmpty() && !ports.contains(port)) continue;
                const bool known = std::any_of(out.cbegin(), out.cend(), [&](const PortListener &l) { return l.port == port && l.pid == row.dwOwningPid; });
                if (known) continue;
                out << PortListener{port, static_cast<qint64>(row.dwOwningPid), names.value(row.dwOwningPid), {}};
            }
            return true;
        }
    } // namespace

    QList<RouteInterface> DefaultRouteTunnels(const QDeadlineTimer &) {
        QSet<quint64> routed;
        PMIB_IPFORWARD_TABLE2 routes = nullptr;
        if (GetIpForwardTable2(AF_UNSPEC, &routes) == NO_ERROR) {
            for (ULONG i = 0; i < routes->NumEntries; ++i) {
                const auto &row = routes->Table[i];
                if (winDefaultPrefix(row.DestinationPrefix)) routed << row.InterfaceLuid.Value;
            }
            FreeMibTable(routes);
        }

        QList<RouteInterface> tunnels;
        ULONG size = 32 * 1024;
        std::vector<char> buffer;
        ULONG ret = ERROR_BUFFER_OVERFLOW;
        for (int attempt = 0; attempt < 3 && ret == ERROR_BUFFER_OVERFLOW; ++attempt) {
            buffer.resize(size);
            ret = GetAdaptersAddresses(AF_UNSPEC, GAA_FLAG_SKIP_ANYCAST | GAA_FLAG_SKIP_MULTICAST | GAA_FLAG_SKIP_DNS_SERVER, nullptr,
                                       reinterpret_cast<PIP_ADAPTER_ADDRESSES>(buffer.data()), &size);
        }
        if (ret != NO_ERROR) return tunnels;
        // A PPP default route is a VPN (PPTP/L2TP/SSTP/IKEv2) only beside another default route; alone it is the
        // internet connection itself (PPPoE).
        QList<RouteInterface> ppp;
        bool otherDefault = false;
        for (auto *adapter = reinterpret_cast<PIP_ADAPTER_ADDRESSES>(buffer.data()); adapter != nullptr; adapter = adapter->Next) {
            if (adapter->OperStatus != IfOperStatusUp || adapter->IfType == IF_TYPE_SOFTWARE_LOOPBACK) continue;
            if (!routed.contains(adapter->Luid.Value)) continue;
            const RouteInterface route{QString::fromWCharArray(adapter->FriendlyName), QString::fromWCharArray(adapter->Description)};
            if (adapter->IfType == IF_TYPE_PPP) ppp << route;
            else if (winTunnelKind(*adapter)) tunnels << route;
            else otherDefault = true;
        }
        if (otherDefault) tunnels << ppp;
        return tunnels;
    }

    QList<ProcessEntry> Processes(const QDeadlineTimer &) {
        QList<ProcessEntry> processes;
        const auto names = winProcessNames();
        for (auto it = names.cbegin(); it != names.cend(); ++it) processes << ProcessEntry{it.key(), it.value()};
        return processes;
    }

    QList<PortListener> Listeners(const QSet<int> &ports, const QDeadlineTimer &, bool *tableRead) {
        QList<PortListener> listeners;
        const auto names = winProcessNames();
        const bool v4 = winCollectListeners<MIB_TCPTABLE_OWNER_PID, MIB_TCPROW_OWNER_PID>(AF_INET, ports, listeners, names);
        const bool v6 = winCollectListeners<MIB_TCP6TABLE_OWNER_PID, MIB_TCP6ROW_OWNER_PID>(AF_INET6, ports, listeners, names);
        if (tableRead != nullptr) *tableRead = v4 && v6;
        return listeners;
    }

    QList<ProxySlot> ReadProxySlots(const QDeadlineTimer &deadline, QStringList &errors) {
        std::vector<std::wstring> connections{std::wstring()};
        for (auto &name : winRasConnections(errors)) connections.push_back(std::move(name));
        QList<ProxySlot> slotList;
        for (const auto &connection : connections) {
            if (deadline.hasExpired()) {
                errors << QStringLiteral("proxy slots: deadline passed, the rest not read");
                break;
            }
            const auto options = winReadOptions(connection);
            if (!options.ok) {
                errors << QString("%1: InternetQueryOption failed (%2)").arg(winSlotOf(connection)).arg(options.error);
                continue;
            }
            ProxySlot slot;
            slot.id = winSlotOf(connection);
            slot.enabled = (options.flags & PROXY_TYPE_PROXY) != 0 && !options.server.trimmed().isEmpty();
            slot.endpoints = winEndpoints(options.server);
            slotList << slot;
        }
        return slotList;
    }

    QJsonObject DisableProxySlots(const QStringList &ids, const QDeadlineTimer &deadline, QStringList &errors) {
        QJsonObject before;
        for (const auto &id : ids) {
            if (deadline.hasExpired()) {
                errors << QStringLiteral("proxy slots: deadline passed, the rest left as is");
                break;
            }
            const auto connection = winConnectionOf(id);
            const auto options = winReadOptions(connection);
            if (!options.ok || (options.flags & PROXY_TYPE_PROXY) == 0) continue;
            // Only the proxy bit: auto-detect and the PAC script the user has there stay.
            if (const auto error = winWriteFlags(connection, (options.flags & ~DWORD(PROXY_TYPE_PROXY)) | PROXY_TYPE_DIRECT); error != 0) {
                errors << QString("%1: InternetSetOption failed (%2)").arg(id).arg(error);
                continue;
            }
            before[id] = QJsonObject{{"flags", static_cast<qint64>(options.flags)}, {"server", options.server}};
        }
        return before;
    }

    bool SlotStillDisabled(const QString &id, const QJsonObject &before, const QDeadlineTimer &) {
        const auto options = winReadOptions(winConnectionOf(id));
        return options.ok && (options.flags & PROXY_TYPE_PROXY) == 0 && options.server == before.value("server").toString();
    }

    QString RestoreProxySlot(const QString &id, const QJsonObject &before, const QDeadlineTimer &) {
        const auto connection = winConnectionOf(id);
        const auto options = winReadOptions(connection);
        if (!options.ok) return QString("%1: InternetQueryOption failed (%2)").arg(id).arg(options.error);
        // The proxy bit back; the auto-detect/PAC bits as they are now.
        const DWORD flags = options.flags | PROXY_TYPE_PROXY;
        if (const auto error = winWriteFlags(connection, flags); error != 0) return QString("%1: InternetSetOption failed (%2)").arg(id).arg(error);
        return {};
    }
} // namespace Crown::Repair::Os::Platform
