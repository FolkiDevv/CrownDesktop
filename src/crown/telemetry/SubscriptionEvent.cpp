#include "src/crown/telemetry/SubscriptionEvent.h"

#include <algorithm>

#include <QCryptographicHash>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QNetworkReply>
#include <QRegularExpression>
#include <QSet>
#include <QUrl>

namespace {
    // The last path segments of a Remnawave subscription URL that name a client format, not the user.
    bool crownTelemetryClientType(const QString &segment) {
        static const QSet<QString> types{
            QStringLiteral("json"),  QStringLiteral("v2ray-json"), QStringLiteral("xray-json"),
            QStringLiteral("mihomo"), QStringLiteral("clash"),     QStringLiteral("stash"),
            QStringLiteral("singbox"), QStringLiteral("singbox-legacy"), QStringLiteral("info"),
        };
        return types.contains(segment.toLower());
    }
} // namespace

namespace Crown::Telemetry::SubscriptionEvent {
    QString ShortUuid(const QString &url) {
        const QUrl parsed(url.trimmed());
        if (!parsed.isValid()) return {};
        QStringList segments;
        for (const auto &segment : parsed.path(QUrl::FullyDecoded).split(QLatin1Char('/'))) {
            if (!segment.isEmpty()) segments << segment;
        }
        if (segments.isEmpty()) return {};
        QString candidate = segments.last();
        if (crownTelemetryClientType(candidate) && segments.size() >= 2) candidate = segments.at(segments.size() - 2);
        static const QRegularExpression shortUuid(QStringLiteral("^[A-Za-z0-9._~-]{1,128}$"));
        return shortUuid.match(candidate).hasMatch() ? candidate : QString();
    }

    QString SubHash(const QString &shortUuid) {
        const auto digest = QCryptographicHash::hash(QByteArray("crown-telemetry:") + shortUuid.toUtf8(), QCryptographicHash::Sha256);
        return QString::fromLatin1(digest.toHex());
    }

    QString TriggerOf(Subscription::GroupUpdater::Surface surface) {
        switch (surface) {
            case Subscription::GroupUpdater::Surface::Report: return QStringLiteral("first");
            case Subscription::GroupUpdater::Surface::Diff: return QStringLiteral("manual");
            case Subscription::GroupUpdater::Surface::Log: break;
        }
        return QStringLiteral("auto");
    }

    QString OutcomeOf(const Subscription::UpdateOutcome &outcome) {
        using Failure = Subscription::UpdateOutcome::Failure;
        switch (outcome.failure) {
            case Failure::None: return QStringLiteral("ok");
            case Failure::Fetch: return QStringLiteral("fetch_failed");
            // Both leave the group untouched; the filters refused every server only when some came.
            case Failure::Empty:
                return outcome.received > 0 && outcome.admitted == 0 ? QStringLiteral("filtered_all") : QStringLiteral("empty");
            case Failure::Database: return QStringLiteral("db_error");
            case Failure::NoGroup:
            case Failure::Internal: break;
        }
        return {};
    }

    QString ErrorKind(const Subscription::FetchFailure &failure) {
        if (failure.webPage) return QStringLiteral("web_page");
        if (failure.tooLarge) return QStringLiteral("too_large");
        // A refused redirect carries its 3xx status, but the server did not fail.
        if (failure.networkError == QNetworkReply::InsecureRedirectError || failure.networkError == QNetworkReply::TooManyRedirectsError ||
            failure.networkError == QNetworkReply::ProtocolUnknownError) {
            return QStringLiteral("other");
        }
        if (failure.httpStatus >= 100 && failure.httpStatus <= 599 && (failure.httpStatus < 200 || failure.httpStatus >= 300)) {
            return QStringLiteral("http_%1").arg(failure.httpStatus);
        }
        switch (failure.networkError) {
            // A transfer that stalls past its timeout is aborted: Qt reports that as cancelled.
            case QNetworkReply::TimeoutError:
            case QNetworkReply::OperationCanceledError: return QStringLiteral("timeout");
            case QNetworkReply::HostNotFoundError: return QStringLiteral("dns");
            case QNetworkReply::SslHandshakeFailedError: return QStringLiteral("tls");
            default: break;
        }
        return QStringLiteral("other");
    }

    QList<Group> GroupsOf(const Subscription::ImportReport &report) {
        QList<Group> groups;
        for (const auto &line : report.lines()) {
            const QString severity = line.severity == Validation::Severity::Error ? QStringLiteral("error") : QStringLiteral("warning");
            const QString field = line.field.left(64);
            auto same = std::find_if(groups.begin(), groups.end(), [&](const Group &g) { return g.severity == severity && g.field == field; });
            if (same != groups.end()) {
                same->count += line.count;
            } else if (groups.size() < MaxGroups) {
                groups.append({severity, field, line.count});
            }
        }
        return groups;
    }

    QByteArray Fields(const QString &sub, const QString &trigger, const QString &outcome, qint64 durationMs, int received,
                      int admitted, const QString &errorKind, const QList<Group> &groups) {
        QJsonObject json{
            {QStringLiteral("sub"), sub},
            {QStringLiteral("trigger"), trigger},
            {QStringLiteral("outcome"), outcome},
            {QStringLiteral("duration_ms"), std::max<qint64>(durationMs, 0)},
        };
        if (received >= 0) json.insert(QStringLiteral("received"), received);
        if (admitted >= 0) json.insert(QStringLiteral("admitted"), admitted);
        if (!errorKind.isEmpty()) json.insert(QStringLiteral("error_kind"), errorKind);
        if (!groups.isEmpty()) {
            QJsonArray array;
            for (const auto &group : groups) {
                array.append(QJsonObject{{QStringLiteral("severity"), group.severity.left(16)},
                                         {QStringLiteral("field"), group.field.left(64)},
                                         {QStringLiteral("count"), group.count}});
            }
            json.insert(QStringLiteral("parse_groups"), array);
        }
        return QJsonDocument(json).toJson(QJsonDocument::Compact);
    }

    QByteArray FieldsOf(const QString &url, const QString &trigger, const Subscription::UpdateOutcome &outcome,
                        qint64 durationMs) {
        const QString key = OutcomeOf(outcome);
        const QString shortUuid = ShortUuid(url);
        if (key.isEmpty() || shortUuid.isEmpty()) return {};
        QString errorKind;
        if (key == QLatin1String("fetch_failed")) errorKind = ErrorKind(outcome.fetchFailure);
        else if (key == QLatin1String("empty") && outcome.fetchFailure.webPage) errorKind = QStringLiteral("web_page");
        // A failed download counts no server; an empty answer counts none.
        const int received = key == QLatin1String("fetch_failed") ? -1 : std::max(outcome.received, key == QLatin1String("empty") ? 0 : -1);
        const int admitted = key == QLatin1String("ok") || key == QLatin1String("filtered_all") ? outcome.admitted : -1;
        return Fields(SubHash(shortUuid), trigger, key, durationMs, received, admitted, errorKind, GroupsOf(outcome.report));
    }
} // namespace Crown::Telemetry::SubscriptionEvent
