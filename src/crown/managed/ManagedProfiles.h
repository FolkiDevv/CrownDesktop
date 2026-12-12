#pragma once

#include <functional>
#include <memory>

#include <QString>

namespace Configs {
    class Profile;
}

// Crown's managed profiles: ordinary Throne profiles that Crown creates and keeps to its own definition, so the engine
// needs nothing new to run them. The managed auto-selectors of «Серверы» (#40) live here; «Авто · белые списки» (#32)
// and the traffic modes (#41) use the same mechanism.
//
// - Each profile lives under a stable key (CrownSettings "managed_profiles": key -> id and type).
// - They all sit in one service group, «Crown · служебная» (CrownSettings "managed_group"), which the classic interface
//   shows and the simple one hides (IsServiceGroup).
// - Ensure() finds the profile, recreates it when it was deleted, moved out of the service group or got another type in
//   the classic interface (the moved one stays the user's), and puts the definition back when it was edited there: the
//   name and whatever the spec's apply() owns. Fields apply() does not touch stay as the user set them.
//
// Main thread only: it goes through Engine::GroupService and Engine::ProfileService.
namespace Crown::Managed {

    struct ProfileSpec {
        // Stable, e.g. "servers.auto".
        QString key;
        // Throne's profile type, e.g. "autoselector".
        QString type;
        // The name the classic interface shows, e.g. «Crown · Авто».
        QString name;
        // Brings the profile (new or stored) to the definition; true when it changed something.
        std::function<bool(Configs::Profile &profile)> apply;
    };

    // The profile id, or -1 with error set when the service group or the profile cannot be saved. changed: the stored
    // definition is new (made, or put back): a running copy of it runs the old one until restarted.
    int Ensure(const ProfileSpec &spec, QString *error = nullptr, bool *changed = nullptr);

    // The stored profile when it is still Crown's (in the service group, of the type it was made with), else -1.
    // Creates and changes nothing.
    int StoredId(const QString &key);

    // Whether profileId is one of the stored managed profiles.
    bool IsManaged(int profileId);

    // The service group, -1 while none was made (or it was deleted).
    int ServiceGroupId();
    bool IsServiceGroup(int groupId);

    // CrownSettings keys.
    extern const QString ProfilesKey;
    extern const QString GroupKey;

}
