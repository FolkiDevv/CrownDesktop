// The subscription messages (FolkiDevv/CrownDesktop#44), the cases of Crown for Android's SubscriptionNoticesTest.kt:
// the thresholds, the order of importance, the placeholders, «Позже» and ✕, and the links of an announcement.

#include <limits>

#include <QtTest>

#include "src/crown/subscriptions/AnnounceLinks.h"
#include "src/crown/subscriptions/ProviderLinks.h"
#include "src/crown/subscriptions/SubscriptionNotices.h"

using namespace Crown::Subscriptions;
using Notices::Level;
using Notices::Reason;

namespace {

    // 2027-01-15 08:00 UTC
    constexpr qint64 kNow = 1'800'000'000;
    constexpr qint64 kDay = 86'400;
    constexpr qint64 kGb = qint64(1) << 30;

    struct FactsOf {
        int gid = 1;
        qint64 expire = 0;
        bool hasQuota = false;
        qint64 total = 0;
        qint64 used = 0;
        QString announce;
        int usable = 5;
        QStringList placeholders;
        bool deviceLimit = false;
        bool noServers = false;
    };

    Notices::Facts facts(const FactsOf &f) {
        Notices::Facts out;
        out.groupId = f.gid;
        out.name = QStringLiteral("MyVPN");
        out.expire = f.expire;
        out.hasQuota = f.hasQuota;
        out.total = f.total;
        out.used = f.used;
        out.announce = f.announce;
        out.webUrl = QStringLiteral("https://my.example");
        out.usable = f.usable;
        out.placeholders = f.placeholders;
        out.deviceLimit = f.deviceLimit;
        out.noServers = f.noServers;
        return out;
    }

    QList<Notices::Notice> of(const FactsOf &f) {
        return Notices::Of(facts(f), kNow, QTimeZone::utc());
    }

    QList<Reason> reasons(const QList<Notices::Notice> &notices) {
        QList<Reason> out;
        for (const auto &notice : notices) out << notice.reason;
        return out;
    }

    // Which notice Pick gave: its group and token, or "none".
    QString picked(const std::optional<Notices::Notice> &notice) {
        return notice ? QString::number(notice->groupId()) + QLatin1Char('/') + notice->token() : QStringLiteral("none");
    }

    QString id(const Notices::Notice &notice) {
        return picked(notice);
    }

}

class NoticesTest : public QObject {
    Q_OBJECT

private slots:
    void placeholders() {
        using Notices::IsPlaceholder;
        QVERIFY(IsPlaceholder(QStringLiteral("0.0.0.0"), 443, false));
        QVERIFY(IsPlaceholder(QStringLiteral("127.0.0.1"), 8080, false));
        QVERIFY(IsPlaceholder(QStringLiteral("127.5.6.7"), 8080, false));
        QVERIFY(IsPlaceholder(QStringLiteral("::1"), 443, false));
        QVERIFY(IsPlaceholder(QStringLiteral("::"), 443, false));
        QVERIFY(IsPlaceholder(QStringLiteral("[::]"), 443, false));
        QVERIFY(IsPlaceholder(QStringLiteral("0:0:0:0:0:0:0:1"), 443, false));
        QVERIFY(IsPlaceholder(QStringLiteral("LocalHost"), 443, false));
        QVERIFY(IsPlaceholder(QStringLiteral("app.localhost"), 443, false));
        QVERIFY(IsPlaceholder(QStringLiteral("example.com"), 1, false));
        QVERIFY(IsPlaceholder(QStringLiteral("example.com"), 0, false));
        QVERIFY(!IsPlaceholder(QStringLiteral("example.com"), 0, true));
        QVERIFY(!IsPlaceholder(QStringLiteral("example.com"), 443, false));
        QVERIFY(!IsPlaceholder(QStringLiteral("10.0.2.2"), 1080, false));
        QVERIFY(!IsPlaceholder(QStringLiteral("128.0.0.1"), 443, false));
        QVERIFY(!IsPlaceholder(QStringLiteral("2001:db8::1"), 443, false));
        QVERIFY(!IsPlaceholder(QStringLiteral("::2"), 443, false));
        QVERIFY(!IsPlaceholder(QStringLiteral("1.0.0.0"), 443, false));
        QVERIFY(!IsPlaceholder(QStringLiteral("256.0.0.1"), 443, false));
        QVERIFY(!IsPlaceholder(QString(), 0, false));
    }

    void nothingToSay() {
        QVERIFY(of({.expire = kNow + 30 * kDay, .hasQuota = true, .total = 100 * kGb, .used = kGb}).isEmpty());
        // Unlimited traffic is never low.
        QVERIFY(of({.hasQuota = true, .total = 0, .used = 500 * kGb}).isEmpty());
    }

    void trafficThresholds() {
        using Notices::Traffic;
        // Less than 10 % left…
        QCOMPARE(Notices::TrafficOf(true, 100 * kGb, 91 * kGb), Traffic::Low);
        QCOMPARE(Notices::TrafficOf(true, 100 * kGb, 90 * kGb), Traffic::Ok);
        // …or less than 1 GiB, whichever comes first.
        QCOMPARE(Notices::TrafficOf(true, 5 * kGb, 4 * kGb + 1), Traffic::Low);
        QCOMPARE(Notices::TrafficOf(true, 5 * kGb, 4 * kGb), Traffic::Ok);
        QCOMPARE(Notices::TrafficOf(true, 10 * kGb, 10 * kGb), Traffic::Exhausted);
        QCOMPARE(Notices::TrafficOf(true, 10 * kGb, 11 * kGb), Traffic::Exhausted);
        QCOMPARE(Notices::TrafficOf(false, 10 * kGb, 10 * kGb), Traffic::None);
        // A huge quota does not overflow the share.
        QCOMPARE(Notices::TrafficOf(true, std::numeric_limits<qint64>::max() / 2, 0), Traffic::Ok);
        // A used that overflowed below zero counts as nothing used, not as a wrapped remainder.
        QCOMPARE(Notices::TrafficOf(true, std::numeric_limits<qint64>::max(), std::numeric_limits<qint64>::min()), Traffic::Ok);
    }

    void expiryThresholds() {
        using Notices::Expiry;
        QCOMPARE(Notices::ExpiryOf(0, kNow), Expiry::None);
        QCOMPARE(Notices::ExpiryOf(kNow, kNow), Expiry::Expired);
        QCOMPARE(Notices::ExpiryOf(kNow + 3 * kDay, kNow), Expiry::Soon);
        QCOMPARE(Notices::ExpiryOf(kNow + 3 * kDay + 1, kNow), Expiry::Ok);
    }

    void redBeforeAmber() {
        const auto expired = of({.expire = kNow - kDay, .hasQuota = true, .total = 100 * kGb, .used = 99 * kGb});
        QCOMPARE(expired.size(), 1);
        QCOMPARE(expired[0].reason, Reason::Expired);
        QCOMPARE(expired[0].level, Level::Blocked);
        const auto exhausted = of({.expire = kNow + kDay, .hasQuota = true, .total = 10 * kGb, .used = 10 * kGb});
        QCOMPARE(reasons(exhausted), QList<Reason>{Reason::Exhausted});
        QCOMPARE(exhausted[0].level, Level::Blocked);
        // A device limit with old servers is amber, yet the end is red.
        QCOMPARE(reasons(of({.expire = kNow - 60, .deviceLimit = true})), QList<Reason>{Reason::Expired});
    }

    void placeholdersOnlyAreRedAndQuoted() {
        const auto notices = of({.usable = 0,
                                 .placeholders = {QStringLiteral("⛔ Подписка истекла"), QStringLiteral(" "), QStringLiteral("⛔ Подписка истекла"),
                                                  QStringLiteral("Продлите в боте")}});
        QCOMPARE(notices.size(), 1);
        QCOMPARE(notices[0].reason, Reason::Placeholders);
        QCOMPARE(notices[0].level, Level::Blocked);
        QCOMPARE(notices[0].message, QStringLiteral("⛔ Подписка истекла\nПродлите в боте"));
        // Beside real servers they say nothing.
        QVERIFY(of({.usable = 3, .placeholders = {QStringLiteral("ℹ️ Осталось 20 дней")}}).isEmpty());
        // The end quotes the placeholders that tell of it.
        QCOMPARE(of({.expire = kNow - kDay, .usable = 0, .placeholders = {QStringLiteral("Истекла")}})[0].message, QStringLiteral("Истекла"));
    }

    void placeholderQuoteIsBounded() {
        QStringList many;
        for (int i = 0; i < 5000; ++i) many << QStringLiteral("msg %1").arg(i % 2500);
        const auto notices = of({.usable = 0, .placeholders = many});
        QCOMPARE(notices[0].message.count(QLatin1Char('\n')) + 1, Notices::kMaxPlaceholderLines);
        QVERIFY(notices[0].message.startsWith(QStringLiteral("msg 0\nmsg 1\n")));
        const auto longName = of({.usable = 0, .placeholders = {QString(10000, QLatin1Char('x'))}});
        QCOMPARE(longName[0].message.size(), Notices::kMaxMessageChars);
    }

    void deviceLimitIsAmberWhileOldServersWork() {
        const auto amber = of({.deviceLimit = true});
        QCOMPARE(reasons(amber), QList<Reason>{Reason::DeviceLimit});
        QCOMPARE(amber[0].level, Level::Warning);
        const auto red = of({.usable = 0, .deviceLimit = true, .noServers = true});
        QCOMPARE(reasons(red), QList<Reason>{Reason::DeviceLimit});
        QCOMPARE(red[0].level, Level::Blocked);
        // Its announcement most likely explains it: quoted, no second card.
        const auto said = of({.announce = QStringLiteral("Лимит: 3 устройства"), .deviceLimit = true, .noServers = true});
        QCOMPARE(reasons(said), QList<Reason>{Reason::DeviceLimit});
        QCOMPARE(said[0].message, QStringLiteral("Лимит: 3 устройства"));
    }

    void refusalQuotesTheAnnouncementInsteadOfASecondCard() {
        const auto notices = of({.announce = QStringLiteral("Лимит устройств: 3"), .noServers = true});
        QCOMPARE(reasons(notices), QList<Reason>{Reason::Refused});
        QCOMPARE(notices[0].level, Level::Warning);
        QCOMPARE(notices[0].message, QStringLiteral("Лимит устройств: 3"));
        // Only an announcement, no servers ever: red.
        QCOMPARE(of({.announce = QStringLiteral("Оплатите"), .usable = 0, .noServers = true})[0].level, Level::Blocked);
        // An empty answer without an announcement says nothing.
        QVERIFY(of({.noServers = true}).isEmpty());
    }

    void expiringThresholds() {
        const auto three = of({.expire = kNow + 3 * kDay - 3600});
        QCOMPARE(reasons(three), QList<Reason>{Reason::Expiring});
        QCOMPARE(three[0].level, Level::Warning);
        QCOMPARE(three[0].daysLeft, 3);
        QCOMPARE(three[0].token(), QStringLiteral("expiring:3"));
        QCOMPARE(of({.expire = kNow + 2 * kDay})[0].token(), QStringLiteral("expiring:3"));
        QCOMPARE(of({.expire = kNow + 2 * kDay})[0].daysLeft, 2);
        QCOMPARE(of({.expire = kNow + kDay})[0].token(), QStringLiteral("expiring:1"));
        QCOMPARE(of({.expire = kNow + 3600})[0].token(), QStringLiteral("expiring:0"));
        // Calendar days in the zone: 08:00 + 10 h is still today in UTC, tomorrow in UTC+10 (18:00 + 10 h).
        QCOMPARE(Notices::CalendarDaysLeft(kNow + 10 * 3600, kNow, QTimeZone::utc()), 0);
        QCOMPARE(Notices::CalendarDaysLeft(kNow + 10 * 3600, kNow, QTimeZone(10 * 3600)), 1);
    }

    void lowTrafficAndAnnouncement() {
        const auto notices = of({.hasQuota = true, .total = 100 * kGb, .used = 95 * kGb, .announce = QStringLiteral("  Плановые работы \n")});
        QCOMPARE(reasons(notices), (QList<Reason>{Reason::LowTraffic, Reason::Announce}));
        QCOMPARE(notices[1].level, Level::News);
        QCOMPARE(notices[1].message, QStringLiteral("Плановые работы"));
        QVERIFY(notices[0].canPutOff());
        QVERIFY(notices[0].aboutTraffic());
    }

    void homePicksOneByImportance() {
        const auto news = of({.gid = 1, .announce = QStringLiteral("Новости")})[0];
        const auto amber = of({.gid = 2, .expire = kNow + kDay})[0];
        const auto red = of({.gid = 3, .expire = kNow - kDay})[0];
        const QHash<int, QString> none;
        QCOMPARE(picked(Notices::Pick({news, amber, red}, none, none)), id(red));
        QCOMPARE(picked(Notices::Pick({news, amber}, none, none)), id(amber));
        // «Позже» hides the amber one until its next threshold, ✕ the announcement until a new text.
        QCOMPARE(picked(Notices::Pick({news, amber}, {{2, amber.token()}}, none)), id(news));
        QCOMPARE(picked(Notices::Pick({news, amber}, {{2, amber.token()}}, {{1, news.token()}})), QStringLiteral("none"));
        const auto lastDay = of({.gid = 2, .expire = kNow + 3600})[0];
        QCOMPARE(picked(Notices::Pick({lastDay}, {{2, amber.token()}}, none)), id(lastDay));
        const auto newText = of({.gid = 1, .announce = QStringLiteral("Другие новости")})[0];
        QCOMPARE(picked(Notices::Pick({newText}, none, {{1, news.token()}})), id(newText));
        // A red one cannot be put off; another subscription's «Позже» hides nothing here.
        QCOMPARE(picked(Notices::Pick({red}, {{3, red.token()}}, none)), id(red));
        QCOMPARE(picked(Notices::Pick({amber}, {{5, amber.token()}}, none)), id(amber));
        // The user's order of the subscriptions breaks a tie.
        const auto otherAmber = of({.gid = 4, .hasQuota = true, .total = 100 * kGb, .used = 95 * kGb})[0];
        QCOMPARE(picked(Notices::Pick({otherAmber, amber}, none, none)), id(otherAmber));
    }

    void putOffWalksThroughTheThresholds() {
        // «Позже» three days ahead stays put off on the second day, comes back on the last one and on the day itself.
        const auto three = of({.gid = 2, .expire = kNow + 3 * kDay - 3600})[0];
        const QHash<int, QString> later{{2, three.token()}};
        QCOMPARE(picked(Notices::Pick({of({.gid = 2, .expire = kNow + 2 * kDay})[0]}, later, {})), QStringLiteral("none"));
        QVERIFY(Notices::Pick({of({.gid = 2, .expire = kNow + kDay})[0]}, later, {}).has_value());
        const auto lastDay = of({.gid = 2, .expire = kNow + kDay})[0];
        QCOMPARE(picked(Notices::Pick({of({.gid = 2, .expire = kNow + 3600})[0]}, {{2, lastDay.token()}}, {})), QStringLiteral("2/expiring:0"));
    }

    void hashIsStable() {
        QCOMPARE(Notices::Hash(QStringLiteral(" Новости ")), Notices::Hash(QStringLiteral("Новости")));
        QVERIFY(Notices::Hash(QStringLiteral("Новости")) != Notices::Hash(QStringLiteral("Новости!")));
        QCOMPARE(Notices::Hash(QString()), QString::number(1125899906842597ULL, 16));
    }

    void providerLinks() {
        using ProviderLinks::Safe;
        QCOMPARE(Safe(QStringLiteral(" https://my.example/cabinet "), false), QStringLiteral("https://my.example/cabinet"));
        QCOMPARE(Safe(QStringLiteral("javascript:alert(1)"), true), QString());
        QCOMPARE(Safe(QStringLiteral("file:///C:/Windows/System32/calc.exe"), true), QString());
        QCOMPARE(Safe(QStringLiteral("https://bank.example@evil.example/"), true), QString());
        QCOMPARE(Safe(QStringLiteral("tg://resolve?domain=support"), true), QStringLiteral("tg://resolve?domain=support"));
    }

    void linksKeepTheirOwnBrackets() {
        using AnnounceLinks::TrimLink;
        QCOMPARE(TrimLink(QStringLiteral("https://en.wikipedia.org/wiki/Proxy_(computing)")), QStringLiteral("https://en.wikipedia.org/wiki/Proxy_(computing)"));
        QCOMPARE(TrimLink(QStringLiteral("https://en.wikipedia.org/wiki/Proxy_(computing).")), QStringLiteral("https://en.wikipedia.org/wiki/Proxy_(computing)"));
        QCOMPARE(TrimLink(QStringLiteral("https://my.example/news).")), QStringLiteral("https://my.example/news"));
        QCOMPARE(TrimLink(QStringLiteral("https://my.example/a],")), QStringLiteral("https://my.example/a"));
        QCOMPARE(TrimLink(QStringLiteral("t.me/support!")), QStringLiteral("t.me/support"));
        QCOMPARE(TrimLink(QStringLiteral("https://[::1]/a.")), QStringLiteral("https://[::1]/a"));
        QElapsedTimer timer;
        timer.start();
        QCOMPARE(TrimLink(QStringLiteral("https://a.example/") + QString(200'000, QLatin1Char(')'))), QStringLiteral("https://a.example/"));
        QVERIFY(timer.elapsed() < 1000);
    }

    void linksInAnnouncement() {
        const QString text = QStringLiteral("Оплата: https://my.example/pay. Бот: t.me/myvpn_bot, сайт www.myvpn.example (зеркало), tg://resolve?domain=x");
        const auto links = AnnounceLinks::Find(text);
        QStringList urls;
        for (const auto &link : links) urls << link.url;
        QCOMPARE(urls, (QStringList{QStringLiteral("https://my.example/pay"), QStringLiteral("https://t.me/myvpn_bot"),
                                    QStringLiteral("https://www.myvpn.example"), QStringLiteral("tg://resolve?domain=x")}));
        QCOMPARE(text.mid(links[0].start, links[0].length), QStringLiteral("https://my.example/pay"));
        // Other schemes are no links.
        QVERIFY(AnnounceLinks::Find(QStringLiteral("javascript:alert(1) file:///C:/x mailto:a@b.example")).isEmpty());
    }

    void announcementIsEscaped() {
        const QString html = AnnounceLinks::Html(QStringLiteral("<b>Скидка</b> & <img src=x onerror=alert(1)>\nhttps://my.example/?a=1&b=\"2\""), QStringLiteral("#123456"));
        QVERIFY(!html.contains(QStringLiteral("<b>")));
        QVERIFY(!html.contains(QStringLiteral("<img")));
        QVERIFY(html.contains(QStringLiteral("&lt;b&gt;Скидка&lt;/b&gt; &amp; &lt;img")));
        QVERIFY(html.contains(QStringLiteral("<br>")));
        // The quote ends the link: nothing gets out of the attribute.
        QVERIFY(html.contains(QStringLiteral("<a href=\"https://my.example/?a=1&amp;b=\" style=\"color:#123456\">https://my.example/?a=1&amp;b=</a>&quot;2&quot;")));
        // A long run wraps: a zero-width space in what shows, the address as it was.
        const QString key(40, QLatin1Char('k'));
        const QString wrapped = AnnounceLinks::Html(QStringLiteral("https://my.example/") + key, QStringLiteral("#123456"));
        QVERIFY(wrapped.contains(QStringLiteral("href=\"https://my.example/") + key + QLatin1Char('"')));
        QVERIFY(wrapped.contains(QChar(0x200B)));
        // A colour that is no colour is dropped.
        QVERIFY(!AnnounceLinks::Html(QStringLiteral("www.a.example"), QStringLiteral("red\" onclick=\"x")).contains(QStringLiteral("onclick")));
    }

    void announcementIsCleaned() {
        const QString spoofed = QStringLiteral("Оплата \u202Egnp.exe\u202C\r\nВторая\u0007 строка\t!");
        QCOMPARE(AnnounceLinks::Clean(spoofed), QStringLiteral("Оплата gnp.exe\nВторая строка\t!"));
        QCOMPARE(AnnounceLinks::Clean(QStringLiteral("\u200F1\u200E2\u061C3")), QStringLiteral("123"));
        // An update error quoting the provider: its first line, cleaned and cut.
        QCOMPARE(AnnounceLinks::OneLine(QStringLiteral("Announcement from X: \u202Eабв\nвторая"), 200), QStringLiteral("Announcement from X: абв"));
        QCOMPARE(AnnounceLinks::OneLine(QString(500, QLatin1Char('a')), 10), QString(9, QLatin1Char('a')) + QChar(0x2026));
    }
};

QTEST_GUILESS_MAIN(NoticesTest)

#include "NoticesTest.moc"
