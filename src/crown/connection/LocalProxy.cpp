#include "src/crown/connection/LocalProxy.h"

#include <QHostAddress>

namespace Crown::LocalProxy {

    QString Endpoint(const QString &listenAddress, int port) {
        if (port <= 0 || port > 65535) return {};
        QString host = listenAddress.trimmed();
        const QHostAddress address(host);
        if (host.isEmpty() || address == QHostAddress::AnyIPv4 || address == QHostAddress::AnyIPv6) {
            host = QStringLiteral("127.0.0.1");
        } else if (address.protocol() == QAbstractSocket::IPv6Protocol) {
            host = QLatin1Char('[') + address.toString() + QLatin1Char(']');
        }
        return host + QLatin1Char(':') + QString::number(port);
    }

}
