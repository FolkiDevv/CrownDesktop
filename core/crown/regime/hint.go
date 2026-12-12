package regime

// Whether the running managed auto-selector hints that the network turned whitelists on, or off, without a network
// change (traffic-modes «Моменты проверки белых списков»), so the «Авто» watcher checks the network now instead of at
// the next timer (in Wi-Fi: instead of never). The core learns it first: in a mobile network none of its servers
// answers any more; in any network «Авто» fell back to its second tier, the servers for whitelists, or, with
// whitelists found there, went back to an ordinary server of its first tier by itself. Ports
// S/regime/SelectorHint.kt, except that the fall back hints in any network, not only in a mobile one: whitelists reach
// a Wi-Fi network too (a router or a phone that shares a mobile network).

const (
	// HintMinIntervalMs: one check on a hint at most this often after the last check of any reason.
	HintMinIntervalMs int64 = 60_000
	// HintMinIntervalAfterNormalMs: a hint at whitelists after a result of an ordinary network here may come this soon
	// instead, so whitelists that turn on right after a check do not wait out the minute while «Авто» already runs on
	// its servers for them.
	HintMinIntervalAfterNormalMs int64 = 15_000
	// HintMaxInRow is how many hint checks in one network may end with the same result in a row, so a dead server
	// cannot loop them. A move of «Авто» to the other tier starts the count again (HintTierChanged): ordinary servers
	// that keep failing and coming back get a check on each fall back, still no more often than the intervals above.
	HintMaxInRow = 3
)

// The client phases of SelectorStatus.Phase.
const (
	SelectorIdle = "idle"
	// SelectorMeasuring: candidates are URL-tested before the selector (re)starts.
	SelectorMeasuring = "measuring"
	// SelectorRunning: the core runs the selector (SelectorStatus.CorePhase tells how far it got).
	SelectorRunning = "running"
)

// SelectorStatus is what the hint reads of a running auto-selector, in place of AutoSelectorStatus of the Kotlin
// original. The fields the core reports carry the names of AutoSelectorStatus in QueryAutoSelectors
// (core/internal/rpc/autoselector.go); the «Авто» watcher maps the sing-box status onto it.
type SelectorStatus struct {
	// Phase is the client's: SelectorIdle, SelectorMeasuring or SelectorRunning.
	Phase string
	// Suspended: the core thinks the local network is down and froze the ranking.
	Suspended bool
	// CorePhase is the core's phase (AutoSelectorStatus.phase): starting | probing | ready | suspended.
	CorePhase       string
	RoundsCompleted int
	MembersProbed   int
	MembersAlive    int
	// Pinned is the member the user pinned by hand, "" when fully automatic.
	Pinned string
	// SelectedPriority is the selected member's tier (AutoSelectorMember.priority), -1 while none is selected.
	SelectedPriority int
	// SelectorTag is the selector's tag (AutoSelectorStatus.tag), "" = none.
	SelectorTag string
}

// HintReason is why a hint asks for a check; its value is the text for the log, "" = none.
type HintReason string

const (
	HintNoneAlive     HintReason = "no server of the auto-selector answers"
	HintWhitelistTier HintReason = "«Авто» chose a server for whitelists"
	HintOrdinaryTier  HintReason = "«Авто» returned to an ordinary server"
)

// HintInput is the state the watcher reads.
type HintInput struct {
	Status SelectorStatus
	// AutoTag and AutoWhitelistTag are the managed «Авто» and «Авто · белые списки» selectors, "" = none.
	AutoTag          string
	AutoWhitelistTag string
	// Mode is nil while the user never chose a mode.
	Mode       *Mode
	HasNetwork bool
	Cellular   bool
	ScreenOn   bool
	// WhitelistsDetected: the stored result says whitelists in this very network.
	WhitelistsDetected bool
	// CheckRunning: a check runs now; a hint must not cancel it.
	CheckRunning bool
	// NowMs and LastCheckMs are monotonic ms now and at the start of the last check of any reason, nil when none ran
	// in this session.
	NowMs       int64
	LastCheckMs *int64
	// HintsInRow is how many hint checks ran in this network since its stored result last changed.
	HintsInRow int
	// NormalDetected: the stored result says an ordinary network (no whitelists) in this very network.
	NormalDetected bool
	// ReturnedMs is the monotonic ms of the last HintReturned in this network, nil when none was seen in this session.
	ReturnedMs *int64
}

// HintSignal says what a running selector's state alone says, whichever selector it is: the watcher reads nothing
// else while this is "". HintDecide then keeps only the managed ones.
func HintSignal(status SelectorStatus) HintReason {
	if status.Phase != SelectorRunning {
		return ""
	}
	// Until a round ends the core has not heard from every server; a suspended core thinks the network is down.
	if status.Suspended || status.CorePhase == "starting" || status.RoundsCompleted <= 0 {
		return ""
	}
	if status.MembersProbed > 0 && status.MembersAlive == 0 {
		return HintNoneAlive
	}
	// A pin is the user's choice, not a fallback or a way back.
	if status.Pinned != "" {
		return ""
	}
	switch {
	case status.SelectedPriority >= 1:
		return HintWhitelistTier
	case status.SelectedPriority == 0:
		return HintOrdinaryTier
	default:
		return ""
	}
}

// TierSeen is a tier signal (HintWhitelistTier or HintOrdinaryTier) of a selector the watcher saw in a network.
type TierSeen[N comparable] struct {
	Network     N
	SelectorTag string
	Reason      HintReason
}

// HintReturned reports whether «Авто» came back to an ordinary server: the last tier signal seen (last, nil = none)
// was HintWhitelistTier of the same selector in the same network, and now is HintOrdinaryTier. Only such a return
// hints that whitelists ended: «Авто» still on an ordinary server it never left (whitelists found before the core
// noticed them) says nothing, and a check on it would only spend HintMaxInRow.
func HintReturned[N comparable](last *TierSeen[N], now TierSeen[N]) bool {
	if now.Reason != HintOrdinaryTier || last == nil {
		return false
	}
	up := now
	up.Reason = HintWhitelistTier
	return *last == up
}

// HintTierChanged reports whether «Авто» moved to the other tier: the last tier signal seen (last, nil = none) was the
// other one, of the same selector in the same network. A move is a new event, and the hint checks it asks for do not
// count those of the tier before (HintMaxInRow): one fall back in an ordinary network, which its checks find ordinary,
// must not leave the whitelists that come later without a check.
func HintTierChanged[N comparable](last *TierSeen[N], now TierSeen[N]) bool {
	return last != nil && last.Network == now.Network && last.SelectorTag == now.SelectorTag && last.Reason != now.Reason
}

// HintAnswered reports whether the result of this run in force in this network (regime, nil = none known) already
// answers reason, so the watcher drops it: whitelists are found already, or an ordinary network is.
func HintAnswered(reason HintReason, regime *Regime) bool {
	if regime == nil {
		return false
	}
	switch reason {
	case HintWhitelistTier:
		return *regime == Whitelist
	case HintOrdinaryTier:
		return *regime == Normal
	default:
		return false
	}
}

// HintDecide gives the reason to check the network now, "" when no check is due.
func HintDecide(in HintInput) HintReason {
	if in.Mode == nil || *in.Mode != ModeAuto || !in.HasNetwork || !in.ScreenOn || in.CheckRunning {
		return ""
	}
	if in.HintsInRow >= HintMaxInRow {
		return ""
	}
	tag := in.Status.SelectorTag
	if tag == "" || (tag != in.AutoTag && tag != in.AutoWhitelistTag) {
		return ""
	}
	var reason HintReason
	switch HintSignal(in.Status) {
	case HintNoneAlive:
		if in.Cellular {
			reason = HintNoneAlive
		}
	case HintWhitelistTier:
		// Only «Авто» has the servers for whitelists in its second tier («Авто · белые списки» the ordinary ones). In any
		// network: whitelists in a Wi-Fi network would otherwise keep the routing profile's rules on a server for them.
		if tag == in.AutoTag && !in.WhitelistsDetected {
			reason = HintWhitelistTier
		}
	case HintOrdinaryTier:
		// Whitelists let no ordinary server answer, so «Авто» back on one says they ended. In any network: in Wi-Fi
		// no timer checks again. Once per return that came after the last check.
		if tag == in.AutoTag && in.WhitelistsDetected && in.ReturnedMs != nil &&
			(in.LastCheckMs == nil || *in.ReturnedMs > *in.LastCheckMs) {
			reason = HintOrdinaryTier
		}
	}
	if reason == "" {
		return ""
	}
	interval := HintMinIntervalMs
	if in.NormalDetected && reason != HintOrdinaryTier {
		interval = HintMinIntervalAfterNormalMs
	}
	if in.LastCheckMs != nil && in.NowMs-*in.LastCheckMs < interval {
		return ""
	}
	return reason
}
