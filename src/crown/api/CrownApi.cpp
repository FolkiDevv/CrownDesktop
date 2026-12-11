#include "include/crown/api/CrownApi.h"

#include <algorithm>
#include <exception>
#include <string>
#include <vector>

#include "include/api/RPC.h"

namespace Crown::API {
    namespace {
        // The core caps the long poll of CrownQueryAutoState at this.
        constexpr int kMaxStateWaitMs = 20000;
        // A long poll's call waits this much longer than the core: the answer is on its way when the wait runs out.
        constexpr int kStateWaitMarginMs = 10000;
        // CrownRefreshCheckConfig: the core's download takes up to 30 s, longer than the channel's default timeout.
        constexpr int kRefreshTimeoutMs = 45000;
        // CrownCheckUpdate: the core's two downloads take up to 30 s together (core/crown/update CheckTimeout).
        constexpr int kCheckUpdateTimeoutMs = 45000;
        // CrownRepairCheck: servers, dns_vpn and sites_vpn take up to 150 s in the core.
        constexpr int kRepairCheckTimeoutMs = 160000;
        // CrownRepairExport: the core redacts the log and packs the archive.
        constexpr int kRepairExportTimeoutMs = 60000;

        // Calls method and parses the reply into reply; timeoutMs 0 is the channel's default. spb throws on malformed
        // input; uncaught on a worker thread that would end the process.
        template <typename Request, typename Reply>
        bool Call(::API::Client *client, const char *method, const Request &request, Reply &reply, QString *coreError,
                  int timeoutMs = 0) {
            if (client == nullptr) {
                if (coreError) *coreError = QStringLiteral("the core is not running");
                return false;
            }
            std::vector<uint8_t> response;
            const int status =
                client->CallCrown(QString::fromLatin1(method), spb::pb::serialize<std::string>(request), response, timeoutMs);
            if (status != 0) {
                if (coreError) {
                    *coreError = response.empty()
                        ? QStringLiteral("IPC call %1 failed (code %2)").arg(QLatin1String(method)).arg(status)
                        : QString::fromUtf8(reinterpret_cast<const char *>(response.data()), static_cast<int>(response.size()));
                }
                return false;
            }
            try {
                reply = spb::pb::deserialize<Reply>(response);
                return true;
            } catch (const std::exception &e) {
                if (coreError) *coreError = QStringLiteral("malformed %1 reply: %2").arg(QLatin1String(method), QString::fromUtf8(e.what()));
            } catch (...) {
                if (coreError) *coreError = QStringLiteral("malformed %1 reply").arg(QLatin1String(method));
            }
            return false;
        }
    } // namespace

    void PrepareStart(::API::Client *client, bool *rpcOK, const crown::PrepareStartRequest &request, QString *coreError) {
        crown::PrepareStartResponse reply;
        *rpcOK = Call(client, "CrownPrepareStart", request, reply, coreError);
    }

    crown::GetCheckConfigResponse GetCheckConfig(::API::Client *client, bool *rpcOK, QString *coreError) {
        crown::GetCheckConfigRequest request;
        crown::GetCheckConfigResponse reply;
        *rpcOK = Call(client, "CrownGetCheckConfig", request, reply, coreError);
        return *rpcOK ? reply : crown::GetCheckConfigResponse{};
    }

    void SetSession(::API::Client *client, bool *rpcOK, bool active, QString *coreError) {
        crown::SetSessionRequest request;
        request.active = active;
        crown::SetSessionResponse reply;
        *rpcOK = Call(client, "CrownSetSession", request, reply, coreError);
    }

    void SetTrafficMode(::API::Client *client, bool *rpcOK, const QString &mode, qint64 revision, bool whitelistServerSelected,
                        QString *coreError) {
        crown::SetTrafficModeRequest request;
        request.mode = mode.toStdString();
        request.revision = revision;
        request.whitelist_server_selected = whitelistServerSelected;
        crown::SetTrafficModeResponse reply;
        *rpcOK = Call(client, "CrownSetTrafficMode", request, reply, coreError);
    }

    void CheckNetwork(::API::Client *client, bool *rpcOK, const QString &reason, QString *coreError) {
        crown::CheckNetworkRequest request;
        request.reason = reason.toStdString();
        crown::CheckNetworkResponse reply;
        *rpcOK = Call(client, "CrownCheckNetwork", request, reply, coreError);
    }

    crown::AutoState QueryAutoState(::API::Client *client, bool *rpcOK, qint64 knownRevision, int waitMs, QString *coreError) {
        crown::QueryAutoStateRequest request;
        waitMs = std::clamp(waitMs, 0, kMaxStateWaitMs);
        if (waitMs > 0) {
            request.known_revision = knownRevision;
            request.wait_ms = waitMs;
        }
        crown::AutoState reply;
        *rpcOK = Call(client, "CrownQueryAutoState", request, reply, coreError, waitMs > 0 ? waitMs + kStateWaitMarginMs : 0);
        return *rpcOK ? reply : crown::AutoState{};
    }

    int RefreshCheckConfig(::API::Client *client, bool *rpcOK, QString *coreError) {
        crown::RefreshCheckConfigRequest request;
        crown::RefreshCheckConfigResponse reply;
        *rpcOK = Call(client, "CrownRefreshCheckConfig", request, reply, coreError, kRefreshTimeoutMs);
        return *rpcOK ? reply.version.value_or(0) : 0;
    }

    crown::CheckUpdateResponse CheckUpdate(::API::Client *client, bool *rpcOK, const crown::CheckUpdateRequest &request,
                                           QString *coreError) {
        crown::CheckUpdateResponse reply;
        *rpcOK = Call(client, "CrownCheckUpdate", request, reply, coreError, kCheckUpdateTimeoutMs);
        return *rpcOK ? reply : crown::CheckUpdateResponse{};
    }

    crown::RepairPlanResponse RepairPlan(::API::Client *client, bool *rpcOK, QString *coreError) {
        crown::RepairPlanRequest request;
        crown::RepairPlanResponse reply;
        *rpcOK = Call(client, "CrownRepairPlan", request, reply, coreError);
        return *rpcOK ? reply : crown::RepairPlanResponse{};
    }

    crown::RepairStepResult RepairCheck(::API::Client *client, bool *rpcOK, const crown::RepairCheckRequest &request,
                                        QString *coreError) {
        crown::RepairStepResult reply;
        *rpcOK = Call(client, "CrownRepairCheck", request, reply, coreError, kRepairCheckTimeoutMs);
        return *rpcOK ? reply : crown::RepairStepResult{};
    }

    crown::RepairVerdict RepairVerdict(::API::Client *client, bool *rpcOK, const crown::RepairVerdictRequest &request,
                                       QString *coreError) {
        crown::RepairVerdict reply;
        *rpcOK = Call(client, "CrownRepairVerdict", request, reply, coreError);
        return *rpcOK ? reply : crown::RepairVerdict{};
    }

    crown::RepairExportResponse RepairExport(::API::Client *client, bool *rpcOK, const crown::RepairExportRequest &request,
                                             QString *coreError) {
        crown::RepairExportResponse reply;
        *rpcOK = Call(client, "CrownRepairExport", request, reply, coreError, kRepairExportTimeoutMs);
        return *rpcOK ? reply : crown::RepairExportResponse{};
    }
} // namespace Crown::API
