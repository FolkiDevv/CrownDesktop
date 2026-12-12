#pragma once

#include <functional>

#include <QByteArray>
#include <QList>
#include <QPair>
#include <QString>
#include <QUrl>

#include "include/configs/sub/GroupUpdater.hpp"

// The touch points of telemetry in Throne's subscription code (GroupUpdater, #103). Both run on the updater's worker
// thread and ask the core over RPC; neither throws, and both do nothing while the core cannot answer.
namespace Crown::Telemetry {
    // The per-hop headers of a subscription request to url whose switches send no HWID: for an own subscription
    // (CrownTelemetryIsOwn) headers go to each hop whose host is own, so a redirect to another host never carries them.
    // Null for any other URL: the request stays as it was.
    std::function<QList<QPair<QByteArray, QByteArray>>(const QUrl &)> OwnHopHeaders(
        const QString &url, const QList<QPair<QByteArray, QByteArray>> &headers);

    // A refresh of outcome.gid on surface ended after durationMs: an own subscription records subscription_update.
    void SubscriptionUpdated(const Subscription::UpdateOutcome &outcome, Subscription::GroupUpdater::Surface surface,
                             qint64 durationMs);

    // The next refresh of gid in this process was asked for by a new subscription ("first"), «Починка» ("repair") or
    // a remote change ("remote"): its subscription_update carries that trigger. Mark right before queueing a refresh
    // that will run: a mark no refresh takes stays for the next one of gid.
    void MarkNextTrigger(int gid, const QString &trigger);
} // namespace Crown::Telemetry
