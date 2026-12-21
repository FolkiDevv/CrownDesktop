#include "src/crown/update/Wifi.h"

#include <QDBusConnection>
#include <QDBusMessage>
#include <QDBusObjectPath>
#include <QDBusReply>
#include <QVariantMap>
#include <net/if.h>

namespace Crown::Update {
    bool UnmeteredWifi(unsigned index, const QString &name) {
        if (if_nametoindex(name.toUtf8().constData()) != index) return false;
        const auto bus = QDBusConnection::systemBus();
        const auto service = QStringLiteral("org.freedesktop.NetworkManager");
        auto device = QDBusMessage::createMethodCall(service, QStringLiteral("/org/freedesktop/NetworkManager"),
                                                      service, QStringLiteral("GetDeviceByIpIface"));
        device << name;
        const QDBusReply<QDBusObjectPath> path = bus.call(device, QDBus::Block, 1000);
        if (!path.isValid()) return false;
        auto get = QDBusMessage::createMethodCall(service, path.value().path(),
                                                 QStringLiteral("org.freedesktop.DBus.Properties"), QStringLiteral("GetAll"));
        get << QStringLiteral("org.freedesktop.NetworkManager.Device");
        const QDBusReply<QVariantMap> reply = bus.call(get, QDBus::Block, 1000);
        if (!reply.isValid()) return false;
        const auto properties = reply.value();
        // NM_DEVICE_TYPE_WIFI, NM_DEVICE_STATE_ACTIVATED and NM_METERED_NO.
        // Leave guessed and unknown costs to the manual download.
        return properties.value("DeviceType").toUInt() == 2 && properties.value("State").toUInt() == 100
            && properties.value("Metered").toUInt() == 2 && properties.value("IpInterface").toString() == name;
    }
}
