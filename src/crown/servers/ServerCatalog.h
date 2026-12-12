#pragma once

#include <QHash>
#include <QList>

#include "src/crown/servers/ServerList.h"

// Reads the groups and servers «Серверы» shows from Throne's database, as Crown for Android's ServerCatalog.kt: archived
// groups, Crown's service group (Crown::Managed) and auto-selectors are left out (the simple interface has its own
// «Авто»). A group with a URL is a subscription; its placeholders are kept apart (#44). Main thread.
namespace Crown::Servers::ServerCatalog {

    struct Snapshot {
        QList<GroupEntry> groups;
        QList<ServerEntry> servers;
        // A subscription's «заглушки» (#44, Subscriptions::IsPlaceholderProfile): in no section and never chosen, but a
        // name one shares is not a name of a country alone (ServerChoice).
        QList<ServerEntry> placeholders;
        ServerSections sections;

        QString groupName(int groupId) const;
    };

    Snapshot Load();

    // One profile as the list shows it, for a result that comes in between two loads; false when the list leaves it out.
    bool Entry(int profileId, ServerEntry *entry);

    // «Сервер без имени»: the list never shows an address in place of a name.
    QString UnnamedServer();

}
