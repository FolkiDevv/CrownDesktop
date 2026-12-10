package regime

import "testing"

// Ports T/regime/ProbeGateTest.kt of FolkiDevv/Crown.

func modePtr(m Mode) *Mode { return &m }

func netPtr[N any](n N) *N { return &n }

var (
	auto      = modePtr(ModeAuto)
	smart     = modePtr(ModeSmart)
	whitelist = modePtr(ModeWhitelist)
)

const (
	wifi   = "wifi"
	mobile = "mobile"
)

func assertVerdict[N comparable](t *testing.T, want Verdict, gate *Gate[N], ticket Ticket[N], network *N, mode *Mode, revision int64) {
	t.Helper()
	if got := gate.Verdict(ticket, network, mode, revision); got != want {
		t.Errorf("Verdict(%+v, %v, %v, %d) = %s, want %s", ticket, network, mode, revision, got, want)
	}
}

func TestLatestCheckInItsNetworkIsAccepted(t *testing.T) {
	var gate Gate[string]
	ticket := gate.Begin(mobile, 3, auto)
	assertVerdict(t, Accepted, &gate, ticket, netPtr(mobile), auto, 3)
}

// traffic-modes «Смена сети во время проверки».
func TestWifiResultAfterSwitchToMobileIsDiscarded(t *testing.T) {
	var gate Gate[string]
	wifiCheck := gate.Begin(wifi, 0, auto)
	mobileCheck := gate.Begin(mobile, 0, auto)
	// The mobile check finds whitelists first, then the Wi-Fi check ends with "normal".
	assertVerdict(t, Accepted, &gate, mobileCheck, netPtr(mobile), auto, 0)
	assertVerdict(t, Superseded, &gate, wifiCheck, netPtr(mobile), auto, 0)
}

func TestResultOfANetworkThatIsGoneIsDiscarded(t *testing.T) {
	var gate Gate[string]
	ticket := gate.Begin(wifi, 0, auto)
	// The network changed and no new check began yet (or the new network is not known yet).
	assertVerdict(t, OtherNetwork, &gate, ticket, netPtr(mobile), auto, 0)
	assertVerdict(t, OtherNetwork, &gate, ticket, nil, auto, 0)
}

// traffic-modes «Две проверки в одной сети»: the timer check is superseded by a later one in the same network.
func TestOverlappingChecksInOneNetworkOnlyTheLatestCounts(t *testing.T) {
	var gate Gate[string]
	timer := gate.Begin(mobile, 5, auto)
	repair := gate.Begin(mobile, 5, auto)
	assertVerdict(t, Accepted, &gate, repair, netPtr(mobile), auto, 5)
	assertVerdict(t, Superseded, &gate, timer, netPtr(mobile), auto, 5)
	// Also when the older one ends last.
	assertVerdict(t, Superseded, &gate, timer, netPtr(mobile), auto, 5)
}

// traffic-modes «Ручная смена режима во время проверки».
func TestManualModeChangeDiscardsTheResult(t *testing.T) {
	var gate Gate[string]
	ticket := gate.Begin(mobile, 1, auto)
	// The user picked «Белые списки»: the mode is not «Авто» and the revision moved on.
	assertVerdict(t, ModeChanged, &gate, ticket, netPtr(mobile), whitelist, 2)
	// Only the revision moved (picked another mode and «Авто» again before the check ended).
	assertVerdict(t, ModeChanged, &gate, ticket, netPtr(mobile), auto, 2)
	// Only the mode differs (a stored mode the revision did not count).
	assertVerdict(t, ModeChanged, &gate, ticket, netPtr(mobile), smart, 1)
	// No mode chosen at all.
	assertVerdict(t, ModeChanged, &gate, ticket, netPtr(mobile), nil, 1)
}

// traffic-modes «Подсказка вне зоны белых списков»: a check made for a configuration for whitelists counts in the
// mode it started in, and not once the user picked another one.
func TestCheckOutsideAutoCountsInItsOwnMode(t *testing.T) {
	var gate Gate[string]
	ticket := gate.Begin(wifi, 4, whitelist)
	assertVerdict(t, Accepted, &gate, ticket, netPtr(wifi), whitelist, 4)
	assertVerdict(t, ModeChanged, &gate, ticket, netPtr(wifi), auto, 5)
	assertVerdict(t, ModeChanged, &gate, ticket, netPtr(wifi), smart, 4)
	// A server for whitelists with no mode chosen yet.
	unset := gate.Begin(wifi, 0, nil)
	assertVerdict(t, Accepted, &gate, unset, netPtr(wifi), nil, 0)
	assertVerdict(t, ModeChanged, &gate, unset, netPtr(wifi), auto, 0)
}

func TestInvalidateMakesEveryTicketStale(t *testing.T) {
	var gate Gate[string]
	ticket := gate.Begin(wifi, 0, auto)
	if !gate.IsLatest(ticket) {
		t.Fatal("a fresh ticket is not the latest")
	}
	gate.Invalidate()
	if gate.IsLatest(ticket) {
		t.Error("an invalidated ticket is the latest")
	}
	assertVerdict(t, Superseded, &gate, ticket, netPtr(wifi), auto, 0)
	// A new check after it is accepted again.
	next := gate.Begin(wifi, 0, auto)
	assertVerdict(t, Accepted, &gate, next, netPtr(wifi), auto, 0)
}

func TestSupersededWinsOverTheOtherReasons(t *testing.T) {
	var gate Gate[string]
	old := gate.Begin(wifi, 0, auto)
	gate.Begin(mobile, 1, auto)
	assertVerdict(t, Superseded, &gate, old, netPtr(mobile), smart, 1)
}

func TestReturningToTheSameNetworkStillNeedsTheLatestCheck(t *testing.T) {
	var gate Gate[int64]
	first := gate.Begin(1, 0, auto)
	gate.Begin(2, 0, auto)
	back := gate.Begin(1, 0, auto)
	assertVerdict(t, Superseded, &gate, first, netPtr[int64](1), auto, 0)
	assertVerdict(t, Accepted, &gate, back, netPtr[int64](1), auto, 0)
}

// The mode is compared by value, and the ticket keeps the mode at the start even when the caller's variable changes.
func TestTheModeIsComparedByValue(t *testing.T) {
	var gate Gate[string]
	ticket := gate.Begin(wifi, 0, modePtr(ModeAuto))
	assertVerdict(t, Accepted, &gate, ticket, netPtr(wifi), modePtr(ModeAuto), 0)

	stored := ModeAuto
	ticket = gate.Begin(wifi, 0, &stored)
	stored = ModeSmart
	assertVerdict(t, ModeChanged, &gate, ticket, netPtr(wifi), &stored, 0)
}

func TestATicketTheGateDidNotHandOutIsNeverLatest(t *testing.T) {
	var gate Gate[string]
	if gate.IsLatest(Ticket[string]{}) {
		t.Error("the zero ticket is the latest on a fresh gate")
	}
	assertVerdict(t, Superseded, &gate, Ticket[string]{}, netPtr(""), nil, 0)
}
