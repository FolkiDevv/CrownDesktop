#include "include/crown/api/CrownApi.h"

#include <exception>
#include <string>
#include <vector>

#include "include/api/RPC.h"

namespace Crown::API {
    namespace {
        // Calls method and parses the reply into reply. spb throws on malformed input; uncaught on a worker thread
        // that would end the process.
        template <typename Request, typename Reply>
        bool Call(::API::Client *client, const char *method, const Request &request, Reply &reply, QString *coreError) {
            if (client == nullptr) {
                if (coreError) *coreError = QStringLiteral("the core is not running");
                return false;
            }
            std::vector<uint8_t> response;
            const int status = client->CallCrown(QString::fromLatin1(method), spb::pb::serialize<std::string>(request), response);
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
} // namespace Crown::API
