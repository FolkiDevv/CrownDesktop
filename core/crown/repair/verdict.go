package repair

// StepFix is a fix the app made, with the check it was made for.
type StepFix struct {
	Step Step
	Fix  Fix
}

// Outcome is the Вердикт «Починки» (connection-repair «Итоговый вердикт», S/repair/RepairVerdict.kt):
//   - KindFixed: every problem found was fixed;
//   - KindCauseFound: a known Cause;
//   - KindUnknown: NothingFound when no check that ran found a problem (the problem may be elsewhere or gone), else
//     something failed that no known cause explains; NotChecked when some checks did not run, so «all checks
//     passed» cannot be said.
//
// Fixes are the fixes the app made, in the order of the checks, whatever the kind.
type Outcome struct {
	Kind         Kind
	Cause        Cause
	Fixes        []StepFix
	NothingFound bool
	NotChecked   bool
}

// Verdict is the verdict over finished checks (a stopped run has none).
func Verdict(results Results) Outcome {
	var fixes []StepFix
	for _, step := range allSteps {
		if r, ok := results[step]; ok && r.Fix != "" {
			fixes = append(fixes, StepFix{step, r.Fix})
		}
	}
	if cause := causeOf(results); cause != "" {
		return Outcome{Kind: KindCauseFound, Cause: cause, Fixes: fixes}
	}
	problems, notChecked := false, false
	for _, r := range results {
		problems = problems || r.Status == Fail || r.Status == Warn
		// A check that does not apply to the connection method was not left out: every check that applies ran.
		notChecked = notChecked || r.Status == Skipped && r.Skip != SkipNotApplicable
	}
	if len(fixes) > 0 && !problems {
		return Outcome{Kind: KindFixed, Fixes: fixes}
	}
	return Outcome{Kind: KindUnknown, Fixes: fixes, NothingFound: !problems && len(fixes) == 0, NotChecked: notChecked}
}

// causeOf is the first known cause that applies, in the order of Causes, or "".
func causeOf(results Results) Cause {
	failed := func(step Step) bool { return results[step].Status == Fail }
	// A finding counts while its check was not fixed: a fixed service, port or firewall is no cause.
	found := func(step Step, findings ...Finding) bool {
		r, ok := results[step]
		if !ok || r.Status == Fixed {
			return false
		}
		for _, f := range findings {
			if r.Has(f) {
				return true
			}
		}
		return false
	}
	servers := results[Servers]
	// Fail: no server at all, or none answers (Warn is the current server down while others answer).
	noneAnswers := servers.Status == Fail
	whitelistServers := 0
	if servers.Servers != nil {
		whitelistServers = servers.Servers.WhitelistTotal
	}
	whitelists := found(Whitelists, FindingWhitelistsFound)
	switch {
	// A clock that got a reference time had a network that answers: when it is off, the failed HTTPS of «Интернет
	// без VPN» is the clock's doing (TLS refuses certificates outside their validity), not the network's.
	case failed(Clock) && found(Clock, FindingClockOff):
		return CauseClock
	case failed(Internet):
		return CauseNoInternet
	case found(OtherVPN, otherVPNFindings...):
		return CauseOtherVPN
	case found(Service, FindingServiceMissing, FindingServiceStopped):
		return CauseServiceDown
	case found(ProxyPort, FindingPortBusy):
		return CausePortBusy
	case found(Firewall, FindingFirewallBlock):
		return CauseFirewall
	case found(Subscription, FindingSubscriptionExpired, FindingTrafficExhausted):
		return CauseSubscriptionEnded
	case noneAnswers && found(Subscription, FindingSubscriptionEmpty):
		return CauseSubscriptionEmpty
	case found(Servers, FindingNoServers):
		return CauseNoServers
	case noneAnswers && whitelists && whitelistServers == 0:
		return CauseWhitelistsNoServers
	case noneAnswers && whitelists:
		return CauseWhitelistsServersDown
	case noneAnswers:
		return CauseAllServersDown
	case found(Servers, FindingCurrentServerDown):
		return CauseCurrentServerDown
	default:
		return ""
	}
}
