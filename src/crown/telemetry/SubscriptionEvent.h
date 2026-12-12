#pragma once

#include <QByteArray>
#include <QList>
#include <QString>

#include "include/configs/sub/GroupUpdater.hpp"

// subscription_update (#103, contract SubscriptionUpdateEvent): the type's own fields, pure. Port of Crown
// S/telemetry/SubscriptionTelemetry.kt (SubscriptionUpdateEvent) and of OwnSubscriptions.shortUuid/subHash, which the
// core has in core/crown/telemetry/own.go too: the subscription by its hash only, an error by its kind, parse issues by
// kind and count; no text, host, address or value ever goes in.
namespace Crown::Telemetry::SubscriptionEvent {
    inline constexpr auto Type = "subscription_update";
    inline constexpr int MaxGroups = 50;

    // The shortUuid of a Remnawave subscription URL: its last path segment, or the one before a client type
    // (`/<shortUuid>/json`); empty for none.
    QString ShortUuid(const QString &url);

    // sha256("crown-telemetry:" + shortUuid), 64 lowercase hex digits.
    QString SubHash(const QString &shortUuid);

    // The trigger of a refresh shown on surface: "first" (a new subscription), "manual" (from the window) or "auto".
    QString TriggerOf(Subscription::GroupUpdater::Surface surface);

    // The outcome key of a refresh ("ok", "fetch_failed", "empty", "filtered_all", "db_error"); empty when the refresh
    // records nothing (the group is gone, or the job failed inside).
    QString OutcomeOf(const Subscription::UpdateOutcome &outcome);

    // The kind of a failed download: http_NNN, timeout, dns, tls, too_large, web_page or other.
    QString ErrorKind(const Subscription::FetchFailure &failure);

    // One parse issue group: its kind and how many items.
    struct Group {
        QString severity;
        QString field;
        int count = 0;
    };

    // The parse issues of report, one per (severity, field) with the counts summed, errors first, at most MaxGroups.
    QList<Group> GroupsOf(const Subscription::ImportReport &report);

    // The event's fields as a JSON object; received, admitted < 0 and an empty errorKind are left out.
    QByteArray Fields(const QString &sub, const QString &trigger, const QString &outcome, qint64 durationMs, int received,
                      int admitted, const QString &errorKind, const QList<Group> &groups);

    // The fields of a finished refresh of url; empty when it records nothing (no shortUuid, no outcome).
    QByteArray FieldsOf(const QString &url, const QString &trigger, const Subscription::UpdateOutcome &outcome,
                        qint64 durationMs);
} // namespace Crown::Telemetry::SubscriptionEvent
