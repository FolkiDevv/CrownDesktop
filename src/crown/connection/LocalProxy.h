#pragma once

#include <QString>

// The core's mixed inbound, HTTP and SOCKS5 on one port (Throne's inbound_address and inbound_socks_port, by default
// 127.0.0.1:2080). Optional in TUN. With «Только прокси» (#165) it is the only way into the VPN.
namespace Configs { struct SettingsValues; }

namespace Crown::LocalProxy {

    enum class Change { Enable, Disable, RequirePassword, RemovePassword, RotatePassword };
    void Edit(Configs::SettingsValues &settings, Change change);

    // The address a program on this computer types in: "127.0.0.1:2080". A listen address for every interface (0.0.0.0,
    // ::, empty) is reached at 127.0.0.1; an IPv6 address goes in brackets. Empty when the port is not a port.
    QString Endpoint(const QString &listenAddress, int port);

    // A ready link for a program (#170): "http://127.0.0.1:2080", "socks5://user:pass@127.0.0.1:2080". The inbound's login
    // and password go in percent-encoded, and only when either is set. Empty when Endpoint is empty.
    QString Link(const QString &scheme, const QString &listenAddress, int port, const QString &user = {},
                 const QString &password = {});

    // Whether other devices may reach the port: every listen address but a loopback one (127.0.0.0/8, ::1, localhost) and
    // an empty one (sing-box then listens on 127.0.0.1).
    bool OpenToNetwork(const QString &listenAddress);

}
