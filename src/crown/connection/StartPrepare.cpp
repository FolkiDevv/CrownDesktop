#include "src/crown/connection/StartPrepare.h"

#include <QCoreApplication>
#include <QStringList>

#include "include/api/RPC.h"
#include "include/configs/ConfigBuild.h"
#include "include/crown/api/CrownApi.h"
#include "include/database/entities/Profile.h"
#include "include/global/Utils.hpp"
#include "src/crown/autoselector/WarmCutoff.h"

namespace Crown::Connection {

    void PrepareStart(const Configs::BuildConfigResult &result) {
        crown::PrepareStartRequest request;
        QStringList tuned;
        for (const auto &build : result.autoSelectors) {
            if (build.profile == nullptr || build.groupTag.isEmpty()) continue;
            const auto kind = AutoSelector::KindOf(build.profile->id);
            if (kind == AutoSelector::ManagedKind::None) continue;
            const auto tag = build.groupTag.toStdString();
            request.managed_selector_tags.push_back(tag);
            if (kind == AutoSelector::ManagedKind::Auto) request.auto_selector_tag = tag;
            else request.auto_whitelist_selector_tag = tag;
            tuned << build.groupTag;
        }
        bool rpcOK = false;
        QString error;
        Crown::API::PrepareStart(::API::defaultClient, &rpcOK, request, &error);
        if (!rpcOK) {
            MW_show_log(QCoreApplication::translate("Crown::Connection",
                                                    "[Crown] The core did not take the start settings (%1); the managed «Auto» "
                                                    "runs with the settings of the classic interface.")
                            .arg(error));
            return;
        }
        if (!tuned.isEmpty()) MW_show_log(QStringLiteral("[Crown] The core tunes the managed «Auto» selector(s): %1").arg(tuned.join(QStringLiteral(", "))));
    }

}
