#include "src/crown/repair/RepairScreenModel.h"

namespace Crown::Repair {

    const QStringList &RepairScreenModel::StepOrder() {
        // The contract's order (#84); the run takes the real one from CrownRepairPlan.
        static const QStringList order{
            QStringLiteral("internet"),   QStringLiteral("whitelists"), QStringLiteral("clock"),
            QStringLiteral("other_vpn"),  QStringLiteral("service"),    QStringLiteral("proxy_port"),
            QStringLiteral("firewall"),   QStringLiteral("dns_direct"), QStringLiteral("subscription"),
            QStringLiteral("servers"),    QStringLiteral("dns_vpn"),    QStringLiteral("sites_vpn"),
            QStringLiteral("ru_direct"),
        };
        return order;
    }

    RepairScreenModel RepairScreenModel::Initial() {
        RepairScreenModel model;
        for (const auto &step : StepOrder()) model.steps.append(StepRow{.step = step});
        return model;
    }

}
