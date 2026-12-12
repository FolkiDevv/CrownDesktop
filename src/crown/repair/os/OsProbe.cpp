#include "OsProbe.h"
#include "ConflictCheck.h"
#include "ProxyPortCheck.h"

#include "include/global/Configs.hpp"
#include "include/sys/SystemProxy.hpp"

#include <QCoreApplication>
#include <QDateTime>
#include <QElapsedTimer>
#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>

namespace Crown::Repair::Os {
    namespace {
        QJsonObject osProbeSlots(const QList<ProxySlot> &proxySlots) {
            QJsonArray array;
            for (const auto &slot : proxySlots) {
                QJsonArray endpoints;
                for (const auto &endpoint : slot.endpoints) {
                    endpoints << QStringLiteral("%1 %2:%3").arg(endpoint.scheme, endpoint.host).arg(endpoint.port);
                }
                array << QJsonObject{{"id", slot.id}, {"enabled", slot.enabled}, {"endpoints", endpoints}};
            }
            return QJsonObject{{"slots", array}};
        }

        QJsonObject osProbeRun(const QString &command, const QString &snapshotPath) {
            const auto env = [](const char *name) { return qEnvironmentVariable(name); };
            if (command == QLatin1String("other_vpn")) return CheckOtherVpn(env("CROWN_REPAIR_OS_PROBE_OWN_TUN") == QLatin1String("1")).toJson();
            if (command == QLatin1String("proxy_port")) {
                ProxyPortInputs inputs;
                const auto &settings = Configs::dataManager->settingsRepo;
                inputs.port = env("CROWN_REPAIR_OS_PROBE_PORT").isEmpty() ? settings->inbound_socks_port : env("CROWN_REPAIR_OS_PROBE_PORT").toInt();
                inputs.address = settings->inbound_address;
                inputs.connectionMethod = env("CROWN_REPAIR_OS_PROBE_METHOD").isEmpty() ? QString(Method::Tun) : env("CROWN_REPAIR_OS_PROBE_METHOD");
                inputs.vpnConnected = env("CROWN_REPAIR_OS_PROBE_CONNECTED") == QLatin1String("1");
                auto json = CheckProxyPort(inputs).toJson();
                json["port"] = inputs.port;
                return json;
            }
            if (command == QLatin1String("read_proxy")) {
                QString error;
                auto json = osProbeSlots(ReadSystemProxy(&error));
                if (!error.isEmpty()) json["error"] = error;
                return json;
            }
            if (command == QLatin1String("clear")) {
                QString error;
                const auto snapshot = ClearStaleProxy(&error);
                QFile file(snapshotPath);
                if (file.open(QIODevice::WriteOnly | QIODevice::Truncate)) file.write(QJsonDocument(snapshot.toJson()).toJson(QJsonDocument::Compact));
                return QJsonObject{{"snapshot", snapshot.toJson()}, {"error", error}};
            }
            if (command == QLatin1String("still_cleared") || command == QLatin1String("restore")) {
                QFile file(snapshotPath);
                if (!file.open(QIODevice::ReadOnly)) return QJsonObject{{"error", "no snapshot: " + snapshotPath}};
                const auto snapshot = ProxySnapshot::fromJson(QJsonDocument::fromJson(file.readAll()).object());
                if (command == QLatin1String("still_cleared")) return QJsonObject{{"still_cleared", StillCleared(snapshot)}};
                return QJsonObject{{"error", RestoreProxy(snapshot)}};
            }
            if (command == QLatin1String("pick_port")) {
                const auto &settings = Configs::dataManager->settingsRepo;
                const int after = env("CROWN_REPAIR_OS_PROBE_PORT").isEmpty() ? settings->inbound_socks_port : env("CROWN_REPAIR_OS_PROBE_PORT").toInt();
                return QJsonObject{{"after", after}, {"port", PickFreePort(settings->inbound_address, after)}};
            }
            if (command.startsWith(QLatin1String("set_proxy="))) {
                const auto target = command.mid(10);
                const auto colon = target.lastIndexOf(':');
                return QJsonObject{{"error", SystemProxy_Apply(target.left(colon), target.mid(colon + 1).toInt(), QStringLiteral("{ip}:{port}"))}};
            }
            return QJsonObject{{"error", "unknown command"}};
        }
    } // namespace

    bool RunProbeFromEnvironment() {
        const auto commands = qEnvironmentVariable("CROWN_REPAIR_OS_PROBE");
        if (commands.isEmpty()) return false;
        auto outPath = qEnvironmentVariable("CROWN_REPAIR_OS_PROBE_OUT");
        if (outPath.isEmpty()) outPath = QCoreApplication::applicationDirPath() + QStringLiteral("/repair-os-probe.jsonl");
        QFile out(outPath);
        if (!out.open(QIODevice::Append | QIODevice::Text)) return true;
        for (const auto &command : commands.split(',', Qt::SkipEmptyParts)) {
            QElapsedTimer timer;
            timer.start();
            auto json = osProbeRun(command.trimmed(), outPath + QStringLiteral(".snapshot.json"));
            json["command"] = command.trimmed();
            json["elapsed_ms"] = timer.elapsed();
            json["at"] = QDateTime::currentDateTime().toString(Qt::ISODate);
            out.write(QJsonDocument(json).toJson(QJsonDocument::Compact) + '\n');
            out.flush();
        }
        return true;
    }
} // namespace Crown::Repair::Os
