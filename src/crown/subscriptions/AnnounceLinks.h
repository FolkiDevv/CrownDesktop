#pragma once

#include <QList>
#include <QString>

// The links in a provider's announcement (#44, «Объявление целиком»), ported from Crown for Android's NoticeViews.kt
// (`linkified`, `trimLink`, `linkUrl`): http(s)://, tg://, t.me/ and www. become links, without the punctuation after
// them. The announcement is untrusted text: Html() escapes all of it, and a link is opened only through
// ProviderLinks::Safe (web pages with a host and no user info, Telegram). Qt Core only.
namespace Crown::Subscriptions::AnnounceLinks {

    struct Link {
        // Where the link stands in the text and how long it is there.
        qsizetype start = 0;
        qsizetype length = 0;
        // What it opens: as written with its scheme, else as an https page (www., t.me/).
        QString url;
    };

    // The provider's text without what would make it read as something else or break the layout: bidi embeddings,
    // overrides and isolates, and control characters other than line breaks and tabs. Ends trimmed.
    QString Clean(const QString &text);

    // One cleaned line of text for a short notice of Crown's own, such as an update error that quotes the provider.
    QString OneLine(const QString &text, qsizetype maxChars = 200);

    // The links of text in order.
    QList<Link> Find(const QString &text);

    // A found link without the punctuation after it: a closing bracket stays when the link opened it
    // (…/Proxy_(computing)), and goes when it closes the sentence's own bracket ((see https://…)).
    QString TrimLink(const QString &found);

    // The address a found link opens.
    QString LinkUrl(const QString &link);

    // text as rich text for a QLabel: every character escaped, line breaks kept, the links as <a href> in linkColor
    // (#rrggbb), underlined.
    QString Html(const QString &text, const QString &linkColor);

}
