package report

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ThroneCore/crown/repair"
)

// The texts of the «Починка» report: every check with its result, explanation and time, the fixes, the verdict
// (T/repair/RepairReportTest.kt).

var testDevice = Device{
	OS: "windows", OSVersion: "11 24H2 (10.0.26100)", App: "1.2.3", Build: "preview", Core: "sing-box 1.12.0, go1.27",
	Network: "wifi", State: map[string]string{"service": "stopped", "mode": "auto"},
}

func testResults() repair.Results {
	results := repair.Results{}
	for _, step := range repair.Order() {
		r := repair.Ok()
		r.StartedAtMs, r.ElapsedMs = 1_700_000_000_000, 120
		results[step] = r
	}
	results[repair.Servers] = repair.StepResult{
		Status:    repair.OK,
		Servers:   &repair.ServersSummary{Total: 5, Answering: 4, WhitelistTotal: 1, WhitelistAnswering: 1, ChosenID: 3, CurrentAnswers: true},
		ElapsedMs: 9000,
	}
	results[repair.DNSDirect] = repair.StepResult{Status: repair.Fixed, Findings: []repair.Finding{repair.FindingDNSNoAnswer}, Fix: repair.FixDirectDNSWhitelisted}
	results[repair.SitesVPN] = repair.Failed(repair.FindingVPNSitesDown)
	timedOut := repair.NotChecked(repair.SkipTimedOut)
	timedOut.Note = "i/o timeout"
	results[repair.RUDirect] = timedOut
	return results
}

func verdictOf(results repair.Results) *repair.Outcome {
	v := repair.Verdict(results)
	return &v
}

func stepIndex(step repair.Step) int {
	for i, s := range repair.Order() {
		if s == step {
			return i
		}
	}
	panic(step)
}

type parsed struct {
	Verdict map[string]any   `json:"verdict"`
	Device  map[string]any   `json:"device"`
	Steps   []map[string]any `json:"steps"`
	Fixes   []map[string]any `json:"fixes"`
}

func parse(t *testing.T, text string) parsed {
	t.Helper()
	var p parsed
	if err := json.Unmarshal([]byte(text), &p); err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	return p
}

func TestJSONHasEveryCheckTheFixesAndTheDevice(t *testing.T) {
	results := testResults()
	p := parse(t, JSON(results, verdictOf(results), testDevice, 1_700_000_100_000))
	if len(p.Steps) != len(repair.Order()) {
		t.Fatalf("%d steps", len(p.Steps))
	}
	for i, step := range repair.Order() {
		item := p.Steps[i]
		if item["step"] != string(step) || strings.TrimSpace(item["explanation"].(string)) == "" {
			t.Errorf("step %d: %v", i, item)
		}
		if _, ok := item["elapsed_ms"]; !ok {
			t.Errorf("%s: no elapsed_ms", step)
		}
	}
	check := func(got, want any) {
		t.Helper()
		if got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	check(p.Steps[stepIndex(repair.DNSDirect)]["status"], "fixed")
	check(p.Steps[stepIndex(repair.RUDirect)]["skip_reason"], "timed_out")
	check(p.Steps[stepIndex(repair.Servers)]["servers"].(map[string]any)["answering"], 4.0)
	check(p.Fixes[0]["fix"], "direct_dns_whitelisted")
	check(p.Verdict["kind"], "unknown")
	check(p.Device["os"], "windows")
	check(p.Device["app"], "1.2.3")
	check(p.Device["network"], "wifi")
	check(p.Device["mode"], "auto")
	if !strings.HasPrefix(p.Device["core"].(string), "sing-box") {
		t.Errorf("core %v", p.Device["core"])
	}
}

func TestTextHasEveryCheckWithItsExplanation(t *testing.T) {
	results := testResults()
	text := Text(results, verdictOf(results), testDevice, 1_700_000_100_000)
	want := []string{
		"sites do not open through the VPN", "not checked: timed out", "fixed: direct DNS changed to a whitelisted one",
		"4 of 5 servers answer", "network   : wifi", "cause unknown", "note: i/o timeout",
	}
	for i, step := range repair.Order() {
		want = append(want, fmt.Sprintf("%d. %s: ", i+1, step))
	}
	for _, s := range want {
		if !strings.Contains(text, s) {
			t.Errorf("no %q in\n%s", s, text)
		}
	}
}

func TestTheFixesShowTheSettingBeforeAndAfterAndAStopUndoesThem(t *testing.T) {
	change := &repair.FixChange{Setting: "direct DNS", Before: "192.0.2.1", After: "77.88.8.8, 77.88.8.1"}
	fixed := testResults()
	fixed[repair.DNSDirect] = repair.StepResult{
		Status: repair.Fixed, Findings: []repair.Finding{repair.FindingDNSNoAnswer}, Fix: repair.FixDirectDNSWhitelisted, FixChange: change,
	}
	p := parse(t, JSON(fixed, verdictOf(fixed), testDevice, 0))
	stepChange := p.Steps[stepIndex(repair.DNSDirect)]["fix_change"].(map[string]any)
	if stepChange["before"] != "192.0.2.1" || stepChange["after"] != "77.88.8.8, 77.88.8.1" {
		t.Errorf("fix_change %v", stepChange)
	}
	if p.Fixes[0]["change"].(map[string]any)["setting"] != "direct DNS" {
		t.Errorf("fixes %v", p.Fixes)
	}
	text := Text(fixed, verdictOf(fixed), testDevice, 0)
	if want := "fixed: direct DNS changed to a whitelisted one (direct DNS was 192.0.2.1, now 77.88.8.8, 77.88.8.1)"; !strings.Contains(text, want) {
		t.Errorf("no %q in\n%s", want, text)
	}

	// Stopped after the fix: the check is back to its failure, the fix is listed as undone, not as made.
	undone := testResults()
	undone[repair.DNSDirect] = repair.StepResult{
		Status: repair.Fail, Findings: []repair.Finding{repair.FindingDNSNoAnswer}, UndoneFix: repair.FixDirectDNSWhitelisted, FixChange: change,
	}
	stopped := parse(t, JSON(undone, nil, testDevice, 0))
	step := stopped.Steps[stepIndex(repair.DNSDirect)]
	if step["status"] != "fail" || step["fix_undone"] != "direct_dns_whitelisted" || len(stopped.Fixes) != 0 {
		t.Errorf("step %v, fixes %v", step, stopped.Fixes)
	}
	stoppedText := Text(undone, nil, testDevice, 0)
	if want := "fix undone (the run was stopped): direct DNS changed to a whitelisted one"; !strings.Contains(stoppedText, want) {
		t.Errorf("no %q in\n%s", want, stoppedText)
	}
}

func TestTheVPNThatDidNotConnectIsExplained(t *testing.T) {
	got := Explain(repair.SitesVPN, repair.NotChecked(repair.SkipVPNStartFailed))
	if want := "not checked: the VPN started for the checks did not connect"; got != want {
		t.Errorf("got %q", got)
	}
}

func TestAStoppedRunHasNoVerdict(t *testing.T) {
	stopped := repair.Results{}
	for _, step := range repair.Order() {
		stopped[step] = repair.NotChecked(repair.SkipStopped)
	}
	if kind := parse(t, JSON(stopped, nil, testDevice, 0)).Verdict["kind"]; kind != "stopped" {
		t.Errorf("kind %v", kind)
	}
}

// Every key of the vocabulary has a text of its own: none falls back to the bare key.
func TestEveryKeyHasAText(t *testing.T) {
	for _, f := range repair.Findings() {
		if findingTexts[f] == "" {
			t.Errorf("finding %s", f)
		}
	}
	for _, s := range repair.Skips() {
		if skipTexts[s] == "" {
			t.Errorf("skip %s", s)
		}
	}
	for _, f := range repair.Fixes() {
		if fixTexts[f] == "" {
			t.Errorf("fix %s", f)
		}
	}
	for _, c := range repair.Causes() {
		if causeTexts[c] == "" {
			t.Errorf("cause %s", c)
		}
	}
}

// A step that did not run is listed as not run.
func TestAMissingStepIsNotRun(t *testing.T) {
	p := parse(t, JSON(repair.Results{}, nil, testDevice, 0))
	if p.Steps[0]["status"] != "not_run" {
		t.Errorf("%v", p.Steps[0])
	}
	if text := Text(repair.Results{}, nil, testDevice, 0); !strings.Contains(text, "1. internet: not run") {
		t.Error(text)
	}
}
