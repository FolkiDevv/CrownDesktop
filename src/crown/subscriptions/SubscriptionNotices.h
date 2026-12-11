#pragma once

#include <optional>

#include <QHash>
#include <QList>
#include <QString>
#include <QStringList>
#include <QTimeZone>

// The subscription messages of the simple interface (#44, the spec's «Сообщения подписки»), ported from Crown for
// Android's SubscriptionNotices.kt, SubscriptionHealth.kt and Placeholders.kt: which message a subscription gets, how
// they rank on «Главная», what «Позже» and ✕ hide. Qt Core only, no database: NoticeBoard reads the facts, the widgets
// show the result. Unit tests: src/crown/subscriptions/tests/NoticesTest.cpp.
namespace Crown::Subscriptions::Notices {

    // From this many days before the end the subscription warns.
    inline constexpr int kExpiryWarningDays = 3;
    // Little traffic: less than this share of the quota, in per cent…
    inline constexpr int kLowTrafficPercent = 10;
    // …or less than this, whichever comes first.
    inline constexpr qint64 kLowTrafficBytes = qint64(1) << 30;
    // The provider's text kept for a message, in characters: enough for any real announcement, short enough to lay out.
    inline constexpr qsizetype kMaxMessageChars = 4000;
    // Placeholder names quoted at most: the rest of a long list says nothing new.
    inline constexpr qsizetype kMaxPlaceholderLines = 20;

    enum class Expiry { None, Ok, Soon, Expired };
    enum class Traffic { None, Unlimited, Ok, Low, Exhausted };

    // expire in epoch seconds, 0 = not reported.
    Expiry ExpiryOf(qint64 expire, qint64 now);
    // hasQuota: the provider reported traffic at all; a total of 0 with it is unlimited.
    // What is left of a quota; a negative used (a provider's overflow) counts as nothing used.
    qint64 RemainingOf(qint64 total, qint64 used);
    Traffic TrafficOf(bool hasQuota, qint64 total, qint64 used);
    // Calendar days in `zone` from today to the day of `expire` (the date the texts name): 0 for an end later today or
    // one that is over, 1 for tomorrow.
    int CalendarDaysLeft(qint64 expire, qint64 now, const QTimeZone &zone);

    // A «заглушка»: an entry a panel sends instead of a server to say something in its name («Подписка истекла»). Its
    // address goes nowhere: unspecified or loopback (0.0.0.0, ::, 127.x, ::1, localhost), or the port 0 or 1 unless the
    // type may leave the port empty (portOptional). An entry without a host is none.
    bool IsPlaceholder(const QString &host, int port, bool portOptional);

    // One subscription as its messages need it.
    struct Facts {
        int groupId = -1;
        QString name;
        // Epoch seconds, 0 = not reported.
        qint64 expire = 0;
        bool hasQuota = false;
        qint64 total = 0;
        qint64 used = 0;
        QString announce;
        // Pages the buttons may open (ProviderLinks::Safe already applied), empty when none.
        QString webUrl;
        QString supportUrl;
        // Its servers that are no placeholders.
        int usable = 0;
        // The placeholders' names, in the subscription's order.
        QStringList placeholders;
        // The last fetch carried the panel's device limit header (SubUserInfo::device_limit).
        bool deviceLimit = false;
        // The last fetch brought no server, the old ones stayed (SubUserInfo::no_servers).
        bool noServers = false;
    };

    // How a message stands out: red (the VPN cannot work through the subscription), amber (it still works, the user has
    // something to do), the provider's announcement.
    enum class Level { Blocked, Warning, News };

    enum class Reason {
        Expired,      // the end has passed
        Exhausted,    // no traffic left
        DeviceLimit,  // the panel's device limit
        Refused,      // the panel sent an announcement instead of servers
        Placeholders, // nothing but placeholders came
        Expiring,     // the end is at most kExpiryWarningDays away
        LowTraffic,   // little traffic left
        Announce,     // the provider's announcement
    };

    struct Notice {
        Facts facts;
        Reason reason = Reason::Announce;
        Level level = Level::News;
        // The provider's own words: the placeholders' names or the announcement; empty when none.
        QString message;
        // Expiring: calendar days to the end, 0 = today.
        int daysLeft = 0;

        int groupId() const { return facts.groupId; }
        // The state «Позже» and ✕ hide: Expiring per threshold (3 days, the last day, the day itself), an announcement
        // or a placeholder message per text, the rest per reason.
        QString token() const;
        // «Позже» is offered: the subscription still works, the end or the traffic comes near.
        bool canPutOff() const { return reason == Reason::Expiring || reason == Reason::LowTraffic; }
        // The provider's page renews or tops up rather than opens the account.
        bool renews() const;
        // The button to the provider's page says «Пополнить», not «Продлить».
        bool aboutTraffic() const { return reason == Reason::Exhausted || reason == Reason::LowTraffic; }
    };

    // The messages of one subscription: at most one red or amber, the most important first, then the announcement
    // unless that one quotes it already.
    QList<Notice> Of(const Facts &facts, qint64 now, const QTimeZone &zone = QTimeZone::systemTimeZone());

    // The red message of a subscription, if it has one: «Серверы» hides its countries for it.
    std::optional<Notice> BlockedOf(const Facts &facts, qint64 now, const QTimeZone &zone = QTimeZone::systemTimeZone());

    // The one message «Главная» shows: a red one first, then an amber one not put off (later: group id → the token
    // «Позже» hid), then an announcement not closed (hidden: group id → the token ✕ hid). notices in the user's order of
    // the subscriptions.
    std::optional<Notice> Pick(const QList<Notice> &notices, const QHash<int, QString> &later, const QHash<int, QString> &hidden);

    // A short stable hash of a trimmed text, as Crown for Android's (the tokens of ✕ and «Позже» compare it).
    QString Hash(const QString &text);

}
