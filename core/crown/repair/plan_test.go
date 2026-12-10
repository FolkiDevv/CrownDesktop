package repair

import (
	"maps"
	"slices"
	"testing"
)

// Ports T/repair/RepairPlanTest.kt scenario by scenario; the private DNS of Android becomes the desktop checks.

func allOk() Results {
	done := Results{}
	for _, step := range Order() {
		done[step] = Ok()
	}
	return done
}

func wantSkip(t *testing.T, want Skip, step Step, done Results) {
	t.Helper()
	if got := SkipReason(step, done); got != want {
		t.Errorf("SkipReason(%s) = %q, want %q", step, got, want)
	}
}

// ------------------------------------------------------------------------------------------------ the table

func TestThirteenChecksInTheOrderOfTheContract(t *testing.T) {
	want := []Step{
		Internet, Whitelists, Clock, OtherVPN, Service, ProxyPort, Firewall, DNSDirect, Subscription, Servers,
		DNSVPN, SitesVPN, RUDirect,
	}
	if got := Order(); !slices.Equal(got, want) {
		t.Fatalf("Order() = %v, want %v", got, want)
	}
}

func TestTheDependencyTable(t *testing.T) {
	want := map[Step][]Step{
		Internet:     nil,
		Whitelists:   {Internet},
		Clock:        nil,
		OtherVPN:     nil,
		Service:      nil,
		ProxyPort:    nil,
		Firewall:     nil,
		DNSDirect:    {Internet},
		Subscription: nil,
		Servers:      {Internet},
		DNSVPN:       {Service, ProxyPort, Servers},
		SitesVPN:     {Service, ProxyPort, Servers},
		RUDirect:     {Internet},
	}
	got := map[Step][]Step{}
	for _, step := range Order() {
		got[step] = Requires(step)
	}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("Requires = %v, want %v", got, want)
	}
}

func TestEveryPrerequisiteComesEarlier(t *testing.T) {
	order := Order()
	for _, step := range order {
		for _, prerequisite := range Requires(step) {
			if slices.Index(order, prerequisite) >= slices.Index(order, step) {
				t.Errorf("%s must run before %s", prerequisite, step)
			}
		}
	}
}

func TestTheOwners(t *testing.T) {
	want := map[Step]Owner{
		Internet: OwnerCore, Whitelists: OwnerCore, Clock: OwnerCore, OtherVPN: OwnerClient, Service: OwnerClient,
		ProxyPort: OwnerClient, Firewall: OwnerClient, DNSDirect: OwnerCore, Subscription: OwnerClient,
		Servers: OwnerClient, DNSVPN: OwnerCore, SitesVPN: OwnerClient, RUDirect: OwnerCore,
	}
	for _, step := range Order() {
		if got := OwnerOf(step); got != want[step] {
			t.Errorf("OwnerOf(%s) = %s, want %s", step, got, want[step])
		}
	}
	if got := OwnerOf("background"); got != OwnerClient {
		t.Errorf("an unknown step is %s, want the client's", got)
	}
}

// ------------------------------------------------------------------------------------------------ skip reasons

func TestNothingIsSkippedWhenEverythingPassed(t *testing.T) {
	done := allOk()
	for _, step := range Order() {
		wantSkip(t, "", step, done)
	}
}

// expectedChain walks the plan after a root result and checks that every check that needs the internet, directly or
// not, is skipped with reason, as the engine records it for the next ones.
func expectedChain(t *testing.T, root StepResult, reason Skip) {
	t.Helper()
	done := Results{Internet: root}
	for _, step := range Order()[1:] {
		var want Skip
		if needsInternet(step) {
			want = reason
		}
		wantSkip(t, want, step, done)
		if want != "" {
			done[step] = NotChecked(want)
		} else {
			done[step] = Ok()
		}
	}
}

func TestWithoutInternetEveryCheckThatNeedsItIsNotChecked(t *testing.T) {
	expectedChain(t, Failed(FindingNoNetwork), SkipNoInternet)
}

func TestAnInternetCheckKeptFromRunningPassesThatReasonOn(t *testing.T) {
	expectedChain(t, NotChecked(SkipOtherVPN), SkipOtherVPN)
	expectedChain(t, NotChecked(SkipTimedOut), SkipTimedOut)
	// A skip without a reason is an error, never a pass.
	expectedChain(t, StepResult{Status: Skipped}, SkipError)
}

func TestTheChecksWithoutDependenciesRunWithoutInternet(t *testing.T) {
	done := Results{Internet: Failed(FindingNothingAnswers)}
	for _, step := range []Step{Clock, OtherVPN, Service, ProxyPort, Firewall, Subscription} {
		wantSkip(t, "", step, done)
		done[step] = Ok()
	}
}

func TestNoWorkingServerSkipsTheChecksThroughTheVPNNotAsErrors(t *testing.T) {
	done := allOk()
	done[Servers] = Failed(FindingNoServerAnswers)
	wantSkip(t, SkipNoWorkingServer, DNSVPN, done)
	wantSkip(t, SkipNoWorkingServer, SitesVPN, done)
	// The direct checks after it do not depend on the servers.
	wantSkip(t, "", RUDirect, done)
}

func TestNoServersAtAllIsNoWorkingServerToo(t *testing.T) {
	done := allOk()
	done[Servers] = Failed(FindingNoServers)
	wantSkip(t, SkipNoWorkingServer, SitesVPN, done)
}

func TestAServerCheckWithWarningsLetsTheVPNChecksRun(t *testing.T) {
	done := allOk()
	done[Servers] = Warning(FindingCurrentServerDown)
	wantSkip(t, "", DNSVPN, done)
	wantSkip(t, "", SitesVPN, done)
}

func TestAnotherVPNOrClientSkipsTheChecksThroughTheVPN(t *testing.T) {
	for _, finding := range []Finding{FindingOtherTUN, FindingOtherClient, FindingOtherVPN} {
		for _, status := range []Status{Fail, Warn} {
			done := allOk()
			done[OtherVPN] = StepResult{Status: status, Findings: []Finding{finding}}
			wantSkip(t, SkipOtherVPN, DNSVPN, done)
			wantSkip(t, SkipOtherVPN, SitesVPN, done)
			wantSkip(t, "", RUDirect, done)
			wantSkip(t, "", Servers, done)
		}
	}
}

func TestAnotherVPNComesBeforeAMissingServerAndADownService(t *testing.T) {
	done := allOk()
	done[OtherVPN] = Failed(FindingOtherTUN)
	done[Servers] = Failed(FindingNoServerAnswers)
	done[Service] = Failed(FindingServiceStopped)
	wantSkip(t, SkipOtherVPN, SitesVPN, done)
}

// Desktop counterpart of aPrivateDnsAloneBlocksNothing: a warning of the system proxy blocks nothing.
func TestAForeignProxyAloneBlocksNothing(t *testing.T) {
	done := allOk()
	done[ProxyPort] = Warning(FindingForeignProxy)
	done[OtherVPN] = Warning(FindingForeignProxy)
	wantSkip(t, "", DNSVPN, done)
	wantSkip(t, "", SitesVPN, done)
}

func TestASkippedPrerequisitePassesItsReasonOn(t *testing.T) {
	done := allOk()
	done[Servers] = NotChecked(SkipTestsBusy)
	wantSkip(t, SkipTestsBusy, DNSVPN, done)
	// Without a reason, the reason of the prerequisite itself.
	done[Servers] = StepResult{Status: Skipped}
	wantSkip(t, SkipNoWorkingServer, DNSVPN, done)
}

func TestNoInternetWinsOverEverythingElse(t *testing.T) {
	done := allOk()
	done[Internet] = Failed(FindingNoNetwork)
	done[OtherVPN] = Failed(FindingOtherTUN)
	done[Service] = Failed(FindingServiceMissing)
	done[Servers] = NotChecked(SkipNoInternet)
	wantSkip(t, SkipNoInternet, SitesVPN, done)
}

func TestOnlyFailedAndSkippedResultsBlock(t *testing.T) {
	for status, passed := range map[Status]bool{OK: true, Warn: true, Fixed: true, Fail: false, Skipped: false, Client: false} {
		if status.Passed() != passed {
			t.Errorf("%s.Passed() = %v", status, !passed)
		}
	}
}

func TestAMissingPrerequisiteIsAnError(t *testing.T) {
	done := allOk()
	delete(done, ProxyPort)
	wantSkip(t, SkipError, SitesVPN, done)
}

// ------------------------------------------------------------------------------------------------ desktop

func TestADownServiceSkipsTheChecksThroughTheVPN(t *testing.T) {
	for _, finding := range []Finding{FindingServiceMissing, FindingServiceStopped} {
		done := allOk()
		done[Service] = Failed(finding)
		wantSkip(t, SkipServiceDown, DNSVPN, done)
		wantSkip(t, SkipServiceDown, SitesVPN, done)
		wantSkip(t, "", RUDirect, done)
	}
}

func TestAStartedServiceLetsTheChecksThroughTheVPNRun(t *testing.T) {
	done := allOk()
	done[Service] = StepResult{Status: Fixed, Findings: []Finding{FindingServiceStopped}, Fix: FixServiceStarted}
	wantSkip(t, "", DNSVPN, done)
	wantSkip(t, "", SitesVPN, done)
}

func TestABusyPortSkipsTheChecksThroughTheVPN(t *testing.T) {
	done := allOk()
	done[ProxyPort] = Failed(FindingPortBusy)
	wantSkip(t, SkipPortBusy, DNSVPN, done)
	wantSkip(t, SkipPortBusy, SitesVPN, done)
}

func TestAFailedProxyPortWithoutABusyPortIsAnError(t *testing.T) {
	done := allOk()
	done[ProxyPort] = Failed(FindingStaleProxy)
	wantSkip(t, SkipError, SitesVPN, done)
}

func TestTheSystemProxyModeDoesNotBlockTheChecksThroughTheVPN(t *testing.T) {
	done := allOk()
	done[Service] = NotChecked(SkipNotApplicable)
	wantSkip(t, "", DNSVPN, done)
	wantSkip(t, "", SitesVPN, done)
	// Neither does a service the OS gives no way to look at.
	done[Service] = NotChecked(SkipUnsupportedOS)
	wantSkip(t, "", SitesVPN, done)
	// Another reason of the service still blocks them.
	done[Service] = NotChecked(SkipTimedOut)
	wantSkip(t, SkipTimedOut, SitesVPN, done)
}

func TestThePrerequisitesBlockInTheOrderTheyRan(t *testing.T) {
	done := allOk()
	done[Service] = Failed(FindingServiceStopped)
	done[ProxyPort] = Failed(FindingPortBusy)
	done[Servers] = Failed(FindingNoServerAnswers)
	wantSkip(t, SkipServiceDown, SitesVPN, done)
	done[Service] = Ok()
	wantSkip(t, SkipPortBusy, SitesVPN, done)
	done[ProxyPort] = Ok()
	wantSkip(t, SkipNoWorkingServer, SitesVPN, done)
}

func TestTheOSChecksBlockNoDirectCheck(t *testing.T) {
	done := allOk()
	done[Service] = Failed(FindingServiceMissing)
	done[ProxyPort] = Failed(FindingPortBusy)
	done[Firewall] = Failed(FindingFirewallBlock)
	for _, step := range []Step{DNSDirect, Subscription, Servers, RUDirect} {
		wantSkip(t, "", step, done)
	}
}
