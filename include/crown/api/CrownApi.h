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

    // Starts the «Авто» session when the client goes to «Подключение», before it builds the config; ends it on the
    // disconnect or a failed start. Stop and a failed Start end it in the core too, so every Start, a reload's as well,
    // comes after SetSession(true).
    void SetSession(::API::Client *client, bool *rpcOK, bool active, QString *coreError = nullptr);

    // The traffic mode the user chose: "auto", "smart", "whitelist", or empty while never chosen. revision grows with
    // every choice. The running core takes the mode's rules at once, without a restart; it checks nothing by itself.
    void SetTrafficMode(::API::Client *client, bool *rpcOK, const QString &mode, qint64 revision, bool whitelistServerSelected,
                        QString *coreError = nullptr);

    // Checks the physical network now (the user chose «Авто», or a configuration for whitelists); reason goes to the
    // journal. Without a session the next session checks at its start.
    void CheckNetwork(::API::Client *client, bool *rpcOK, const QString &reason, QString *coreError = nullptr);

    // The watcher's state. waitMs = 0 answers at once, for a poll as AutoSelectorMonitor's. waitMs > 0 is a long poll:
    // the core answers once the state's revision differs from knownRevision, or after waitMs (at most 20000); call it
    // in a loop from a thread of its own with the last revision to follow every change.
    crown::AutoState QueryAutoState(::API::Client *client, bool *rpcOK, qint64 knownRevision = 0, int waitMs = 0,
                                    QString *coreError = nullptr);

    // What «Авто» learned (ADR 0014), for the client to keep; memory is empty while the core knows nothing or nothing
    // changed since knownRevision. Only for a core whose last Start had auto_learning.
    crown::AutoMemory QueryAutoMemory(::API::Client *client, bool *rpcOK, qint64 knownRevision, QString *coreError = nullptr);

    // Downloads the check configuration now and returns the version in effect after it; a failed download is an
    // error, and the configuration in effect stays.
    int RefreshCheckConfig(::API::Client *client, bool *rpcOK, QString *coreError = nullptr);

    // The list of «Сервисы маршрутизации» in effect for this OS (core/crown/routing): groups and services in order, each
    // service's rules by rule sets or by process names. A rule set comes with its srslist.h name and its URL: use the
    // name only when rule_set_list_url() knows it, else the URL. The core downloads newer copies by itself; the bundled
    // one answers without network. Empty when the core did not answer.
    crown::GetRoutingServicesResponse GetRoutingServices(::API::Client *client, bool *rpcOK, QString *coreError = nullptr);

    // The services whose rules the running core cannot apply now (ADR 0012): a rule set of theirs never downloaded on
    // this device and failed to download at the start; the core retries it. Empty while no core runs, and when the core
    // did not answer.
    crown::RoutingState QueryRoutingState(::API::Client *client, bool *rpcOK, QString *coreError = nullptr);

    // Looks for a Crown release newer than request.current_version (FolkiDevv/CrownDesktop#9): found is false without
    // one. A failed or malformed version file is an error; the call can take up to 45 s.
    crown::CheckUpdateResponse CheckUpdate(::API::Client *client, bool *rpcOK, const crown::CheckUpdateRequest &request,
                                           QString *coreError = nullptr);
    // «Починка» (crown.proto, CrownRepair*): the core holds the plan, its network checks, the verdict and the report;
    // the client runs the steps and the fixes. The keys of steps, statuses, findings and fixes are in crown.proto.

    // The steps in order and who runs each: "core" or "client".
    crown::RepairPlanResponse RepairPlan(::API::Client *client, bool *rpcOK, QString *coreError = nullptr);

    // One step: skipped by the plan, the core's network check, or status "client" (the client runs the step). Waits up
    // to 160 s: servers, dns_vpn and sites_vpn take up to 150 s in the core.
    crown::RepairStepResult RepairCheck(::API::Client *client, bool *rpcOK, const crown::RepairCheckRequest &request,
                                        QString *coreError = nullptr);

    // The verdict over the results of a run.
    crown::RepairVerdict RepairVerdict(::API::Client *client, bool *rpcOK, const crown::RepairVerdictRequest &request,
                                       QString *coreError = nullptr);

    // The redacted report archive as bytes, with its suggested file name; the client saves it.
    crown::RepairExportResponse RepairExport(::API::Client *client, bool *rpcOK, const crown::RepairExportRequest &request,
                                             QString *coreError = nullptr);

    // Queues the telemetry event repair_run of a run that ended (#109); queued is false while telemetry is off.
    crown::RepairRecordRunResponse RepairRecordRun(::API::Client *client, bool *rpcOK, const crown::RepairRecordRunRequest &request,
                                                   QString *coreError = nullptr);
} // namespace Crown::API
