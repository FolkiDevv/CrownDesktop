package repair

import "slices"

// NoAnswer is the delay in ServersSummary.Delays of a server that did not answer the URL test.
const NoAnswer = -1

// ServersSummary is what «Доступность серверов» found; the verdict tells the whitelist cases apart by it.
type ServersSummary struct {
	Total     int
	Answering int
	// WhitelistTotal: the servers recognized as servers for whitelists (the keywords of config.json).
	WhitelistTotal     int
	WhitelistAnswering int
	// ChosenID: the server for the checks through the VPN, the current one if it answers, else the best answering;
	// 0 = none.
	ChosenID int64
	// CurrentAnswers: the current server answered (for «Авто»: any of its servers did).
	CurrentAnswers bool
	// Delays: each tested server's delay in ms, NoAnswer when it did not answer.
	Delays map[int64]int
}

// FixChange is the setting a fix changed, before and after; for the report.
type FixChange struct {
	Setting string
	Before  string
	After   string
}

// StepResult is one check's result (S/repair/RepairStep.kt StepResult). Values carries the numbers the explanation
// shows (clock skew, servers answering…); StartedAtMs (epoch ms) and ElapsedMs go to the report.
type StepResult struct {
	Status   Status
	Findings []Finding
	// Skip: why the check was not done, when Status is Skipped.
	Skip Skip
	// Fix: the fix that made Status Fixed.
	Fix Fix
	// UndoneFix: a fix that had helped, put back because the user stopped «Починка»; the status is the one before it.
	UndoneFix Fix
	// FixChange: the setting Fix (or UndoneFix) changed.
	FixChange *FixChange
	// RolledBack: the fixes tried for this check that did not help and were put back.
	RolledBack []Fix
	Values     map[string]int64
	Servers    *ServersSummary
	// Note: free text for the report only (an error message), never shown as the explanation.
	Note        string
	StartedAtMs int64
	ElapsedMs   int64
}

// Has reports whether the result found finding.
func (r StepResult) Has(finding Finding) bool { return slices.Contains(r.Findings, finding) }

// Results are the results of the checks done so far, by step.
type Results map[Step]StepResult

// Ok is a passed result with findings.
func Ok(findings ...Finding) StepResult { return StepResult{Status: OK, Findings: findings} }

// Warning is a result that works, with what may get in the way.
func Warning(findings ...Finding) StepResult { return StepResult{Status: Warn, Findings: findings} }

// Failed is a failed result with what was found.
func Failed(findings ...Finding) StepResult { return StepResult{Status: Fail, Findings: findings} }

// NotChecked is a skipped result with its reason.
func NotChecked(reason Skip) StepResult { return StepResult{Status: Skipped, Skip: reason} }

// Keys of StepResult.Values.
const (
	// ValueClockOffsetS (Clock): the device clock minus the reference, in seconds.
	ValueClockOffsetS = "clock_offset_s"
	// ValueReached, ValueAsked (Internet, RUDirect): answering and asked addresses.
	ValueReached = "reached"
	ValueAsked   = "asked"
	// ValueDaysLeft (Subscription): days until the end.
	ValueDaysLeft = "days_left"
	// ValueLatencyMs (SitesVPN): the delay through the VPN, ms.
	ValueLatencyMs = "latency_ms"
)
