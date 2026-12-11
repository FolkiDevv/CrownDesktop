#include "src/crown/repair/RepairRunRecord.h"

#include <limits>

#include <QHash>
#include <QSet>

#include "include/api/RPC.h"
#include "include/crown/api/CrownApi.h"
#include "include/database/GroupsRepo.h"
#include "include/database/ProfilesRepo.h"
#include "include/global/Configs.hpp"
#include "include/global/Logger.hpp"
#include "include/global/Utils.hpp"

namespace {

    // The profile ids the results name: the servers a URL test measured and the server a fix switched ("server" is the
    // setting of ClientRepairFixes::ServerKey, by profile id).
    QSet<int> crownRunRecordServerIds(const std::vector<crown::RepairStepResult> &results) {
        QSet<int> ids;
        const auto add = [&ids](const std::optional<std::string> &value) {
            bool ok = false;
            const int id = QString::fromStdString(value.value_or(std::string())).toInt(&ok);
            if (ok && id > 0) ids.insert(id);
        };
        for (const auto &result : results) {
            if (result.servers) {
                for (const auto &[id, delay] : result.servers->delays) {
                    if (id > 0 && id <= std::numeric_limits<int>::max()) ids.insert(static_cast<int>(id));
                }
            }
            if (result.fix_change && result.fix_change->setting.value_or(std::string()) == "server") {
                add(result.fix_change->before);
                add(result.fix_change->after);
            }
        }
        return ids;
    }

    // The request for the core: the URLs of every subscription, and each named server with its name and the URL of its
    // subscription. Reads the database: off the main thread, as the report of #95 does.
    crown::RepairRecordRunRequest crownRunRecordRequest(const QString &trigger, const std::vector<crown::RepairStepResult> &results,
                                                        bool stopped) {
        crown::RepairRecordRunRequest request;
        request.trigger = trigger.toStdString();
        request.results = results;
        request.stopped = stopped;
        const auto &groups = Configs::dataManager->groupsRepo;
        QHash<int, QString> groupUrls;
        QSet<QString> seen;
        for (const int gid : groups->GetAllGroupIds()) {
            const auto group = groups->GetGroup(gid);
            if (group == nullptr) continue;
            const QString url = group->url.trimmed();
            if (url.isEmpty()) continue;
            groupUrls.insert(gid, url);
            if (!seen.contains(url)) {
                seen.insert(url);
                request.subscriptions.push_back(url.toStdString());
            }
        }
        const auto ids = crownRunRecordServerIds(results);
        const auto &profiles = Configs::dataManager->profilesRepo;
        for (const auto &profile : profiles->GetProfileBatch(QList<int>(ids.cbegin(), ids.cend()))) {
            if (profile == nullptr) continue;
            crown::RepairRunServer server;
            server.id = profile->id;
            server.name = profile->name.toStdString();
            server.subscription = groupUrls.value(profile->gid).toStdString();
            request.servers.push_back(std::move(server));
        }
        return request;
    }

} // namespace

namespace Crown::Repair {

    void RecordRun(const QString &trigger, const std::vector<crown::RepairStepResult> &results, bool stopped) {
        if (results.empty()) return;
        runOnNewThread([trigger, results, stopped] {
            const auto request = crownRunRecordRequest(trigger, results, stopped);
            bool rpcOK = false;
            QString error;
            const auto reply = Crown::API::RepairRecordRun(::API::defaultClient, &rpcOK, request, &error);
            // No URL or name in the log: the core's error is about the request's keys only.
            if (!rpcOK) {
                LOG_WARN(QStringLiteral("crown repair: repair_run not recorded: %1").arg(error));
            } else if (reply.queued.value_or(false)) {
                LOG_INFO(QStringLiteral("crown repair: repair_run (%1) queued for telemetry").arg(trigger));
            }
        });
    }

} // namespace Crown::Repair
