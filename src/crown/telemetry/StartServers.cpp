#include "src/crown/telemetry/StartServers.h"

#include <QSet>

namespace Crown::Telemetry::StartServers {

    QStringList SubscriptionUrls(const QList<Outbound> &outbounds) {
        QStringList urls;
        for (const auto &outbound : outbounds) {
            if (!outbound.subscriptionUrl.isEmpty() && !urls.contains(outbound.subscriptionUrl)) urls.append(outbound.subscriptionUrl);
        }
        return urls;
    }

    QList<OwnServer> Own(const QList<Outbound> &outbounds, const QHash<QString, bool> &own) {
        QList<OwnServer> servers;
        QSet<QString> tags;
        for (const auto &outbound : outbounds) {
            if (outbound.tag.isEmpty() || outbound.subscriptionUrl.isEmpty() || !own.value(outbound.subscriptionUrl, false)) continue;
            if (tags.contains(outbound.tag)) continue;
            tags.insert(outbound.tag);
            servers.append({outbound.tag, outbound.name});
        }
        return servers;
    }

} // namespace Crown::Telemetry::StartServers
