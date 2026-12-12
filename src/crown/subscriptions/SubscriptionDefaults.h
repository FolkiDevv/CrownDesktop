#pragma once

#include <QString>

namespace Configs {
    struct SettingsValues;
}

// The subscription settings the simple interface wants, set once per profile (#43, FolkiDevv/Crown SimpleDefaults.kt):
// - «Отправлять HWID» (sub_send_hwid): many panels serve only a placeholder server to a client without the device headers;
// - automatic updates of subscriptions, daily (sub_auto_update = 1440 minutes);
// - «как просит провайдер» (sub_respect_server_interval): profile-update-interval wins over the daily interval.
// A setting still at Throne's default is taken as never set by the user and gets Crown's; any other value is the user's
// and stays, so automatic updates the user switched off stay off. The CrownSettings flag makes it a one-time step: what
// the user changes afterwards is never overridden.
namespace Crown::Subscriptions::Defaults {

    // CrownSettings: true once the defaults were applied on this profile.
    extern const QString AppliedKey;

    // The daily interval of automatic updates, in minutes.
    constexpr int kDailyMinutes = 24 * 60;

    // Applies Crown's defaults to the values still at Throne's defaults; true when it changed any. Pure, for tests.
    bool ApplyTo(Configs::SettingsValues &values);

    // Main thread, after the engine is up: applies them once (Engine::SettingsService, so the update timer follows).
    void ApplyOnce();

}
