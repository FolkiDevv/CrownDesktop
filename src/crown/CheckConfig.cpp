#include "src/crown/CheckConfig.h"

#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QtDebug>

namespace {

    struct CrownCheckConfigData {
        QStringList wlKeywords;
        QStringList whitelistDns;
    };

    QStringList crownCheckConfigStrings(const QJsonObject &root, const QString &key) {
        QStringList out;
        for (const auto &item : root.value(key).toArray()) {
            if (item.isString() && !item.toString().isEmpty()) out << item.toString();
        }
        return out;
    }

    const CrownCheckConfigData &crownCheckConfig() {
        static const CrownCheckConfigData data = [] {
            CrownCheckConfigData out;
            QFile file(QStringLiteral(":/crown/config.json"));
            if (!file.open(QIODevice::ReadOnly)) {
                qWarning() << "crown check config: missing" << file.fileName();
                return out;
            }
            const auto root = QJsonDocument::fromJson(file.readAll()).object();
            out.wlKeywords = crownCheckConfigStrings(root, QStringLiteral("wlKeywords"));
            out.whitelistDns = crownCheckConfigStrings(root, QStringLiteral("whitelistDns"));
            return out;
        }();
        return data;
    }

}

namespace Crown::CheckConfig {

    const QStringList &WlKeywords() {
        return crownCheckConfig().wlKeywords;
    }

    const QStringList &WhitelistDns() {
        return crownCheckConfig().whitelistDns;
    }

}
