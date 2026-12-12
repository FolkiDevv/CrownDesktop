package regime

// When the «Авто» watcher checks the same network again without a change of network (traffic-modes «Моменты проверки
// белых списков», «Повтор проверки без вердикта», «Проверка после снятия белых списков»): after a check without a
// verdict (the network went away during it, or no internet), and when the system finds the network working. Ports
// S/regime/NetworkRecheck.kt.

// retryDelaysMs are the waits before the retries in a row after checks without a verdict; after the last one the
// usual reasons only.
var retryDelaysMs = [...]int64{5_000, 15_000, 30_000, 60_000}

// MaxRetries is how many retries in a row follow checks without a verdict.
const MaxRetries = len(retryDelaysMs)

// RetryDelayMs is the wait before retry number retry (1 = the first) in this network; ok is false when no more
// retries are due.
func RetryDelayMs(retry int) (delayMs int64, ok bool) {
	if retry < 1 || retry > MaxRetries {
		return 0, false
	}
	return retryDelaysMs[retry-1], true
}

// Capabilities is what of a network's capabilities matters here: the system's own check (VALIDATED) and a login page
// (CAPTIVE_PORTAL). The desktop has no such signals yet; Android moves to this code.
type Capabilities struct {
	Validated     bool
	CaptivePortal bool
}

// Trigger is a change of the capabilities that may start a check; its value is the text for the log.
type Trigger string

const (
	TriggerPortalLeft Trigger = "captive portal left"
	TriggerValidated  Trigger = "network validated"
)

// RecheckTrigger says what changed when the network's capabilities went from before to after, "" when nothing that
// matters: it left a captive portal, or became validated. A nil before is the first report of the network (its own
// check runs already). The signals only start a check and never decide its verdict: in a network with whitelists the
// system's check (Google addresses) usually fails, and a portal can be faked.
func RecheckTrigger(before *Capabilities, after Capabilities) Trigger {
	switch {
	case before == nil:
		return ""
	case before.CaptivePortal && !after.CaptivePortal:
		return TriggerPortalLeft
	case !before.Validated && after.Validated:
		return TriggerValidated
	default:
		return ""
	}
}

// TriggerMinIntervalMs: a check on these signals at most this often in one network, since the network decides when
// they come.
const TriggerMinIntervalMs int64 = 60_000

// TriggerStartsCheck reports whether trigger starts a check of the current network now. Leaving a portal does: a
// result found behind the portal is not the network's. VALIDATED comes a second or two after every ordinary network
// appears, while its own check runs: it starts one only when no check runs and the last one ended without a verdict
// (awaitingVerdict), so a working network is not checked twice and a running check is never cut short. Either waits
// TriggerMinIntervalMs after the last check these signals started in this network (sinceLastTriggerMs, nil when
// none), so a network that flips them cannot loop checks.
func TriggerStartsCheck(trigger Trigger, checkRunning, awaitingVerdict bool, sinceLastTriggerMs *int64) bool {
	if sinceLastTriggerMs != nil && *sinceLastTriggerMs < TriggerMinIntervalMs {
		return false
	}
	switch trigger {
	case TriggerPortalLeft:
		return true
	case TriggerValidated:
		return !checkRunning && awaitingVerdict
	default:
		return false
	}
}
