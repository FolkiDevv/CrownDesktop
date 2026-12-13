// The onboarding's decisions at start (FolkiDevv/CrownDesktop#166): a new installation, an update from a version without
// «Маршрутизация», and the marks of the screens already passed.

#include <QtTest>

#include "src/crown/onboarding/Onboarding.h"

using namespace Crown::Onboarding;

namespace {

    const QJsonValue absent = QJsonValue(QJsonValue::Undefined);

}

class OnboardingTest : public QObject {
    Q_OBJECT

private slots:
    // A clean profile: no marks, no servers. Both marks are written false, nothing is shown yet.
    void newInstallation() {
        const auto start = AtStart(absent, absent, false);
        QVERIFY(!start.routingNews);
        QCOMPARE(start.writes.value(MethodDoneKey), QJsonValue(false));
        QCOMPARE(start.writes.value(RoutingDoneKey), QJsonValue(false));
        QVERIFY(MethodPending(start.writes.value(MethodDoneKey)));
    }

    // A profile of a version without the section: no marks, servers present. Only the routing screen, the method is not asked.
    void update() {
        const auto start = AtStart(absent, absent, true);
        QVERIFY(start.routingNews);
        QCOMPARE(start.writes.value(MethodDoneKey), QJsonValue(true));
        QCOMPARE(start.writes.value(RoutingDoneKey), QJsonValue(false));
        QVERIFY(!MethodPending(start.writes.value(MethodDoneKey)));
    }

    // A new installation that added servers is never taken for an update: its marks were written at its first start.
    void newInstallationWithServersLater() {
        const auto start = AtStart(QJsonValue(false), QJsonValue(false), true);
        QVERIFY(!start.routingNews);
        QVERIFY(start.writes.isEmpty());
        QVERIFY(MethodPending(QJsonValue(false)));
    }

    // Each screen once.
    void everythingPassed() {
        for (const bool servers : {false, true}) {
            const auto start = AtStart(QJsonValue(true), QJsonValue(true), servers);
            QVERIFY(!start.routingNews);
            QVERIFY(start.writes.isEmpty());
        }
        QVERIFY(!MethodPending(QJsonValue(true)));
    }

    // The update's screen was not closed (the app quit over it), or a new installation quit between the two screens.
    void routingScreenAgain() {
        const auto start = AtStart(QJsonValue(true), QJsonValue(false), true);
        QVERIFY(start.routingNews);
        QVERIFY(start.writes.isEmpty());
        // Without servers it waits for them.
        QVERIFY(!AtStart(QJsonValue(true), QJsonValue(false), false).routingNews);
    }

    // A restored backup of an old version brings no marks back: with servers it is an update again.
    void damagedMarksCountAsAbsent() {
        const auto start = AtStart(QJsonValue(QStringLiteral("yes")), QJsonValue(1), true);
        QVERIFY(start.routingNews);
        QCOMPARE(start.writes.value(MethodDoneKey), QJsonValue(true));
        QVERIFY(!MethodPending(QJsonValue(QStringLiteral("no"))));
        QVERIFY(!MethodPending(absent));
    }

    void routingPassedMethodAbsent() {
        const auto start = AtStart(absent, QJsonValue(true), true);
        QVERIFY(!start.routingNews);
        QVERIFY(start.writes.isEmpty());
    }
};

QTEST_GUILESS_MAIN(OnboardingTest)
#include "OnboardingTest.moc"
