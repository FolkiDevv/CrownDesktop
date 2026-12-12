#pragma once

#include <QByteArray>
#include <QSet>
#include <QString>

// What a text turns out to be before anything is added (FolkiDevv/Crown SimpleImport.plan): the universal add tells the
// formats apart with Throne's own parser (Subscription::ParseText), never one of its own.
namespace Crown::Import {

    struct Plan {
        enum class Kind {
            Empty,
            NotRecognized,
            // A subscription at url, with the group name its link suggests (may be empty).
            Subscription,
            // count servers in text, for «Мои серверы».
            Servers,
            // A routing profile link (text), which the classic interface imports.
            Route,
        };

        Kind kind = Kind::Empty;
        QString text;
        QString url;
        QString name;
        int count = 0;
        // Everything the plan would add is in the app already.
        bool added = false;
    };

    // Any thread: parses the text and reads the groups and profiles to fill Plan::added. crown:// lines are rewritten
    // first (Links::ToThrone).
    Plan MakePlan(const QString &text);

    // The first group that is no subscription and not archived, in tab order: where servers added by hand go. -1 if none.
    // Main thread.
    int MyServersGroup();

}
