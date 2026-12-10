#pragma once

#include <QString>
#include <QStringList>

// The pure rules of the universal add (FolkiDevv/Crown ImportText.kt): what a pasted, scanned or opened text is, and
// keys to tell whether it is in the app already. Qt Core only.
namespace Crown::Import::Text {

    // What a text asks for; the simple interface never asks the user to pick a protocol or an import kind.
    enum class Kind {
        // Nothing but whitespace.
        Empty,
        // One http(s) URL: a subscription (the classic "URL detected" choice is not offered).
        SubscriptionUrl,
        // throne://addsub/… or clash://install-config?url=… on one line: a subscription named by the link.
        SubscribeLink,
        // throne://route… or throne://remoteroute…: a routing profile, which the classic interface imports.
        RouteLink,
        // Anything else: share links, sing-box, Clash and WireGuard documents, or text that is none of these.
        Content,
    };

    // `text` after Links::ToThrone.
    Kind KindOf(const QString &text);

    // An http(s) URL with a host and no whitespace.
    bool IsHttpUrl(const QString &text);

    // The host of an URL, without user info and port: what a confirmation shows.
    QString HostOf(const QString &url);

    // Several payloads at once (the QR codes of a screen) as the texts to import one by one: share links on a line each go
    // together (a list of links is one document), subscriptions, routing links and documents of their own (a WireGuard
    // INI, a JSON config) stay apart: joined, a document would swallow what follows it.
    QStringList ImportUnits(const QStringList &payloads);

    // A link in a form where two spellings of the same subscription compare equal: no fragment, scheme and host in lower
    // case, no default http(s) port, no trailing slash of the path, query parameters in a fixed order. User info, path
    // and parameter values keep their case (they hold UUIDs, passwords and subscription tokens).
    QString Normalize(const QString &link);

    // A stable key of a text, to remember an offer the user turned down without keeping the text: the SHA-256 (hex) of
    // its non-empty lines, each normalized.
    QString Fingerprint(const QString &text);

    // The SHA-256 (hex) of the exact text.
    QString Digest(const QString &text);

}
