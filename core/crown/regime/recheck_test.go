package regime

import "testing"

// Ports T/regime/NetworkRecheckTest.kt of FolkiDevv/Crown.

func TestRetriesGrowAndStopAfterFour(t *testing.T) {
	if MaxRetries != 4 {
		t.Errorf("MaxRetries = %d, want 4", MaxRetries)
	}
	for retry, want := range map[int]int64{1: 5_000, 2: 15_000, 3: 30_000, 4: 60_000} {
		if got, ok := RetryDelayMs(retry); !ok || got != want {
			t.Errorf("RetryDelayMs(%d) = %d, %v, want %d", retry, got, ok, want)
		}
	}
	for _, retry := range []int{5, 0, -1} {
		if got, ok := RetryDelayMs(retry); ok {
			t.Errorf("RetryDelayMs(%d) = %d, want none", retry, got)
		}
	}
}

var (
	unvalidated = Capabilities{}
	validated   = Capabilities{Validated: true}
	portal      = Capabilities{CaptivePortal: true}
)

func assertTrigger(t *testing.T, want Trigger, before *Capabilities, after Capabilities) {
	t.Helper()
	if got := RecheckTrigger(before, after); got != want {
		t.Errorf("RecheckTrigger(%v, %+v) = %q, want %q", deref(before), after, got, want)
	}
}

func TestFirstReportIsNoTrigger(t *testing.T) {
	assertTrigger(t, "", nil, validated)
	assertTrigger(t, "", nil, unvalidated)
}

func TestBecomingValidatedTriggers(t *testing.T) {
	assertTrigger(t, TriggerValidated, &unvalidated, validated)
}

func TestLeavingPortalTriggersEvenWhenValidatedAtOnce(t *testing.T) {
	assertTrigger(t, TriggerPortalLeft, &portal, unvalidated)
	assertTrigger(t, TriggerPortalLeft, &portal, validated)
}

func TestOtherChangesDoNotTrigger(t *testing.T) {
	assertTrigger(t, "", &validated, validated)
	assertTrigger(t, "", &unvalidated, unvalidated)
	assertTrigger(t, "", &validated, unvalidated)
	assertTrigger(t, "", &unvalidated, portal)
}

func ms(v int64) *int64 { return &v }

func assertStarts(t *testing.T, want bool, trigger Trigger, running, awaiting bool, since *int64) {
	t.Helper()
	if got := TriggerStartsCheck(trigger, running, awaiting, since); got != want {
		t.Errorf("TriggerStartsCheck(%q, running %v, awaiting %v, since %v) = %v, want %v", trigger, running, awaiting, deref(since), got, want)
	}
}

// An ordinary network: VALIDATED comes while its own check runs, or after it found a verdict.
func TestValidatedDoesNotDoubleTheCheckOfAWorkingNetwork(t *testing.T) {
	assertStarts(t, false, TriggerValidated, true, false, nil)
	assertStarts(t, false, TriggerValidated, false, false, nil)
	assertStarts(t, false, TriggerValidated, true, true, nil)
}

func TestValidatedChecksANetworkWithoutVerdict(t *testing.T) {
	assertStarts(t, true, TriggerValidated, false, true, nil)
}

func TestLeavingPortalAlwaysChecks(t *testing.T) {
	assertStarts(t, true, TriggerPortalLeft, true, false, nil)
	assertStarts(t, true, TriggerPortalLeft, false, false, nil)
}

// A network that flips the signals gets at most one check on them a minute.
func TestSignalsWaitAfterTheLastCheckTheyStarted(t *testing.T) {
	soon := ms(TriggerMinIntervalMs - 1)
	assertStarts(t, false, TriggerPortalLeft, false, true, soon)
	assertStarts(t, false, TriggerValidated, false, true, soon)
	later := ms(TriggerMinIntervalMs)
	assertStarts(t, true, TriggerPortalLeft, false, false, later)
	assertStarts(t, true, TriggerValidated, false, true, later)
}
