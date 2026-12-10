#pragma once

#ifndef Q_MOC_RUN
#include <core/crown/api/crown.pb.h>
#endif

#include <QString>

namespace API {
    class Client;
}

// The Crown methods of the core (core/crown/api/crown.proto) on the channel of API::Client, apart from Throne's RPC.cpp
// (ADR 0001). Each sets *rpcOK to whether the core answered; coreError, when given, receives the core's error or why
// the call failed.
namespace Crown::API {
    // Sets the overlay and the tuning of the managed auto-selectors for the next Start only; a Start without it runs the
    // config as it is. A second call replaces the first.
    void PrepareStart(::API::Client *client, bool *rpcOK, const crown::PrepareStartRequest &request, QString *coreError = nullptr);

    // The check configuration in effect: the keywords of the servers for whitelists, the tier patterns built from them
    // and the network check of the managed auto-selectors.
    crown::GetCheckConfigResponse GetCheckConfig(::API::Client *client, bool *rpcOK, QString *coreError = nullptr);
} // namespace Crown::API
