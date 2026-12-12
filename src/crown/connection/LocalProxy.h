#pragma once

#include <QString>

// The core's mixed inbound, HTTP and SOCKS5 on one port (Throne's inbound_address and inbound_socks_port, by default
// 127.0.0.1:2080). The core opens it with every connection method; with «Только прокси» (#165) it is the only way into the
// VPN. Pure: the callers read Throne's settings.
namespace Crown::LocalProxy {

    // The address a program on this computer types in: "127.0.0.1:2080". A listen address for every interface (0.0.0.0,
    // ::, empty) is reached at 127.0.0.1; an IPv6 address goes in brackets. Empty when the port is not a port.
    QString Endpoint(const QString &listenAddress, int port);

}
