#include "src/crown/connection/LocalProxy.h"

#include <QHostAddress>
#include <QUrl>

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

    QString Link(const QString &scheme, const QString &listenAddress, int port, const QString &user, const QString &password) {
        const QString endpoint = Endpoint(listenAddress, port);
        if (endpoint.isEmpty()) return {};
        QString credentials;
        if (!user.isEmpty() || !password.isEmpty()) {
            credentials = QString::fromLatin1(QUrl::toPercentEncoding(user)) + QLatin1Char(':') +
                          QString::fromLatin1(QUrl::toPercentEncoding(password)) + QLatin1Char('@');
        }
        return scheme + QStringLiteral("://") + credentials + endpoint;
    }

    bool OpenToNetwork(const QString &listenAddress) {
        const QString host = listenAddress.trimmed();
        if (host.isEmpty() || host.compare(QLatin1String("localhost"), Qt::CaseInsensitive) == 0) return false;
        const QHostAddress address(host);
        // A name other than localhost is resolved by sing-box: it may be any interface.
        return address.isNull() || !address.isLoopback();
    }

}
