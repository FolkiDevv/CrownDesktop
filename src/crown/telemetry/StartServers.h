#pragma once

#include <QHash>
#include <QList>
#include <QString>
#include <QStringList>

// The own servers of a config for the connection events (CrownPrepareStart.own_servers, FolkiDevv/CrownDesktop#139).
// The core names a server in its events only when it is an own server (GLOSSARY «Свой сервер»), by the name its
// subscription gave it; every other one goes as {"foreign":true}. Pure, apart from the app, for its test.
namespace Crown::Telemetry::StartServers {

    // One server outbound of the built config: the started server, or a member of the auto-selector it runs.
    struct Outbound {
        // The outbound's tag in the config.
        QString tag;
        // The URL of the subscription the server came from, "" for a server added by hand.
        QString subscriptionUrl;
        // The name the subscription gave the server.
        QString name;
    };

    struct OwnServer {
        QString tag;
        QString name;
        bool operator==(const OwnServer &other) const = default;
    };

    // The subscription URLs of outbounds to ask the core about (CrownTelemetryIsOwn): each once, in their order, without
    // the empty one.
    QStringList SubscriptionUrls(const QList<Outbound> &outbounds);

    // The outbounds whose subscription own says is an own one, in their order. An outbound without a tag, or with a tag
    // already listed, is left out: the core keeps one name per tag.
    QList<OwnServer> Own(const QList<Outbound> &outbounds, const QHash<QString, bool> &own);

} // namespace Crown::Telemetry::StartServers
