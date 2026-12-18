#pragma once

#ifndef Q_MOC_RUN
#include <core/crown/api/telemetry.pb.h>
#endif

#include <cstddef>
#include <optional>
#include <vector>

#include <QByteArray>
#include <QList>
#include <QString>
#include <QStringList>

namespace API {
    class Client;
}

// The telemetry methods of the core (core/crown/api/telemetry.proto, FolkiDevv/CrownDesktop#96) on the channel of
// API::Client, as CrownApi.h. Each sets *rpcOK to whether the core answered; coreError, when given, receives the core's
// error or why the call failed. A method whose task is not merged yet fails with the core's "telemetry: not ready".
//
// The core keeps the state of telemetry in memory only: the client stores ExportState's blob and gives it back with
// RestoreState at the next start. The order at the start of every core process: RestoreState, then SetDevice, then the
// rest; no ExportState blob is written over the stored one before RestoreState has answered.
namespace Crown::API::Telemetry {
    // Every subscription with its effective HWID, the client's and the OS's version and the model. Returns whether
    // telemetry is on: the build has the backend's address and an own subscription is among them.
    bool SetDevice(::API::Client *client, bool *rpcOK, const crown::TelemetrySetDeviceRequest &request,
                   QString *coreError = nullptr);

    // Which of urls belong to own subscriptions, in their order: they get the HWID headers whatever the settings.
    QList<bool> IsOwn(::API::Client *client, bool *rpcOK, const QStringList &urls, QString *coreError = nullptr);

    // Queues an event of the client: its type and its own fields as a JSON object. Returns whether it was queued (false
    // while telemetry is off); an unknown type or oversized fields fail the call.
    bool Record(::API::Client *client, bool *rpcOK, const QString &type, const QByteArray &fieldsJson,
                QString *coreError = nullptr);

    // The state blob to store and its revision. waitMs > 0 is a long poll as Crown::API::QueryAutoState: the core
    // answers once the revision differs from knownRevision, or after waitMs (at most 20000). With waitMs <= 0 the core
    // answers at once and knownRevision is not sent.
    crown::TelemetryState ExportState(::API::Client *client, bool *rpcOK, qint64 knownRevision = 0, int waitMs = 0,
                                      QString *coreError = nullptr);

    // Gives the stored blob to a new core process: once, before the first SetDevice. An empty blob restores nothing and
    // succeeds; a broken or foreign one fails the call, and the state starts empty.
    void RestoreState(::API::Client *client, bool *rpcOK, const QByteArray &state, QString *coreError = nullptr);

    // What the «Телеметрия» section shows.
    crown::TelemetryStatus Status(::API::Client *client, bool *rpcOK, QString *coreError = nullptr);
    // The game's leaderboard (#240): a read with score 0 and no nickname, a finished run's score, a new nickname. Only
    // while telemetry is on; waits up to 10 s for the backend, so call it off the GUI thread. rpcOK is false on any
    // failure (telemetry off, invalid input, no answer), with the core's reason in coreError.
    crown::TelemetryRunnerBoard Runner(::API::Client *client, int score, const QString &nickname, bool *rpcOK,
                                       QString *coreError = nullptr);

    // A cause to send now: "foreground", "subscription" or "exit".
    void Trigger(::API::Client *client, bool *rpcOK, const QString &reason, QString *coreError = nullptr);

    // The checked remote changes waiting for the client; a long poll as ExportState.
    crown::TelemetryRemoteChanges RemoteChanges(::API::Client *client, bool *rpcOK, qint64 knownRevision = 0, int waitMs = 0,
                                                QString *coreError = nullptr);

    // What the client did with a remote change.
    void RemoteChangeResult(::API::Client *client, bool *rpcOK, const crown::TelemetryRemoteChangeResultRequest &request,
                            QString *coreError = nullptr);

    // The history of remote changes, newest first.
    crown::TelemetryRemoteHistory RemoteHistory(::API::Client *client, bool *rpcOK, QString *coreError = nullptr);

    // Sends a log to support; the call waits for the core up to the request's wait_ms (at most 100000) and a margin.
    crown::TelemetrySendLogResponse SendLog(::API::Client *client, bool *rpcOK, const crown::TelemetrySendLogRequest &request,
                                            QString *coreError = nullptr);

    // A crash of the client or of the core, for the crash event. Returns the event's id, empty when none was queued.
    QString ReportCrash(::API::Client *client, bool *rpcOK, const crown::TelemetryReportCrashRequest &request,
                        QString *coreError = nullptr);

    // QByteArray and the bytes fields of telemetry.proto.
    std::vector<std::byte> ToBytes(const QByteArray &data);
    QByteArray FromBytes(const std::optional<std::vector<std::byte>> &data);
} // namespace Crown::API::Telemetry
