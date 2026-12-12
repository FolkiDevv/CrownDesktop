#include "src/crown/subscriptions/SubscriptionDefaults.h"

#include "include/database/SettingsValues.h"
#include "include/engine/services/SettingsService.h"
#include "include/global/Logger.hpp"
#include "src/crown/CrownSettings.h"

namespace Crown::Subscriptions::Defaults {

    const QString AppliedKey = QStringLiteral("subscription_defaults_applied");

    bool ApplyTo(Configs::SettingsValues &values) {
        const Configs::SettingsValues throne;
        bool changed = false;
        if (values.sub_send_hwid == throne.sub_send_hwid) {
            values.sub_send_hwid = true;
            changed = true;
        }
        if (values.sub_respect_server_interval == throne.sub_respect_server_interval) {
            values.sub_respect_server_interval = true;
            changed = true;
        }
        // Throne's default is off with 30 minutes; off with another interval was the user's choice, and so is on.
        if (values.sub_auto_update == throne.sub_auto_update) {
            values.sub_auto_update = kDailyMinutes;
            changed = true;
        }
        return changed;
    }

    void ApplyOnce() {
        auto *settings = CrownSettings::instance();
        if (settings->boolValue(AppliedKey, false)) return;
        const auto error = Engine::SettingsService::Update([](Configs::SettingsValues &values) { ApplyTo(values); });
        if (error) {
            // Tried again at the next start.
            LOG_WARN(QStringLiteral("crown subscriptions: the defaults were not applied: %1").arg(error->message));
            return;
        }
        settings->setValue(AppliedKey, true);
        LOG_INFO(QStringLiteral("crown subscriptions: the defaults were applied"));
    }

}
