#include "include/crown/api/CrownTelemetryApi.h"

#include <algorithm>

#include "src/crown/api/CrownCall.h"

namespace Crown::API::Telemetry {
    namespace {
        using detail::Call;

        // The core caps the long polls of CrownTelemetryExportState and CrownTelemetryRemoteChanges at this.
        constexpr int kMaxWaitMs = 20000;
        // CrownTelemetrySendLog waits for the backend at most this.
        constexpr int kMaxSendLogWaitMs = 100000;
        // A waiting call waits this much longer than the core: the answer is on its way when the wait runs out.
        constexpr int kWaitMarginMs = 10000;
        // CrownTelemetryRunner waits for the backend at most this (sender.RunnerTimeout).
        constexpr int kRunnerWaitMs = 10000;
        // CrownTelemetrySendLog packs the log before it answers, even without a wait: never under the channel's default.
        constexpr int kMinSendLogTimeoutMs = 30000;

        int Clamp(int waitMs, int max) { return std::clamp(waitMs, 0, max); }
    } // namespace

    std::vector<std::byte> ToBytes(const QByteArray &data) {
        const auto *begin = reinterpret_cast<const std::byte *>(data.constData());
        return {begin, begin + data.size()};
    }

    QByteArray FromBytes(const std::optional<std::vector<std::byte>> &data) {
        if (!data || data->empty()) return {};
        return {reinterpret_cast<const char *>(data->data()), static_cast<qsizetype>(data->size())};
    }

    bool SetDevice(::API::Client *client, bool *rpcOK, const crown::TelemetrySetDeviceRequest &request, QString *coreError) {
        crown::TelemetrySetDeviceResponse reply;
        *rpcOK = Call(client, "CrownTelemetrySetDevice", request, reply, coreError);
        return *rpcOK && reply.enabled.value_or(false);
    }

    QList<bool> IsOwn(::API::Client *client, bool *rpcOK, const QStringList &urls, QString *coreError) {
        crown::TelemetryIsOwnRequest request;
        for (const auto &url : urls) request.urls.push_back(url.toStdString());
        crown::TelemetryIsOwnResponse reply;
        *rpcOK = Call(client, "CrownTelemetryIsOwn", request, reply, coreError);
        QList<bool> own;
        // A short answer counts the rest as foreign: they then get no HWID they would not get anyway.
        for (qsizetype i = 0; i < urls.size(); ++i) {
            own.append(*rpcOK && static_cast<size_t>(i) < reply.own.size() && reply.own[i]);
        }
        return own;
    }

    bool Record(::API::Client *client, bool *rpcOK, const QString &type, const QByteArray &fieldsJson, QString *coreError) {
        crown::TelemetryRecordRequest request;
        request.type = type.toStdString();
        request.fields_json = fieldsJson.toStdString();
        crown::TelemetryRecordResponse reply;
        *rpcOK = Call(client, "CrownTelemetryRecord", request, reply, coreError);
        return *rpcOK && reply.queued.value_or(false);
    }

    crown::TelemetryState ExportState(::API::Client *client, bool *rpcOK, qint64 knownRevision, int waitMs, QString *coreError) {
        crown::TelemetryExportStateRequest request;
        waitMs = Clamp(waitMs, kMaxWaitMs);
        if (waitMs > 0) {
            request.known_revision = knownRevision;
            request.wait_ms = waitMs;
        }
        crown::TelemetryState reply;
        *rpcOK = Call(client, "CrownTelemetryExportState", request, reply, coreError, waitMs > 0 ? waitMs + kWaitMarginMs : 0);
        return *rpcOK ? reply : crown::TelemetryState{};
    }

    void RestoreState(::API::Client *client, bool *rpcOK, const QByteArray &state, QString *coreError) {
        crown::TelemetryRestoreStateRequest request;
        request.state = ToBytes(state);
        crown::TelemetryRestoreStateResponse reply;
        *rpcOK = Call(client, "CrownTelemetryRestoreState", request, reply, coreError);
    }

    crown::TelemetryRunnerBoard Runner(::API::Client *client, int score, const QString &nickname, bool *rpcOK,
                                       QString *coreError) {
        crown::TelemetryRunnerRequest request;
        if (score != 0) request.score = score;
        if (!nickname.isEmpty()) request.nickname = nickname.toStdString();
        crown::TelemetryRunnerBoard reply;
        *rpcOK = Call(client, "CrownTelemetryRunner", request, reply, coreError, kRunnerWaitMs + kWaitMarginMs);
        return *rpcOK ? reply : crown::TelemetryRunnerBoard{};
    }

    crown::TelemetryStatus Status(::API::Client *client, bool *rpcOK, QString *coreError) {
        crown::TelemetryStatusRequest request;
        crown::TelemetryStatus reply;
        *rpcOK = Call(client, "CrownTelemetryStatus", request, reply, coreError);
        return *rpcOK ? reply : crown::TelemetryStatus{};
    }

    void Trigger(::API::Client *client, bool *rpcOK, const QString &reason, QString *coreError) {
        crown::TelemetryTriggerRequest request;
        request.reason = reason.toStdString();
        crown::TelemetryTriggerResponse reply;
        *rpcOK = Call(client, "CrownTelemetryTrigger", request, reply, coreError);
    }

    crown::TelemetryRemoteChanges RemoteChanges(::API::Client *client, bool *rpcOK, qint64 knownRevision, int waitMs,
                                                QString *coreError) {
        crown::TelemetryRemoteChangesRequest request;
        waitMs = Clamp(waitMs, kMaxWaitMs);
        if (waitMs > 0) {
            request.known_revision = knownRevision;
            request.wait_ms = waitMs;
        }
        crown::TelemetryRemoteChanges reply;
        *rpcOK = Call(client, "CrownTelemetryRemoteChanges", request, reply, coreError, waitMs > 0 ? waitMs + kWaitMarginMs : 0);
        return *rpcOK ? reply : crown::TelemetryRemoteChanges{};
    }

    void RemoteChangeResult(::API::Client *client, bool *rpcOK, const crown::TelemetryRemoteChangeResultRequest &request,
                            QString *coreError) {
        crown::TelemetryRemoteChangeResultResponse reply;
        *rpcOK = Call(client, "CrownTelemetryRemoteChangeResult", request, reply, coreError);
    }

    crown::TelemetryRemoteHistory RemoteHistory(::API::Client *client, bool *rpcOK, QString *coreError) {
        crown::TelemetryRemoteHistoryRequest request;
        crown::TelemetryRemoteHistory reply;
        *rpcOK = Call(client, "CrownTelemetryRemoteHistory", request, reply, coreError);
        return *rpcOK ? reply : crown::TelemetryRemoteHistory{};
    }

    crown::TelemetrySendLogResponse SendLog(::API::Client *client, bool *rpcOK, const crown::TelemetrySendLogRequest &request,
                                            QString *coreError) {
        auto clamped = request;
        const int waitMs = Clamp(request.wait_ms.value_or(0), kMaxSendLogWaitMs);
        clamped.wait_ms = waitMs;
        crown::TelemetrySendLogResponse reply;
        *rpcOK = Call(client, "CrownTelemetrySendLog", clamped, reply, coreError,
                       std::max(waitMs + kWaitMarginMs, kMinSendLogTimeoutMs));
        return *rpcOK ? reply : crown::TelemetrySendLogResponse{};
    }

    QString ReportCrash(::API::Client *client, bool *rpcOK, const crown::TelemetryReportCrashRequest &request, QString *coreError) {
        crown::TelemetryReportCrashResponse reply;
        *rpcOK = Call(client, "CrownTelemetryReportCrash", request, reply, coreError);
        return *rpcOK ? QString::fromStdString(reply.event_id.value_or(std::string())) : QString();
    }
} // namespace Crown::API::Telemetry
