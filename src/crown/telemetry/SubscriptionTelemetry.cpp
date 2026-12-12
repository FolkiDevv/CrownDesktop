#include "src/crown/telemetry/SubscriptionTelemetry.h"

#include <QDebug>
#include <QHash>
#include <QMutex>
#include <QMutexLocker>

#include "include/api/RPC.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/database/GroupsRepo.h"
#include "include/global/Configs.hpp"
#include "src/crown/telemetry/SubscriptionEvent.h"
#include "src/crown/telemetry/TelemetryClient.h"

namespace {
    struct CrownSubscriptionMarks {
        QMutex mu;
        QHash<int, QString> next;
    };

    CrownSubscriptionMarks &crownSubscriptionMarks() {
        static CrownSubscriptionMarks marks;
        return marks;
    }

    QString crownTakeMark(int gid) {
        auto &marks = crownSubscriptionMarks();
        QMutexLocker lock(&marks.mu);
        return marks.next.take(gid);
    }

    // The core's answer for one URL; false while it cannot answer (no core, no telemetry in it).
    bool crownIsOwnUrl(const QString &url) {
        if (::API::defaultClient == nullptr || !::API::defaultClient->IsConnected()) return false;
        bool ok = false;
        const auto own = Crown::API::Telemetry::IsOwn(::API::defaultClient, &ok, {url});
        return ok && own.value(0);
    }
} // namespace

namespace Crown::Telemetry {
    std::function<QList<QPair<QByteArray, QByteArray>>(const QUrl &)> OwnHopHeaders(
        const QString &url, const QList<QPair<QByteArray, QByteArray>> &headers) {
        if (headers.isEmpty() || !crownIsOwnUrl(url.trimmed())) return nullptr;
        const QUrl first(url.trimmed());
        return [headers, first](const QUrl &hop) -> QList<QPair<QByteArray, QByteArray>> {
            // The first hop was asked above; every redirect is asked again, by its own host.
            if (hop == first || crownIsOwnUrl(hop.toString(QUrl::FullyEncoded))) return headers;
            return {};
        };
    }

    void SubscriptionUpdated(const Subscription::UpdateOutcome &outcome, Subscription::GroupUpdater::Surface surface,
                             qint64 durationMs) {
        const QString marked = crownTakeMark(outcome.gid);
        // An event before the stored state went back to the core would break its order (RestoreState comes first).
        if (!TelemetryClient::instance()->isRestored()) return;
        const auto group = Configs::dataManager->groupsRepo->GetGroup(outcome.gid);
        if (group == nullptr) return;
        const QString url = group->url.trimmed();
        if (url.isEmpty() || !crownIsOwnUrl(url)) return; // foreign subscriptions are never recorded
        const QString trigger = marked.isEmpty() ? SubscriptionEvent::TriggerOf(surface) : marked;
        const QByteArray fields = SubscriptionEvent::FieldsOf(url, trigger, outcome, durationMs);
        if (fields.isEmpty()) return;
        // A new own subscription: telemetry turns on with the device that lists it, before its first event.
        TelemetryClient::instance()->EnsureOwnKnown(url);
        bool ok = false;
        QString error;
        Crown::API::Telemetry::Record(::API::defaultClient, &ok, QString::fromLatin1(SubscriptionEvent::Type), fields, &error);
        if (!ok) qWarning() << "telemetry: subscription_update not recorded:" << error;
    }

    void MarkNextTrigger(int gid, const QString &trigger) {
        auto &marks = crownSubscriptionMarks();
        QMutexLocker lock(&marks.mu);
        marks.next.insert(gid, trigger);
    }
} // namespace Crown::Telemetry
