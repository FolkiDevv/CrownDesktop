#include "src/crown/telemetry/SupportLog.h"

#include <QCoreApplication>
#include <QDateTime>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QPointer>

#include <algorithm>

#include "include/api/RPC.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/database/DatabaseManager.h"
#include "include/database/ProfilesRepo.h"
#include "include/global/Logger.hpp"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"

namespace {

    const QString kCrownSupportLastNumberKey = QStringLiteral("telemetry_last_log_id");
    const QString kCrownSupportLastTimeKey = QStringLiteral("telemetry_last_log_t");

    // The newest `budget` bytes of path, cut to whole lines when it is cut.
    QByteArray crownSupportTail(const QString &path, qint64 budget) {
        QFile file(path);
        if (budget <= 0 || !file.open(QIODevice::ReadOnly)) return {};
        const qint64 size = file.size();
        const qint64 start = std::max<qint64>(0, size - budget);
        if (start > 0 && !file.seek(start)) return {};
        QByteArray data = file.read(size - start);
        if (start > 0) {
            const qsizetype newline = data.indexOf('\n');
            data = newline < 0 ? QByteArray() : data.mid(newline + 1);
        }
        return data;
    }

    // The log files on disk, oldest first: what is left of earlier sessions (the session before, their rotated files,
    // the logs of crashed sessions), then this session's. Only when the Logger writes the directory itself, and no links.
    QStringList crownSupportLogFiles() {
        const QStringList current = Logging::LogFiles();
        const QString dir = Logging::LogDir();
        if (dir.isEmpty() || current.isEmpty()) return current;
        QFileInfoList earlier;
        const QStringList names = {QStringLiteral("previous.log"), QStringLiteral("throne.log.*"), QStringLiteral("crashed-*.log")};
        const auto entries = QDir(dir).entryInfoList(names, QDir::Files | QDir::NoSymLinks);
        for (const auto &entry : entries) {
            const QString path = entry.absoluteFilePath();
            if (!current.contains(path, Qt::CaseInsensitive)) earlier << entry;
        }
        std::sort(earlier.begin(), earlier.end(), [](const QFileInfo &a, const QFileInfo &b) {
            return a.lastModified() < b.lastModified();
        });
        QStringList files;
        for (const auto &entry : std::as_const(earlier)) files << entry.absoluteFilePath();
        return files + current;
    }

    // Every profile as sing-box JSON, an outbound's tag its profile's name: the core cleans the log of their servers,
    // ports, secrets and names too, since the log covers earlier sessions and profiles the core never started (#100).
    std::string crownSupportProfiles() {
        if (Configs::dataManager == nullptr || Configs::dataManager->profilesRepo == nullptr) return {};
        const QList<int> ids = Configs::dataManager->profilesRepo->GetAllProfileIds();
        QJsonArray outbounds;
        for (qsizetype off = 0; off < ids.size(); off += Configs::BATCH_LIMIT_READ) {
            for (const auto &ent : Configs::dataManager->profilesRepo->GetProfileBatch(ids.mid(off, Configs::BATCH_LIMIT_READ))) {
                if (ent == nullptr || ent->outbound == nullptr) continue;
                QJsonObject outbound = ent->outbound->ExportToJson();
                // Custom, Extra Core and chain profiles export their name as "name": the core maps names by tag.
                if (!outbound.contains(QStringLiteral("tag")) && !ent->outbound->name.isEmpty()) {
                    outbound[QStringLiteral("tag")] = ent->outbound->name;
                }
                outbounds.append(outbound);
            }
        }
        return QJsonDocument(QJsonObject{{QStringLiteral("outbounds"), outbounds}}).toJson(QJsonDocument::Compact).toStdString();
    }

} // namespace

namespace Crown::Telemetry {

    SupportLog::SupportLog(QObject *parent) : QObject(parent) {
        qRegisterMetaType<Result>();
    }

    SupportLog *SupportLog::instance() {
        static auto *log = new SupportLog(QCoreApplication::instance());
        return log;
    }

    std::string SupportLog::Profiles() { return crownSupportProfiles(); }

    QByteArray SupportLog::Collect(qint64 maxBytes) {
        const QStringList files = crownSupportLogFiles();
        // Newest first, while the budget lasts; then put back in order.
        QList<QByteArray> parts;
        qint64 left = maxBytes;
        for (auto it = files.crbegin(); it != files.crend() && left > 0; ++it) {
            const QByteArray header = "==== " + QFileInfo(*it).fileName().toUtf8() + " ====\n";
            QByteArray body = crownSupportTail(*it, left - header.size());
            if (body.isEmpty()) continue;
            if (!body.endsWith('\n')) body.append('\n');
            left -= header.size() + body.size();
            parts.prepend(header + body);
        }
        QByteArray log = parts.join();
        if (log.isEmpty()) {
            // No log file (disk logging is off or failed): the lines kept in memory.
            const QStringList lines = Logging::RecentLines();
            if (!lines.isEmpty()) log = lines.join(QLatin1Char('\n')).toUtf8().right(maxBytes) + '\n';
        }
        return log;
    }

    namespace {

        // The send of request, waiting up to WaitMs for the backend's answer.
        SupportLog::Result crownSupportSend(crown::TelemetrySendLogRequest &request) {
            using Outcome = SupportLog::Outcome;
            request.wait_ms = SupportLog::WaitMs;
            request.profiles.push_back(crownSupportProfiles());
            bool rpcOK = false;
            QString error;
            const auto reply = Crown::API::Telemetry::SendLog(::API::defaultClient, &rpcOK, request, &error);
            if (!rpcOK) {
                // A core without the sending (#100 not merged) answers "telemetry: not ready": nothing can go to support.
                const bool notReady = error.contains(QLatin1String("telemetry: not ready"));
                return {notReady ? Outcome::Unavailable : Outcome::Failed, {}, error};
            }
            const QString outcome = QString::fromStdString(reply.outcome.value_or(std::string()));
            // log_id is the Crown-Log-Id of the bundle; number is the backend's short number for support (#100).
            const QString number = QString::fromStdString(reply.number.value_or(std::string())).trimmed();
            if (outcome == QLatin1String("sent") && !number.isEmpty()) return {Outcome::Sent, number, {}};
            if (outcome == QLatin1String("sent") || outcome == QLatin1String("queued")) return {Outcome::Later, {}, outcome};
            if (outcome == QLatin1String("rejected")) return {Outcome::Refused, {}, outcome};
            if (outcome == QLatin1String("unavailable")) return {Outcome::Unavailable, {}, outcome};
            return {Outcome::Failed, {}, QStringLiteral("unknown outcome \"%1\"").arg(outcome.left(40))};
        }

    } // namespace

    SupportLog::Result SupportLog::SendBlocking(const QString &reason, const QString &remoteChangeId) {
        const QByteArray log = Collect();
        if (log.isEmpty()) return {Outcome::Failed, {}, QStringLiteral("no log to send")};
        crown::TelemetrySendLogRequest request;
        request.reason = reason.toStdString();
        request.log_text = Crown::API::Telemetry::ToBytes(log);
        if (!remoteChangeId.isEmpty()) request.remote_change_id = remoteChangeId.toStdString();
        return crownSupportSend(request);
    }

    SupportLog::Result SupportLog::SendRepairBlocking(const QByteArray &archive) {
        if (archive.isEmpty()) return {Outcome::Failed, {}, QStringLiteral("no report to send")};
        crown::TelemetrySendLogRequest request;
        request.reason = "repair";
        request.repair_archive = Crown::API::Telemetry::ToBytes(archive);
        return crownSupportSend(request);
    }

    bool SupportLog::start() {
        return run(QStringLiteral("button"), [] { return SendBlocking(QStringLiteral("button")); });
    }

    bool SupportLog::startRepair(const QByteArray &archive) {
        return run(QStringLiteral("repair"), [archive] { return SendRepairBlocking(archive); });
    }

    bool SupportLog::run(const QString &reason, std::function<Result()> send) {
        if (m_busy) return false;
        m_busy = true;
        emit busyChanged(true);
        MW_show_log(QStringLiteral("Crown support log: collecting and sending (%1)").arg(reason));
        const QPointer<SupportLog> self(this);
        runOnNewThread([self, reason, send = std::move(send)] {
            Result result = send();
            result.reason = reason;
            // The app may have quit during the wait (up to 100 s): nobody to tell then.
            if (auto *app = QCoreApplication::instance()) {
                QMetaObject::invokeMethod(app, [self, result] {
                    if (self) self->finish(result);
                }, Qt::QueuedConnection);
            }
        });
        return true;
    }

    void SupportLog::finish(const Result &result) {
        static const char *const names[] = {"sent", "later", "refused", "failed", "unavailable"};
        MW_show_log(QStringLiteral("Crown support log: %1%2")
                        .arg(QLatin1String(names[static_cast<int>(result.outcome)]),
                             result.detail.isEmpty() ? QString() : QStringLiteral(" (%1)").arg(result.detail)));
        if (result.outcome == Outcome::Sent) {
            CrownSettings::instance()->setValue(kCrownSupportLastNumberKey, result.number);
            CrownSettings::instance()->setValue(kCrownSupportLastTimeKey, QDateTime::currentMSecsSinceEpoch());
        }
        m_busy = false;
        emit busyChanged(false);
        emit finished(result);
    }

    QString SupportLog::LastNumber() {
        return CrownSettings::instance()->stringValue(kCrownSupportLastNumberKey, {});
    }

    void SupportLog::ForgetLastNumber() {
        auto *settings = CrownSettings::instance();
        if (settings->value(kCrownSupportLastNumberKey).isUndefined()) return;
        settings->setValue(kCrownSupportLastNumberKey, QJsonValue());
        settings->setValue(kCrownSupportLastTimeKey, QJsonValue());
    }

    qint64 SupportLog::LastNumberTime() {
        return static_cast<qint64>(CrownSettings::instance()->value(kCrownSupportLastTimeKey).toDouble());
    }

} // namespace Crown::Telemetry
