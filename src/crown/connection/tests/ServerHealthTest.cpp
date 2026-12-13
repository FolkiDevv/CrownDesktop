// What «Сервер … перестал отвечать» rests on when «Авто» runs (FolkiDevv/CrownDesktop#192).

#include <QtTest>

#include "src/crown/connection/ServerHealth.h"

using Crown::ServerHealth::CheckedId;
using Crown::ServerHealth::Exhausted;
using Crown::ServerHealth::ExhaustedGate;
using Crown::ServerHealth::NotResponding;
using Crown::ServerHealth::SelectorState;

namespace {
    SelectorState crownTestState(int selectorId, int selectedId, qint64 exhaustedSinceMs, bool suspended = false) {
        SelectorState state;
        state.valid = true;
        state.selectorId = selectorId;
        state.selectedId = selectedId;
        state.exhaustedSinceMs = exhaustedSinceMs;
        state.suspended = suspended;
        return state;
    }
} // namespace

class ServerHealthTest : public QObject {
    Q_OBJECT

private slots:
    void exhaustedOnlyForTheRunningSelector() {
        QVERIFY(Exhausted(crownTestState(7, -1, 1000), 7));
        // Another selector's report (the core's copy for the whitelist rules, a stale one) says nothing of this one.
        QVERIFY(!Exhausted(crownTestState(8, -1, 1000), 7));
        QVERIFY(!Exhausted(crownTestState(7, 3, 0), 7));
        QVERIFY(!Exhausted(SelectorState{}, 7));
        QVERIFY(!Exhausted(crownTestState(-1, -1, 1000), -1));
    }

    // A suspended core (the local network is down) judges no server broken.
    void notExhaustedWhileSuspended() {
        QVERIFY(!Exhausted(crownTestState(7, -1, 1000, true), 7));
    }

    void plainProfileIsCheckedItself() {
        QCOMPARE(CheckedId(5, false, -1, SelectorState{}), 5);
        QCOMPARE(CheckedId(5, false, 9, crownTestState(5, 9, 0)), 5);
        QCOMPARE(CheckedId(-1, false, -1, SelectorState{}), -1);
    }

    // The engine does not URL-test a selector: its pick is checked instead.
    void selectorIsCheckedThroughItsPick() {
        QCOMPARE(CheckedId(7, true, 3, crownTestState(7, 4, 0)), 3);
        QCOMPARE(CheckedId(7, true, -1, crownTestState(7, 4, 0)), 4);
        QCOMPARE(CheckedId(7, true, -1, crownTestState(7, -1, 0)), -1);
        // Never the selector itself, nor the pick of another selector.
        QCOMPARE(CheckedId(7, true, -1, crownTestState(8, 4, 0)), -1);
        QCOMPARE(CheckedId(7, true, -1, SelectorState{}), -1);
    }

    void bannerAfterFailuresOrExhausted() {
        QVERIFY(!NotResponding(0, false, false));
        QVERIFY(!NotResponding(1, false, false));
        QVERIFY(NotResponding(2, false, false));
        QVERIFY(NotResponding(0, true, false));
        QVERIFY(NotResponding(1, true, false));
    }

    // The selector's report outlives the outage by its recheck rounds: a check of the pick that answers ends it.
    void answeredCheckEndsTheReport() {
        ExhaustedGate gate;
        QVERIFY(gate.report(true));
        gate.answered();
        QVERIFY(!gate.counts());
        // The selector still reports it until its next round.
        QVERIFY(!gate.report(true));
        // It recovered; a later outage counts again.
        QVERIFY(!gate.report(false));
        QVERIFY(gate.report(true));
    }

    // The server went down again within the same report of the selector: a failed check makes it count again.
    void failedCheckRearmsTheReport() {
        ExhaustedGate gate;
        QVERIFY(gate.report(true));
        gate.answered();
        QVERIFY(!gate.report(true));
        QVERIFY(gate.reported());
        gate.failed();
        QVERIFY(gate.counts());
        QVERIFY(gate.report(true));
    }

    // An answer outside an outage does not wave the next one through.
    void answerBeforeTheOutageDoesNotCount() {
        ExhaustedGate gate;
        gate.answered();
        QVERIFY(gate.report(true));
        gate.reset();
        QVERIFY(!gate.counts());
        QVERIFY(gate.report(true));
    }

    void hiddenBannerStaysHidden() {
        QVERIFY(!NotResponding(2, false, true));
        QVERIFY(!NotResponding(0, true, true));
    }
};

QTEST_GUILESS_MAIN(ServerHealthTest)
#include "ServerHealthTest.moc"
