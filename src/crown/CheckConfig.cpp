#include "src/crown/CheckConfig.h"

#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QPointer>
#include <QRegularExpression>
#include <QTimer>
#include <QtDebug>

#include "include/api/RPC.h"
#include "include/crown/api/CrownApi.h"
#include "include/engine/EngineHost.h"
#include "include/engine/supervisor/CoreSupervisor.h"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"
#include "src/crown/servers/WhitelistKeywords.h"

namespace {

    struct CrownCheckConfigData {
        QStringList wlKeywords;
        QStringList whitelistDns;
    };

    QStringList crownCheckConfigStrings(const QJsonArray &array) {
        QStringList out;
        for (const auto &item : array) {
            if (item.isString() && !item.toString().isEmpty()) out << item.toString();
        }
        return out;
    }

    const CrownCheckConfigData &crownBundledCheckConfig() {
        static const CrownCheckConfigData data = [] {
            CrownCheckConfigData out;
            QFile file(QStringLiteral(":/crown/config.json"));
            if (!file.open(QIODevice::ReadOnly)) {
                qWarning() << "crown check config: missing" << file.fileName();
                return out;
            }
            const auto root = QJsonDocument::fromJson(file.readAll()).object();
            out.wlKeywords = crownCheckConfigStrings(root.value(QStringLiteral("wlKeywords")).toArray());
            out.whitelistDns = crownCheckConfigStrings(root.value(QStringLiteral("whitelistDns")).toArray());
            return out;
        }();
        return data;
    }

    // The core's last answer, {} before the first one.
    QJsonObject crownCoreCheckConfig() {
        return Crown::CrownSettings::instance()->value(Crown::CheckConfig::SettingsKey).toObject();
    }

    bool crownTierPatternValid(const QString &pattern) {
        return !pattern.isEmpty() && QRegularExpression(pattern, QRegularExpression::CaseInsensitiveOption).isValid();
    }

    QString crownStdText(const std::optional<std::string> &value) {
        return QString::fromStdString(value.value_or(std::string()));
    }

    // Asks the core on a worker thread (the call blocks) and stores the answer on the main thread.
    void crownFetchCheckConfig() {
        runOnNewThread([] {
            bool rpcOK = false;
            QString error;
            const auto reply = Crown::API::GetCheckConfig(::API::defaultClient, &rpcOK, &error);
            if (!rpcOK) {
                qInfo() << "crown check config: the core did not answer:" << error;
                return;
            }
            QStringList keywords;
            for (const auto &keyword : reply.wl_keywords) keywords << QString::fromStdString(keyword);
            const int version = reply.version.value_or(0);
            const auto whitelist = crownStdText(reply.whitelist_tier_pattern);
            const auto ordinary = crownStdText(reply.ordinary_tier_pattern);
            runOnUiThread([version, keywords, whitelist, ordinary] {
                Crown::CheckConfig::StoreFromCore(version, keywords, whitelist, ordinary);
            });
        });
    }

}

namespace Crown::CheckConfig {

    const QString SettingsKey = QStringLiteral("check_config");

    QStringList WlKeywords() {
        const auto core = crownCoreCheckConfig();
        if (core.contains(QStringLiteral("wl_keywords"))) return crownCheckConfigStrings(core.value(QStringLiteral("wl_keywords")).toArray());
        return crownBundledCheckConfig().wlKeywords;
    }

    QString WhitelistTierPattern() {
        const auto pattern = crownCoreCheckConfig().value(QStringLiteral("whitelist_tier_pattern")).toString();
        return crownTierPatternValid(pattern) ? pattern : Servers::WhitelistKeywords::Regex(WlKeywords());
    }

    QString OrdinaryTierPattern() {
        const auto pattern = crownCoreCheckConfig().value(QStringLiteral("ordinary_tier_pattern")).toString();
        return crownTierPatternValid(pattern) ? pattern : Servers::WhitelistKeywords::NotRegex(WlKeywords());
    }

    int Version() {
        return crownCoreCheckConfig().value(QStringLiteral("version")).toInt(0);
    }

    const QStringList &WhitelistDns() {
        return crownBundledCheckConfig().whitelistDns;
    }

    bool StoreFromCore(int version, const QStringList &wlKeywords, const QString &whitelistTierPattern,
                       const QString &ordinaryTierPattern) {
        if (!crownTierPatternValid(whitelistTierPattern) || !crownTierPatternValid(ordinaryTierPattern)) {
            qWarning() << "crown check config: the core's tier patterns of version" << version << "do not compile; kept the last ones";
            return false;
        }
        const QJsonObject next{
            {QStringLiteral("version"), version},
            {QStringLiteral("wl_keywords"), QJsonArray::fromStringList(wlKeywords)},
            {QStringLiteral("whitelist_tier_pattern"), whitelistTierPattern},
            {QStringLiteral("ordinary_tier_pattern"), ordinaryTierPattern},
        };
        if (crownCoreCheckConfig() == next) return false;
        qInfo() << "crown check config: version" << version << "from the core," << wlKeywords.size() << "keywords for whitelists";
        CrownSettings::instance()->setValue(SettingsKey, next);
        return true;
    }

    void InstallSync() {
        auto *settings = CrownSettings::instance();
        if (auto *supervisor = Engine::host()->supervisor(); supervisor != nullptr) {
            QObject::connect(supervisor, &Engine::CoreSupervisor::rpcConnected, settings, [] { crownFetchCheckConfig(); });
        }
        auto *timer = new QTimer(settings);
        timer->setInterval(15 * 60 * 1000);
        QObject::connect(timer, &QTimer::timeout, settings, [] { crownFetchCheckConfig(); });
        timer->start();
    }

}
