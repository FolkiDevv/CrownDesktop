// The own servers CrownPrepareStart names for the connection events (FolkiDevv/CrownDesktop#139): a server goes by its
// name only when its subscription is an own one, and the core is asked about each subscription once.

#include <QtTest>

#include "src/crown/telemetry/StartServers.h"

using namespace Crown::Telemetry::StartServers;

namespace {
    const QString kOwnUrl = QStringLiteral("https://sub.crown.test/api/sub/OwnShortUuid42");
    const QString kOtherOwnUrl = QStringLiteral("https://sub.crown.test/api/sub/AnotherShortUuid7");
    const QString kForeignUrl = QStringLiteral("https://foreign.example/sub/Foreign1");
} // namespace

class StartServersTest : public QObject {
    Q_OBJECT

private slots:
    void eachSubscriptionIsAskedOnce() {
        const QList<Outbound> outbounds{
            {QStringLiteral("proxy"), kOwnUrl, QStringLiteral("NL")},
            {QStringLiteral("pool-0"), kForeignUrl, QStringLiteral("Foreign")},
            {QStringLiteral("pool-1"), kOwnUrl, QStringLiteral("DE")},
            {QStringLiteral("pool-2"), QString(), QStringLiteral("By hand")},
            {QStringLiteral("pool-3"), kOtherOwnUrl, QStringLiteral("FI")},
        };
        QCOMPARE(SubscriptionUrls(outbounds), (QStringList{kOwnUrl, kForeignUrl, kOtherOwnUrl}));
    }

    void onlyTheServersOfOwnSubscriptionsAreNamed() {
        const QList<Outbound> outbounds{
            {QStringLiteral("proxy"), kOwnUrl, QStringLiteral("🇳🇱 Amsterdam")},
            {QStringLiteral("pool-0"), kForeignUrl, QStringLiteral("Foreign NL")},
            {QStringLiteral("pool-1"), kOwnUrl, QStringLiteral("🇩🇪 Frankfurt")},
            {QStringLiteral("pool-2"), QString(), QStringLiteral("Added by hand")},
            {QStringLiteral("pool-3"), kOtherOwnUrl, QStringLiteral("🇫🇮 Helsinki")},
        };
        const QHash<QString, bool> own{{kOwnUrl, true}, {kForeignUrl, false}, {kOtherOwnUrl, true}};
        QCOMPARE(Own(outbounds, own), (QList<OwnServer>{
                                          {QStringLiteral("proxy"), QStringLiteral("🇳🇱 Amsterdam")},
                                          {QStringLiteral("pool-1"), QStringLiteral("🇩🇪 Frankfurt")},
                                          {QStringLiteral("pool-3"), QStringLiteral("🇫🇮 Helsinki")},
                                      }));
    }

    void aSubscriptionTheCoreDidNotAnswerForIsForeign() {
        const QList<Outbound> outbounds{{QStringLiteral("proxy"), kOwnUrl, QStringLiteral("NL")}};
        QVERIFY(Own(outbounds, {}).isEmpty());
    }

    void aServerAddedByHandIsForeignWhateverTheAnswers() {
        // An empty URL never counts, even if an answer for it slipped in.
        const QList<Outbound> outbounds{{QStringLiteral("proxy"), QString(), QStringLiteral("By hand")}};
        QVERIFY(Own(outbounds, {{QString(), true}}).isEmpty());
        QVERIFY(SubscriptionUrls(outbounds).isEmpty());
    }

    void anOutboundWithoutATagOrWithATagTwiceGoesOnce() {
        const QList<Outbound> outbounds{
            {QString(), kOwnUrl, QStringLiteral("No tag")},
            {QStringLiteral("proxy"), kOwnUrl, QStringLiteral("First")},
            {QStringLiteral("proxy"), kOwnUrl, QStringLiteral("Second")},
        };
        QCOMPARE(Own(outbounds, {{kOwnUrl, true}}), (QList<OwnServer>{{QStringLiteral("proxy"), QStringLiteral("First")}}));
    }

    void anOwnServerWithoutANameStaysOwn() {
        const QList<Outbound> outbounds{{QStringLiteral("pool-0"), kOwnUrl, QString()}};
        QCOMPARE(Own(outbounds, {{kOwnUrl, true}}), (QList<OwnServer>{{QStringLiteral("pool-0"), QString()}}));
    }

    void noServersNoQuestions() {
        QVERIFY(SubscriptionUrls({}).isEmpty());
        QVERIFY(Own({}, {{kOwnUrl, true}}).isEmpty());
    }
};

QTEST_GUILESS_MAIN(StartServersTest)

#include "StartServersTest.moc"
