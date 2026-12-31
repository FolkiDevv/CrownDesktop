#include "src/crown/connection/LocalProxy.h"

#include <QHostAddress>
#include <QRandomGenerator>
#include <QUrl>

#include "include/database/SettingsValues.h"

namespace Crown::LocalProxy {

    static QString randomText(const QByteArray &alphabet, int length) {
        QString text;
        auto *random = QRandomGenerator::system();
        while (length-- > 0) text += QLatin1Char(alphabet.at(random->bounded(int(alphabet.size()))));
        return text;
    }

    void Edit(Configs::SettingsValues &settings, Change change) {
        if (change == Change::Disable) {
            settings.tun_local_proxy = false;
            return;
        }
        // Keep the advertised port stable and never silently inherit a LAN bind on first use or password removal.
        settings.random_inbound_port = false;
        if (change == Change::Enable || change == Change::RemovePassword) settings.inbound_address = QStringLiteral("127.0.0.1");
        if (change == Change::Enable) {
            settings.disable_mixed_inbound = false;
            settings.tun_local_proxy = true;
        }
        settings.inbound_auth = change != Change::RemovePassword;
        if (!settings.inbound_auth) return;
        const QByteArray letters("abcdefghjkmnpqrstuvwxyz23456789");
        if (settings.inbound_user.trimmed().isEmpty()) settings.inbound_user = QStringLiteral("crown-") + randomText(letters, 4);
        if (change == Change::RotatePassword || settings.inbound_pass.trimmed().isEmpty()) {
            settings.inbound_pass = randomText(letters + "ABCDEFGHJKLMNPQRSTUVWXYZ", 20);
        }
    }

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
