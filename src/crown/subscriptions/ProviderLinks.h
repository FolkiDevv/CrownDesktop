#pragma once

#include <QString>

// The provider's pages a subscription names (Profile-Web-Page-Url, Support-Url) as the simple interface opens them
// (FolkiDevv/Crown ProviderLinks.kt): only web pages with a host and no user info, and Telegram for support. Anything else (file://,
// javascript:, another program's scheme) is no page, so a panel cannot make a button open what it likes. No Qt Widgets.
namespace Crown::Subscriptions::ProviderLinks {

    // `raw` trimmed when it may be opened, empty otherwise. allowTg: tg://… links pass too (support only).
    QString Safe(const QString &raw, bool allowTg);

}
