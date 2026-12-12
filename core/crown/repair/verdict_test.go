package repair

import (
	"reflect"
	"testing"
)

// Ports T/repair/RepairVerdictTest.kt scenario by scenario, without the private DNS and the battery of Android, and
// adds the desktop causes.

// run is a finished run where everything passed, with changes on top.
func run(changes Results) Results {
	results := allOk()
	results[Whitelists] = Ok(FindingNoWhitelists)
	results[Servers] = servers(5, 5, 0, 0, true)
	for step, r := range changes {
		results[step] = r
	}
	return results
}

func servers(total, answering, whitelistTotal, whitelistAnswering int, currentAnswers bool) StepResult {
	var chosen int64
	if answering > 0 {
		chosen = 1
	}
	summary := &ServersSummary{
		Total: total, Answering: answering, WhitelistTotal: whitelistTotal, WhitelistAnswering: whitelistAnswering,
		ChosenID: chosen, CurrentAnswers: currentAnswers,
	}
	var r StepResult
	switch {
	case total == 0:
		r = Failed(FindingNoServers)
	case answering == 0:
		r = Failed(FindingNoServerAnswers)
	case !currentAnswers:
		r = Warning(FindingCurrentServerDown)
	default:
		r = Ok()
	}
	r.Servers = summary
	return r
}

func noServerAnswers() StepResult { return servers(5, 0, 0, 0, false) }

// with merges result sets, later ones winning.
func with(sets ...Results) Results {
	out := Results{}
	for _, s := range sets {
		for step, r := range s {
			out[step] = r
		}
	}
	return out
}

var vpnChecksSkipped = Results{DNSVPN: NotChecked(SkipNoWorkingServer), SitesVPN: NotChecked(SkipNoWorkingServer)}

// skippedAfter is every check that needs the internet, not checked with reason.
func skippedAfter(reason Skip) Results {
	out := Results{}
	for _, step := range Order() {
		if needsInternet(step) {
			out[step] = NotChecked(reason)
		}
	}
	return out
}

func wantCause(t *testing.T, want Cause, results Results) {
	t.Helper()
	got := Verdict(results)
	if got.Kind != KindCauseFound || got.Cause != want {
		t.Errorf("Verdict = %+v, want the cause %s", got, want)
	}
}

func wantVerdict(t *testing.T, want Outcome, results Results) {
	t.Helper()
	if got := Verdict(results); !reflect.DeepEqual(got, want) {
		t.Errorf("Verdict = %+v, want %+v", got, want)
	}
}

// ------------------------------------------------------------------------------------------------ known causes

func TestNoInternet(t *testing.T) {
	wantCause(t, CauseNoInternet, run(with(Results{Internet: Failed(FindingNoNetwork)}, skippedAfter(SkipNoInternet))))
}

func TestNoInternetEvenWithOtherProblems(t *testing.T) {
	wantCause(t, CauseNoInternet, run(Results{
		Internet:  Failed(FindingNothingAnswers),
		OtherVPN:  Failed(FindingOtherTUN),
		Service:   Failed(FindingServiceStopped),
		ProxyPort: Warning(FindingForeignProxy),
	}))
}

func TestClock(t *testing.T) {
	clock := Failed(FindingClockOff)
	clock.Values = map[string]int64{ValueClockOffsetS: -420}
	wantCause(t, CauseClock, run(with(Results{Clock: clock, Servers: noServerAnswers()}, vpnChecksSkipped)))
}

func TestAClockFarOffWinsOverTheHTTPSChecksItBroke(t *testing.T) {
	// TLS refuses the certificates, so «Интернет без VPN» (HTTPS) fails, while the clock got its time over HTTP.
	clock := Failed(FindingClockOff)
	clock.Values = map[string]int64{ValueClockOffsetS: -63_072_000}
	wantCause(t, CauseClock, run(with(
		Results{Internet: Failed(FindingNothingAnswers), Clock: clock},
		skippedAfter(SkipNoInternet),
	)))
}

func TestNoInternetWhenTheClockGotNoTime(t *testing.T) {
	wantCause(t, CauseNoInternet, run(Results{Internet: Failed(FindingNoNetwork), Clock: NotChecked(SkipNoInternet)}))
}

func TestOtherVPN(t *testing.T) {
	for _, finding := range []Finding{FindingOtherTUN, FindingOtherClient, FindingOtherVPN} {
		wantCause(t, CauseOtherVPN, run(Results{
			OtherVPN: Failed(finding),
			DNSVPN:   NotChecked(SkipOtherVPN),
			SitesVPN: NotChecked(SkipOtherVPN),
		}))
	}
}

// Desktop counterpart of otherVpnBeforePrivateDnsWhenBoth: a TUN and another client at once are one cause.
func TestAnotherTUNAndAnotherClientAreOneCause(t *testing.T) {
	both := StepResult{Status: Fail, Findings: []Finding{FindingOtherClient, FindingOtherTUN}}
	wantCause(t, CauseOtherVPN, run(Results{OtherVPN: both}))
}

func TestSubscriptionExpired(t *testing.T) {
	wantCause(t, CauseSubscriptionEnded, run(with(
		Results{Subscription: Failed(FindingSubscriptionExpired), Servers: noServerAnswers()},
		vpnChecksSkipped,
	)))
}

func TestSubscriptionTrafficUsedUp(t *testing.T) {
	wantCause(t, CauseSubscriptionEnded, run(Results{Subscription: Failed(FindingTrafficExhausted)}))
}

func TestEmptySubscriptionWithoutAnyAnsweringServer(t *testing.T) {
	wantCause(t, CauseSubscriptionEmpty, run(with(
		Results{Subscription: Failed(FindingSubscriptionEmpty), Servers: servers(0, 0, 0, 0, false)},
		vpnChecksSkipped,
	)))
}

func TestWhitelistsAndNoServersForThemInTheSubscription(t *testing.T) {
	wantCause(t, CauseWhitelistsNoServers, run(with(
		Results{Whitelists: Ok(FindingWhitelistsFound), Servers: servers(5, 0, 0, 0, false)},
		vpnChecksSkipped,
	)))
}

func TestWhitelistsAndTheirServersDoNotAnswer(t *testing.T) {
	wantCause(t, CauseWhitelistsServersDown, run(with(
		Results{Whitelists: Ok(FindingWhitelistsFound), Servers: servers(5, 0, 2, 0, false)},
		vpnChecksSkipped,
	)))
}

func TestAllServersDownWithoutWhitelists(t *testing.T) {
	wantCause(t, CauseAllServersDown, run(with(Results{Servers: noServerAnswers()}, vpnChecksSkipped)))
}

func TestNoServersAddedWithoutAnySubscription(t *testing.T) {
	wantCause(t, CauseNoServers, run(with(
		Results{Subscription: NotChecked(SkipNoSubscription), Servers: servers(0, 0, 0, 0, false)},
		vpnChecksSkipped,
	)))
}

func TestOtherVPNWhenItKeptTheInternetCheckFromRunning(t *testing.T) {
	// Another VPN takes Crown in: the requests over the physical network fail, which is no proof of a missing
	// internet; the checks that need it are «не проверено: активно другое VPN».
	wantCause(t, CauseOtherVPN, run(with(
		Results{Internet: NotChecked(SkipOtherVPN), OtherVPN: Failed(FindingOtherTUN)},
		skippedAfter(SkipOtherVPN),
	)))
}

func TestCurrentServerDownWhileOthersAnswer(t *testing.T) {
	wantCause(t, CauseCurrentServerDown, run(Results{Servers: servers(5, 3, 0, 0, false)}))
}

// ------------------------------------------------------------------------------------------------ desktop causes

func TestServiceDown(t *testing.T) {
	for _, finding := range []Finding{FindingServiceMissing, FindingServiceStopped} {
		wantCause(t, CauseServiceDown, run(Results{
			Service:  Failed(finding),
			DNSVPN:   NotChecked(SkipServiceDown),
			SitesVPN: NotChecked(SkipServiceDown),
		}))
	}
}

func TestAStartedServiceIsNoCause(t *testing.T) {
	started := StepResult{Status: Fixed, Findings: []Finding{FindingServiceStopped}, Fix: FixServiceStarted}
	wantVerdict(t, Outcome{Kind: KindFixed, Fixes: []StepFix{{Service, FixServiceStarted}}}, run(Results{Service: started}))
}

func TestPortBusy(t *testing.T) {
	wantCause(t, CausePortBusy, run(Results{
		ProxyPort: Failed(FindingPortBusy),
		DNSVPN:    NotChecked(SkipPortBusy),
		SitesVPN:  NotChecked(SkipPortBusy),
	}))
}

func TestAChangedPortIsNoCause(t *testing.T) {
	changed := StepResult{Status: Fixed, Findings: []Finding{FindingPortBusy}, Fix: FixPortChanged}
	wantVerdict(t, Outcome{Kind: KindFixed, Fixes: []StepFix{{ProxyPort, FixPortChanged}}}, run(Results{ProxyPort: changed}))
}

func TestFirewall(t *testing.T) {
	wantCause(t, CauseFirewall, run(Results{
		Firewall: Failed(FindingFirewallBlock),
		SitesVPN: Failed(FindingVPNSitesDown),
	}))
}

func TestOtherClient(t *testing.T) {
	wantCause(t, CauseOtherVPN, run(Results{OtherVPN: Warning(FindingOtherClient)}))
}

func TestTheDesktopCausesInTheirOrder(t *testing.T) {
	results := run(with(Results{
		OtherVPN:     Failed(FindingOtherClient),
		Service:      Failed(FindingServiceStopped),
		ProxyPort:    Failed(FindingPortBusy),
		Firewall:     Failed(FindingFirewallBlock),
		Subscription: Failed(FindingSubscriptionExpired),
		Servers:      noServerAnswers(),
	}, vpnChecksSkipped))
	for _, next := range []struct {
		cause Cause
		clear Step
	}{
		{CauseOtherVPN, OtherVPN},
		{CauseServiceDown, Service},
		{CausePortBusy, ProxyPort},
		{CauseFirewall, Firewall},
		{CauseSubscriptionEnded, Subscription},
		{CauseAllServersDown, Servers},
	} {
		wantCause(t, next.cause, results)
		results[next.clear] = Ok()
	}
	// The clock and the internet come before all of them.
	results = run(Results{Service: Failed(FindingServiceMissing), Clock: Failed(FindingClockOff)})
	wantCause(t, CauseClock, results)
	results[Clock] = Ok()
	results[Internet] = Failed(FindingNoNetwork)
	wantCause(t, CauseNoInternet, results)
}

func TestAForeignProxyIsAWarningNotACause(t *testing.T) {
	wantVerdict(t, Outcome{Kind: KindUnknown}, run(Results{ProxyPort: Warning(FindingForeignProxy)}))
}

func TestAStaleProxyClearedIsFixed(t *testing.T) {
	cleared := StepResult{Status: Fixed, Findings: []Finding{FindingStaleProxy}, Fix: FixStaleProxyCleared}
	wantVerdict(t, Outcome{Kind: KindFixed, Fixes: []StepFix{{ProxyPort, FixStaleProxyCleared}}}, run(Results{ProxyPort: cleared}))
}

func TestTheSystemProxyModeIsNoProblem(t *testing.T) {
	// The TUN service does not apply: neither a problem found nor a check left out.
	wantVerdict(t, Outcome{Kind: KindUnknown, NothingFound: true}, run(Results{Service: NotChecked(SkipNotApplicable)}))
	// A check the OS does not allow was left out.
	wantVerdict(t, Outcome{Kind: KindUnknown, NothingFound: true, NotChecked: true}, run(Results{Firewall: NotChecked(SkipUnsupportedOS)}))
}

// ------------------------------------------------------------------------------------------------ fixed / unknown

func TestFixedWhenEveryProblemWasFixed(t *testing.T) {
	fixed := StepResult{Status: Fixed, Fix: FixDirectDNSWhitelisted}
	wantVerdict(t, Outcome{Kind: KindFixed, Fixes: []StepFix{{DNSDirect, FixDirectDNSWhitelisted}}}, run(Results{DNSDirect: fixed}))
}

func TestAKnownCauseWinsOverAFixAndKeepsIt(t *testing.T) {
	fixed := StepResult{Status: Fixed, Fix: FixSubscriptionUpdated}
	wantVerdict(t,
		Outcome{Kind: KindCauseFound, Cause: CauseClock, Fixes: []StepFix{{Subscription, FixSubscriptionUpdated}}},
		run(Results{Subscription: fixed, Clock: Failed(FindingClockOff)}),
	)
}

func TestTheFixesFollowTheOrderOfTheChecks(t *testing.T) {
	got := Verdict(run(Results{
		SitesVPN:  {Status: Fixed, Fix: FixMTULowered},
		Service:   {Status: Fixed, Fix: FixServiceStarted},
		DNSDirect: {Status: Fixed, Fix: FixDirectDNSWhitelisted},
	}))
	want := []StepFix{{Service, FixServiceStarted}, {DNSDirect, FixDirectDNSWhitelisted}, {SitesVPN, FixMTULowered}}
	if !reflect.DeepEqual(got.Fixes, want) {
		t.Fatalf("Fixes = %v, want %v", got.Fixes, want)
	}
}

func TestUnknownWhenServersAnswerButSitesDoNotOpen(t *testing.T) {
	wantVerdict(t, Outcome{Kind: KindUnknown}, run(Results{SitesVPN: Failed(FindingVPNSitesDown)}))
}

func TestUnknownWithAFixThatDidNotHelpEverything(t *testing.T) {
	fixed := StepResult{Status: Fixed, Fix: FixMTULowered}
	wantVerdict(t,
		Outcome{Kind: KindUnknown, Fixes: []StepFix{{DNSDirect, FixMTULowered}}},
		run(Results{DNSDirect: fixed, SitesVPN: Failed(FindingVPNSitesDown)}),
	)
}

func TestUnknownAndCleanWhenNothingWasFound(t *testing.T) {
	wantVerdict(t, Outcome{Kind: KindUnknown, NothingFound: true}, run(nil))
}

func TestWhitelistsAloneAreNoProblem(t *testing.T) {
	wantVerdict(t, Outcome{Kind: KindUnknown, NothingFound: true}, run(Results{Whitelists: Ok(FindingWhitelistsFound)}))
}

func TestNotCheckedIsNoProblemButIsNotAllChecksPassed(t *testing.T) {
	wantVerdict(t, Outcome{Kind: KindUnknown, NothingFound: true, NotChecked: true}, run(Results{
		DNSVPN:   NotChecked(SkipVPNOff),
		SitesVPN: NotChecked(SkipVPNOff),
		Clock:    NotChecked(SkipNoTimeSource),
	}))
}

func TestAllChecksRanAndPassed(t *testing.T) {
	if got := Verdict(run(nil)); got.NotChecked {
		t.Fatalf("Verdict = %+v, want every check checked", got)
	}
}

func TestADirectDNSFailureAloneIsNoKnownCause(t *testing.T) {
	wantVerdict(t, Outcome{Kind: KindUnknown}, run(Results{DNSDirect: Failed(FindingDNSNoAnswer)}))
}

func TestAStoppedRunHasNoResultsAndNoProblem(t *testing.T) {
	wantVerdict(t, Outcome{Kind: KindUnknown, NothingFound: true}, Results{})
}
