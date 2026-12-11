#include "src/crown/modes/SmartRoute.h"

#include <QDateTime>
#include <QFile>
#include <QPointer>
#include <QStringList>
#include <QtDebug>

#include "include/configs/RuleSetMirror.h"
#include "include/database/entities/RouteProfile.h"
#include "include/global/HTTPRequestHelper.hpp"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"

namespace {

    // The last download that passed Parse(), and when a download last succeeded (epoch seconds).
    const QString kCrownSmartLinkKey = QStringLiteral("smart_route_link");
    const QString kCrownSmartCheckedKey = QStringLiteral("smart_route_checked_at");

    QString crownSmartSnapshot() {
        QFile file(QStringLiteral(":/crown/routes/Bypass_Russia"));
        if (!file.open(QIODevice::ReadOnly)) {
            qWarning() << "crown smart route: missing" << file.fileName();
            return {};
        }
        return QString::fromUtf8(file.readAll()).trimmed();
    }

    bool crownSmartBuiltinExit(int id) {
        return id == Configs::proxyID || id == Configs::directID || id == Configs::blockID;
    }

    // The checks of a subscription's routing profile (RouteUpdate::ParseSubscriptionRoute): nothing that names a local
    // server, rewrites the destination or needs an endpoint. Rule sets only by the names of Throne's list: a URL would
    // make the core fetch from wherever the download says.
    bool crownSmartSafeRule(const Configs::RouteRule &rule) {
        if (rule.type == Configs::endpointPreferredBy) return false;
        if (!rule.override_address.isEmpty() || !rule.override_port.isEmpty()) return false;
        for (const auto &entry : rule.rule_set) {
            if (Configs::is_rule_set_url(entry) || Configs::rule_set_list_url(entry.trimmed()).isEmpty()) return false;
        }
        if (rule.action == QLatin1String("route") || rule.action == QLatin1String("bypass")) return crownSmartBuiltinExit(rule.outboundID);
        static const QStringList safe = {QStringLiteral("reject"), QStringLiteral("hijack-dns"), QStringLiteral("sniff"),
                                         QStringLiteral("resolve"), QStringLiteral("route-options")};
        return safe.contains(rule.action);
    }

}

namespace Crown::SmartRoute {

    QString CurrentLink() {
        const QString stored = CrownSettings::instance()->stringValue(kCrownSmartLinkKey, {});
        if (!stored.isEmpty()) {
            QString error;
            if (Parse(stored, {}, &error) != nullptr) return stored;
            qWarning() << "crown smart route: ignoring the stored download:" << error;
        }
        return crownSmartSnapshot();
    }

    std::shared_ptr<Configs::RouteProfile> Parse(const QString &link, const QString &name, QString *error) {
        QString ignored;
        if (error == nullptr) error = &ignored;
        QString fatal;
        QString warnings;
        bool wasOldArray = false;
        // Not materialized: a downloaded link must never create server profiles.
        auto profile = Configs::RouteProfile::FromShareInput(link, &fatal, &warnings, &wasOldArray, false);
        if (profile == nullptr) {
            *error = fatal.isEmpty() ? QStringLiteral("not a routing profile") : fatal.trimmed();
            return nullptr;
        }
        // Its own DNS would send every lookup where the download says; anything but the proxy by default would take the
        // VPN off for whatever no rule matches.
        if (wasOldArray || profile->isRaw || profile->Rules.isEmpty() || !profile->endpointProfileIDs.isEmpty() ||
            !profile->innerHopEndpointIDs.isEmpty() || profile->customDns || profile->dns.has_value() ||
            profile->defaultOutboundID != Configs::proxyID) {
            *error = QStringLiteral("not a plain routing profile");
            return nullptr;
        }
        for (const auto &rule : std::as_const(profile->Rules)) {
            if (!crownSmartSafeRule(*rule)) {
                *error = QStringLiteral("rule \"%1\" is not allowed").arg(rule->name);
                return nullptr;
            }
        }
        profile->id = -1;
        profile->name = name;
        profile->isRemote = false;
        profile->remoteURL.clear();
        profile->autoUpdate = false;
        profile->source_gid = -1;
        return profile;
    }

    bool UpdateDue(qint64 lastSecs, qint64 nowSecs) {
        // A clock set back counts as due rather than as a check far in the future.
        return lastSecs <= 0 || nowSecs < lastSecs || nowSecs - lastSecs >= kUpdateIntervalSecs;
    }

    void UpdateIfDue(QObject *context, const std::function<void(const QString &previousLink)> &changed) {
        const auto last = static_cast<qint64>(CrownSettings::instance()->value(kCrownSmartCheckedKey).toDouble(0));
        if (!UpdateDue(last, QDateTime::currentSecsSinceEpoch())) return;
        // The mirror setting is read here: the settings belong to the main thread.
        const QString url = Configs::get_jsdelivr_link(QString::fromLatin1(kUrl));
        runOnNewThread([guard = QPointer<QObject>(context), changed, url] {
            Configs_network::HttpGetOptions options;
            options.maxBytes = kMaxBytes;
            // Whatever "net_insecure" says: the download replaces routing rules without asking.
            options.strictTls = true;
            const auto response = Configs_network::NetworkRequestHelper::HttpGet(url, options);
            runOnUiThread([guard, changed, response] {
                if (guard == nullptr) return;
                if (!response.error.isEmpty()) {
                    MW_show_log(QStringLiteral("[Crown] Could not update the smart mode's routing profile, keeping the current one: %1")
                                    .arg(response.error));
                    return;
                }
                const QString link = QString::fromUtf8(response.data).trimmed();
                QString error;
                if (Parse(link, {}, &error) == nullptr) {
                    MW_show_log(QStringLiteral("[Crown] The downloaded smart mode routing profile was rejected, keeping the current one: %1").arg(error));
                    return;
                }
                auto *settings = CrownSettings::instance();
                settings->setValue(kCrownSmartCheckedKey, static_cast<double>(QDateTime::currentSecsSinceEpoch()));
                const QString previous = CurrentLink();
                if (link == previous) return;
                settings->setValue(kCrownSmartLinkKey, link);
                MW_show_log(QStringLiteral("[Crown] Downloaded a new smart mode routing profile; it applies from the next connection"));
                changed(previous);
            });
        });
    }

}
