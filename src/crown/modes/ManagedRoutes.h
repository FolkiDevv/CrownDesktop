#pragma once

#include <memory>

#include <QByteArray>
#include <QString>

namespace Configs {
    class RouteProfile;
}

// Routing profiles Crown manages (Crown for Android's "managed" entities, design.md D5): ordinary Throne routing profiles
// whose ids Crown keeps in CrownSettings, one key each. Crown brings one back when it was deleted in the classic
// interface and puts its content back when it was edited there, but only when Ensure() runs: at the next application of
// a mode, never behind the user's back. The traffic modes (#41) keep «Умный» and «Белые списки» here; «Авто» (#33) and
// «Авто · белые списки» (#32) build on them. Main thread only.
namespace Crown::ManagedRoutes {

    struct Ensured {
        // -1 when the profile could not be created or restored; `error` says why.
        int id = -1;
        // The profile was created or its content rewritten. A running core keeps the old content until its next start.
        bool changed = false;
        QString error;
    };

    // The stored id while that routing profile still exists, else -1. Creates nothing.
    int Id(const QString &key);

    // Creates the routing profile from `desired` when the stored one is gone, or rewrites it in place when its name, rules,
    // default outbound or DNS differ from `desired`; the id is kept under `key`. `desired` is a template: its id is
    // ignored and it is not stored itself. Fails while the classic interface's routing settings are open, since they
    // write every profile back on OK.
    Ensured Ensure(const QString &key, const Configs::RouteProfile &desired);

    // What Ensure() compares: name, default outbound, raw route, the rules in their share form (switched-off ones
    // included) and the profile's own DNS.
    QByteArray Fingerprint(const Configs::RouteProfile &profile);

}
