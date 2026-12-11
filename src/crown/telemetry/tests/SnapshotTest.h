#pragma once

#include <QObject>

// The slots of tests/SnapshotTest.cpp, apart so moc never reads its raw string literals.
class SnapshotTest : public QObject {
    Q_OBJECT

private slots:
    void everyThroneKeyHasALabel();
    void noLabelOnAKeyThatDoesNotExist();
    void everyRuleIsComplete();
    void secretsAreNeverSent();
    void anUnknownKeyHasNoRule();
    void theRemoteListIsClosedAndHoldsNothingForbidden();
    void theWebDavPasswordIsOnlySet();
    void aCommaInsideAUrlNeverCutsIt();
    void anAddressKeyWithAnyAtOrAnOddHostIsOnlySet();
    void dnsListsSplitLikeTheCore();
    void aLongDefaultGoesWhole();
    void textWithColonsIsNotAHost();
    void longSentTextIsOnlySetAndRouteActionsAreKnown();
    void groupOptionsKeepOnlySwitchesAndNormalizedValues();
    void anUnsetSecretSaysSo();
    void aCustomDnsGivesOnlySchemeAndHost();
    void aDefaultOrBuiltInAddressGoesAsItIs();
    void theUsersOwnJsonGivesOnlyItsTopLevelKeys();
    void brokenOwnJsonIsOnlySet();
    void theWarpAccountAndOtherSecretsAreOnlySet();
    void aForeignServerAndRouteAreNotThere();
    void theSubIsTheHashOfTheShortUuid();
    void theRouteGivesOnlyCountsAndBuiltInRuleSets();
    void anOwnServerIsNamed();
    void aHugeSnapshotStaysUnderTheEventLimit();
    void aHugeOwnJsonIsBounded();
    void unlabelledKeysAreOnlyCounted();
    void theHashFollowsTheContentNotTheOrder();
    void effectiveValuesAndUi();
    void theFirstSnapshotIsQueued();
    void anUnchangedSnapshotWaitsADay();
    void aChangeIsQueuedAtOnce();
    void aClockGoneBackQueuesAgain();
    void nothingIsRememberedWhileOffOrFailed();
    void dueRules();
    void theStateFileRoundTrips();
};
