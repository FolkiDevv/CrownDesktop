package repair

import "slices"

// allSteps is the order of the checks on the desktop (the API contract, issue #84).
var allSteps = []Step{
	Internet, Whitelists, Clock, OtherVPN, Service, ProxyPort, Firewall, DNSDirect, Subscription, Servers,
	DNSVPN, SitesVPN, RUDirect,
}

// requires is the dependency table (design.md D8, connection-repair «Зависимые проверки»): the checks each one
// needs to have passed, in the order they run. A check whose prerequisite did not pass is «не проверено» with the
// reason, never an error.
var requires = map[Step][]Step{
	Internet:   nil,
	Whitelists: {Internet},
	// A clock far off breaks the HTTPS of «Интернет без VPN» itself; the check then still tells the time over HTTP.
	Clock:        nil,
	OtherVPN:     nil,
	Service:      nil,
	ProxyPort:    nil,
	Firewall:     nil,
	DNSDirect:    {Internet},
	Subscription: nil,
	Servers:      {Internet},
	// Crown's own connection: the TUN service (or none in the system proxy mode), its port and a working server.
	DNSVPN:   {Service, ProxyPort, Servers},
	SitesVPN: {Service, ProxyPort, Servers},
	RUDirect: {Internet},
}

var owners = map[Step]Owner{
	Internet:     OwnerCore,
	Whitelists:   OwnerCore,
	Clock:        OwnerCore,
	OtherVPN:     OwnerClient,
	Service:      OwnerClient,
	ProxyPort:    OwnerClient,
	Firewall:     OwnerClient,
	DNSDirect:    OwnerCore,
	Subscription: OwnerClient,
	Servers:      OwnerClient,
	DNSVPN:       OwnerCore,
	SitesVPN:     OwnerClient,
	RUDirect:     OwnerCore,
}

// Order returns the checks in the order they run.
func Order() []Step { return clone(allSteps) }

// Requires returns the checks step needs to have passed, in the order they run; nil for an unknown step.
func Requires(step Step) []Step { return clone(requires[step]) }

// OwnerOf says who runs step: the core or the client. An unknown step is the client's: the core has nothing to run.
func OwnerOf(step Step) Owner {
	if o, ok := owners[step]; ok {
		return o
	}
	return OwnerClient
}

// throughVPN are the checks through Crown's own connection: another VPN or client keeps them from running.
var throughVPN = []Step{DNSVPN, SitesVPN}

// otherVPNFindings are the findings of OtherVPN that keep Crown from raising its own connection.
var otherVPNFindings = []Finding{FindingOtherTUN, FindingOtherClient, FindingOtherVPN}

// needsInternet reports whether step depends on Internet, directly or through another check.
func needsInternet(step Step) bool {
	for _, prerequisite := range requires[step] {
		if prerequisite == Internet || needsInternet(prerequisite) {
			return true
		}
	}
	return false
}

// reasonFor is what a failed prerequisite means for the checks after it.
func reasonFor(failed Step, result StepResult) Skip {
	switch {
	case failed == Internet:
		return SkipNoInternet
	case failed == Servers:
		return SkipNoWorkingServer
	case failed == Service:
		return SkipServiceDown
	case failed == ProxyPort && result.Has(FindingPortBusy):
		return SkipPortBusy
	default:
		return SkipError
	}
}

// SkipReason says why step cannot run after done, or "" when it can (S/repair/RepairStep.kt RepairPlan.skipReason).
//   - The root first: without internet nothing that needs it says anything. An internet check that could not run
//     passes its own reason on.
//   - For the checks through the VPN another TUN, VPN or client comes next: it is what the user has to resolve.
//   - Then the prerequisites in the order they ran: a failed one gives its reason (reasonFor), a skipped one passes
//     its own reason on, and one that says nothing (saysNothing) blocks nothing.
//   - A prerequisite missing from done is SkipError.
func SkipReason(step Step, done Results) Skip {
	if step != Internet && needsInternet(step) {
		if internet, ok := done[Internet]; ok && !internet.Status.Passed() {
			if internet.Status == Skipped {
				return orError(internet.Skip)
			}
			return SkipNoInternet
		}
	}
	if slices.Contains(throughVPN, step) {
		if other, ok := done[OtherVPN]; ok && slices.ContainsFunc(otherVPNFindings, other.Has) {
			return SkipOtherVPN
		}
	}
	for _, prerequisite := range requires[step] {
		result, ok := done[prerequisite]
		switch {
		case !ok:
			return SkipError
		case result.Status.Passed():
			continue
		case result.Status == Skipped && saysNothing(result.Skip):
			continue
		case result.Status == Skipped && result.Skip != "":
			return result.Skip
		default:
			return reasonFor(prerequisite, result)
		}
	}
	return ""
}

// saysNothing reports whether a check skipped for reason says nothing against the checks after it: it does not apply
// to the connection method (the TUN service in the system proxy mode) or cannot look at the OS on this platform.
// Internet, the root, is the core's and is never skipped so.
func saysNothing(reason Skip) bool { return reason == SkipNotApplicable || reason == SkipUnsupportedOS }

func orError(reason Skip) Skip {
	if reason == "" {
		return SkipError
	}
	return reason
}
