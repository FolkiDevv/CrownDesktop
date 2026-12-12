#pragma once

#include <optional>

#include <QString>

// Crown's own links (FolkiDevv/Crown CrownLinks.kt, CROWN.md «Ссылки crown://»): a crown:// link is rewritten into the
// throne:// link Throne's import already reads, so no import learns a new scheme. Qt Core only.
//
// - crown://addsub?url=<URL>&name=<name> (parameters in any order, percent-encoded or not): a subscription. Made for a
//   panel that inserts the subscription URL as it is (Remnawave {{SUBSCRIPTION_LINK}}): such a raw http(s) URL is taken
//   verbatim, with its own ?…&… and escapes, up to &name= or the end;
// - crown://addsub/<URL> and crown://addsub/<URL>#<name>: the same with the URL as the path, query included;
// - crown://install-config?url=…&name=…: the Clash spelling of the first form;
// - crown://addsub/<base64 of "URL#name">, crown://add/…, crown://route/…, crown://remoteroute/…: the throne:// links
//   of the same name.
//
// The subscription forms become throne://addsub/<base64 of "URL#name">, which MainWindow::handle_deeplink_impl reads.
namespace Crown::Import::Links {

    // `text` with its crown:// lines rewritten as above, each line on its own: in a pasted list every crown:// line is
    // rewritten and a raw subscription URL never runs into the next line. Text without such a line comes back unchanged.
    QString ToThrone(const QString &text);

    // A link opened from a browser or another program, rewritten by ToThrone; nullopt when it holds a line break. A link
    // is one line: several would reach the text import, which adds servers without the confirmation a link gets.
    std::optional<QString> ViewLink(const QString &link);

    struct Subscribe {
        QString url;
        // May be empty.
        QString name;
    };

    // The subscription a single-line throne://addsub/<base64>, clash://install-config?url=…&name=… or crown:// subscription
    // link names; nullopt for anything else. The URL may be empty or not http(s): the caller checks it.
    std::optional<Subscribe> SubscribeLink(const QString &link);

}
