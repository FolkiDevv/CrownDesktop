#include "src/crown/repair/os/FirewallCheck.h"

#ifdef Q_OS_WIN
#include <QCoreApplication>

#include "include/global/Configs.hpp"
#include "include/sys/CoreElevation.hpp"
#include "src/crown/repair/os/OsPlatform.h"
#endif

namespace Crown::Repair::Os {

    CheckResult CheckFirewall() {
#ifdef Q_OS_WIN
        // The client, the core beside it, and the copy the elevation grant runs TUN from.
        const QStringList programs{QCoreApplication::applicationFilePath(), Configs::FindCoreRealPath(),
                                   Sys::CoreElevation::GrantedCorePath()};
        QString error;
        const QStringList rules = Platform::FirewallOutboundBlocks(programs, &error);
        return DecideFirewall(true, rules, error);
#else
        return DecideFirewall(false, {}, {});
#endif
    }

} // namespace Crown::Repair::Os
