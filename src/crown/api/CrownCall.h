#pragma once

#include <exception>
#include <string>
#include <vector>

#include <QString>

#include "include/api/RPC.h"

// The one call of a Crown method on the channel of API::Client, shared by CrownApi.cpp and CrownTelemetryApi.cpp.
namespace Crown::API::detail {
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
} // namespace Crown::API::detail
