#include "src/crown/connection/StartPrepare.h"

#include <QCoreApplication>
#include <QHash>
#include <QStringList>

#include "include/api/RPC.h"
#include "include/configs/ConfigBuild.h"
#include "include/configs/generate_internal.h"
#include "include/crown/api/CrownApi.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/database/GroupsRepo.h"
#include "include/database/entities/Profile.h"
#include "include/global/Configs.hpp"
#include "include/global/Utils.hpp"
#include "src/crown/autoselector/OwnSelector.h"
#include "src/crown/autoselector/WarmCutoff.h"
#include "src/crown/modes/AutoMode.h"
#include "src/crown/telemetry/StartServers.h"

namespace Crown::Connection {

    namespace {
        namespace Servers = Crown::Telemetry::StartServers;

        // A server of its own: neither a chain of servers nor an auto-selector of them.
        bool crownStartIsServer(const std::shared_ptr<Configs::Profile> &profile) {
            return profile != nullptr && profile->type != QStringLiteral("chain") && profile->type != QStringLiteral("autoselector");
        }

        // The outbound the connection runs: the started auto-selector's group, else the started server's outbound, which
        // the exit wrapper (WARP in front) moves to warp-bypass (Configs gen::buildOutboundsSection).
        QString crownStartServerTag(const Configs::BuildConfigResult &result, const std::shared_ptr<Configs::Profile> &ent) {
            for (const auto &build : result.autoSelectors) {
                if (build.profile != nullptr && build.profile->id == ent->id) return build.groupTag;
            }
            const auto warpBypass = QString::fromLatin1(Configs::gen::tags::warpBypass);
            return result.outboundNames.contains(warpBypass) ? warpBypass : QString::fromLatin1(Configs::gen::tags::proxy);
        }

        // The servers of the config that may be own ones: the started server and the members of every auto-selector.
        QList<Servers::Outbound> crownStartOutbounds(const Configs::BuildConfigResult &result, const std::shared_ptr<Configs::Profile> &ent,
                                                     const QString &serverTag) {
            QHash<int, QString> urls;
            const auto urlOf = [&urls](int gid) {
                if (const auto it = urls.constFind(gid); it != urls.constEnd()) return *it;
                const auto group = Configs::dataManager->groupsRepo->GetGroup(gid);
                const QString url = group != nullptr ? group->url : QString();
                urls.insert(gid, url);
                return url;
            };
            const auto outbound = [&urlOf](const QString &tag, const std::shared_ptr<Configs::Profile> &profile) {
                const QString name = profile->outbound != nullptr ? profile->outbound->name : profile->name;
                return Servers::Outbound{tag, urlOf(profile->gid), name};
            };
            QList<Servers::Outbound> outbounds;
            if (crownStartIsServer(ent) && !serverTag.isEmpty()) outbounds.append(outbound(serverTag, ent));
            for (const auto &build : result.autoSelectors) {
                for (const auto &[tag, member] : build.members) {
                    if (crownStartIsServer(member)) outbounds.append(outbound(tag, member));
                }
            }
            return outbounds;
        }

        // The fields of request for the connection events (#139).
        void crownStartTelemetry(crown::PrepareStartRequest &request, const Configs::BuildConfigResult &result,
                                 const std::shared_ptr<Configs::Profile> &ent, bool restart, const QString &autoRebuild) {
            request.restart = restart;
            request.auto_rebuild = autoRebuild.toStdString();
            if (ent == nullptr) return;
            const QString serverTag = crownStartServerTag(result, ent);
            request.server_tag = serverTag.toStdString();
            const auto outbounds = crownStartOutbounds(result, ent, serverTag);
            const auto urls = Servers::SubscriptionUrls(outbounds);
            if (urls.isEmpty()) return;
            bool ok = false;
            QString error;
            const auto answers = Crown::API::Telemetry::IsOwn(::API::defaultClient, &ok, urls, &error);
            if (!ok) {
                MW_show_log(QStringLiteral("[Crown] Could not tell the own servers of this start (%1): the connection events "
                                           "count them as foreign.").arg(error));
                return;
            }
            QHash<QString, bool> own;
            for (qsizetype i = 0; i < urls.size(); ++i) own.insert(urls.at(i), answers.value(i, false));
            for (const auto &server : Servers::Own(outbounds, own)) {
                crown::OwnServer item;
                item.tag = server.tag.toStdString();
                item.name = server.name.toStdString();
                request.own_servers.push_back(item);
            }
        }
    } // namespace

    void BeginStart() {
        AutoMode::StartSession("with the connection");
    }

    void PrepareStart(Configs::BuildConfigResult &result, const std::shared_ptr<Configs::Profile> &ent, bool restart,
                      const QString &autoRebuild) {
        crown::PrepareStartRequest request;
        QStringList tuned;
        request.crown_auto_selector = AutoSelector::OwnSelectorOn();
        for (const auto &build : result.autoSelectors) {
            if (build.profile == nullptr || build.groupTag.isEmpty()) continue;
            if (AutoSelector::IsCountry(build.profile->id)) {
                request.country_selector_tags.push_back(build.groupTag.toStdString());
                continue;
            }
            const auto kind = AutoSelector::KindOf(build.profile->id);
            if (kind == AutoSelector::ManagedKind::None) continue;
            const auto tag = build.groupTag.toStdString();
            request.managed_selector_tags.push_back(tag);
            if (kind == AutoSelector::ManagedKind::Auto) request.auto_selector_tag = tag;
            else request.auto_whitelist_selector_tag = tag;
            tuned << build.groupTag;
        }
        crownStartTelemetry(request, result, ent, restart, autoRebuild);
        const bool overlay = AutoMode::PrepareStart(request, result);
        bool rpcOK = false;
        QString error;
        Crown::API::PrepareStart(::API::defaultClient, &rpcOK, request, &error);
        if (!rpcOK && overlay) {
            // The tuning without the overlay rather than nothing: «Авто» then runs as «Умный» in this connection.
            MW_show_log(QStringLiteral("[Crown] The core did not take the whitelist rules (%1); «Auto» runs as «Smart» until the next connection").arg(error));
            request.overlay.reset();
            request.overlay_route_index.reset();
            request.overlay_dns_index.reset();
            request.overlay_remote_dns_disable_ipv6.reset();
            request.overlay_tags.reset();
            Crown::API::PrepareStart(::API::defaultClient, &rpcOK, request, &error);
        }
        if (!rpcOK) {
            MW_show_log(QCoreApplication::translate("Crown::Connection",
                                                    "[Crown] The core did not take the start settings (%1); the managed «Auto» "
                                                    "runs with the settings of the classic interface.")
                            .arg(error));
            return;
        }
        if (request.overlay.value_or(false)) {
            AutoMode::NoteOverlay(result, request.overlay_route_index.value_or(-1));
            MW_show_log(QStringLiteral("[Crown] The config carries the whitelist rules of «Auto» (route rule %1, DNS rule %2)")
                            .arg(request.overlay_route_index.value_or(-1))
                            .arg(request.overlay_dns_index.value_or(-1)));
        }
        if (!tuned.isEmpty()) MW_show_log(QStringLiteral("[Crown] The core tunes the managed «Auto» selector(s): %1").arg(tuned.join(QStringLiteral(", "))));
        if (request.crown_auto_selector.value_or(false))
            MW_show_log(QStringLiteral("[Crown] Crown's own auto-select is on: the core runs Crown's selectors on crown-auto-selector"));
    }

}
