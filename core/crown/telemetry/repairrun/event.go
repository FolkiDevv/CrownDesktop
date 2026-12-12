// Package repairrun is the event repair_run of telemetry (FolkiDevv/CrownDesktop#109; Crown
// S/telemetry/RepairRunEvent.kt, contract RepairRunEvent): one run of «Починка» in enums and numbers. Pure: the
// envelope (id, t, net…) is the telemetry package's, the results come from the model of core/crown/repair.
//
// No text leaves: no note, no error text, no address. An own server goes by its name, the others only in the counters;
// days_left only when every subscription is own. A setting a fix changed goes as the contract says: a server by
// reference, a number (MTU, the port) as it is, anything else (a DNS address) through connection.Address.
package repairrun

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"ThroneCore/crown/repair"
	"ThroneCore/crown/telemetry/connection"
)

// Type is the event's type.
const Type = "repair_run"

// Triggers of a run: the user's «Починка», or the remote change run_repair (#105).
const (
	TriggerUser   = "user"
	TriggerRemote = "remote"
)

// MaxOwnServers bounds the own servers listed from «Доступность серверов».
const MaxOwnServers = 100

// valueKeys are the numbers of a result that may leave (contract RepairStep.values).
var valueKeys = []string{
	repair.ValueClockOffsetS, repair.ValueReached, repair.ValueAsked, repair.ValueDaysLeft, repair.ValueLatencyMs,
}

// Run is one run of «Починка» for the event.
type Run struct {
	// Trigger: TriggerUser or TriggerRemote.
	Trigger string
	// Results are the results of the steps done, by step.
	Results repair.Results
	// Verdict of a finished run; nil for a stopped one.
	Verdict *repair.Outcome
	// SubscriptionsOwn: every subscription «Подписка» looked at is own (and there is one).
	SubscriptionsOwn bool
	// Server tells a profile id own (with its name) or foreign; nil: every server is foreign.
	Server func(id int64) connection.Server
}

// Fields are the type fields of the run's event.
func Fields(run Run) connection.Fields {
	fields := connection.Fields{"trigger": run.Trigger, "verdict": verdictKey(run.Verdict)}
	if run.Verdict != nil && run.Verdict.Kind == repair.KindCauseFound {
		fields["cause"] = string(run.Verdict.Cause)
	}
	steps := []connection.Fields{}
	for _, step := range repair.Order() {
		if result, ok := run.Results[step]; ok {
			steps = append(steps, stepFields(step, result, run))
		}
	}
	fields["steps"] = steps
	if run.Verdict != nil && len(run.Verdict.Fixes) > 0 {
		fixes := make([]string, 0, len(run.Verdict.Fixes))
		for _, fix := range run.Verdict.Fixes {
			fixes = append(fixes, string(fix.Fix))
		}
		fields["fixes"] = fixes
	}
	return fields
}

// verdictKey is the contract's verdict: stopped without one, and the kind unknown split as RepairRunEvent.kt does.
func verdictKey(verdict *repair.Outcome) string {
	switch {
	case verdict == nil:
		return "stopped"
	case verdict.Kind == repair.KindFixed:
		return "fixed"
	case verdict.Kind == repair.KindCauseFound:
		return "cause_found"
	case !verdict.NothingFound:
		return "unknown"
	case verdict.NotChecked:
		return "not_checked"
	default:
		return "nothing_found"
	}
}

// stepName is a step as the contract's fixtures name it: the Android enum's name, here the key in capitals
// (internet → INTERNET, other_vpn → OTHER_VPN).
func stepName(step repair.Step) string { return strings.ToUpper(string(step)) }

func stepFields(step repair.Step, result repair.StepResult, run Run) connection.Fields {
	fields := connection.Fields{"step": stepName(step), "status": string(result.Status)}
	if len(result.Findings) > 0 {
		findings := make([]string, 0, len(result.Findings))
		for _, finding := range result.Findings {
			findings = append(findings, string(finding))
		}
		slices.Sort(findings)
		fields["findings"] = findings
	}
	// No error_class: on the desktop the note of a failed check is free text (a Go or Qt error), with no exception
	// class in front of it, and its first word may be a host.
	if result.Skip != "" {
		fields["skip_reason"] = string(result.Skip)
	}
	fix := cmp.Or(result.Fix, result.UndoneFix)
	if fix != "" {
		fields["fix"] = string(fix)
		if result.UndoneFix != "" {
			fields["fix_undone"] = true
		}
		if result.FixChange != nil {
			fields["fix_change"] = fixChange(*result.FixChange, run.server)
		}
	}
	if len(result.RolledBack) > 0 {
		rolledBack := make([]string, 0, len(result.RolledBack))
		for _, f := range result.RolledBack {
			rolledBack = append(rolledBack, string(f))
		}
		fields["fixes_rolled_back"] = rolledBack
	}
	if result.ElapsedMs > 0 {
		fields["elapsed_ms"] = result.ElapsedMs
	}
	values := connection.Fields{}
	for _, key := range valueKeys {
		value, ok := result.Values[key]
		if !ok || key == repair.ValueDaysLeft && !run.SubscriptionsOwn {
			continue
		}
		values[key] = value
	}
	if len(values) > 0 {
		fields["values"] = values
	}
	if step == repair.Subscription && result.Status != repair.Skipped {
		fields["subscription"] = map[bool]string{true: "own", false: "foreign"}[run.SubscriptionsOwn]
	}
	if summary := result.Servers; summary != nil {
		fields["counts"] = connection.Fields{
			"total": summary.Total, "answering": summary.Answering,
			"whitelist_total": summary.WhitelistTotal, "whitelist_answering": summary.WhitelistAnswering,
			"current_answers": oneIf(summary.CurrentAnswers), "chosen": oneIf(summary.ChosenID > 0),
		}
		if own := ownServers(summary.Delays, run.server); len(own) > 0 {
			fields["own_servers"] = own
		}
	}
	return fields
}

// ownServers are the own servers of a URL test: those that answered first, the fastest first, then the others by
// name; at most MaxOwnServers. A foreign server is never listed (only counted).
func ownServers(delays map[int64]int, server func(int64) connection.Server) []connection.Fields {
	type probe struct {
		name  string
		delay int
	}
	var own []probe
	for id, delay := range delays {
		if s := server(id); s.Own {
			own = append(own, probe{s.Name, delay})
		}
	}
	slices.SortFunc(own, func(a, b probe) int {
		aOK, bOK := a.delay != repair.NoAnswer, b.delay != repair.NoAnswer
		switch {
		case aOK != bOK:
			if aOK {
				return -1
			}
			return 1
		case aOK && a.delay != b.delay:
			return cmp.Compare(a.delay, b.delay)
		}
		return cmp.Compare(a.name, b.name)
	})
	rows := make([]connection.Fields, 0, min(len(own), MaxOwnServers))
	for _, p := range own[:min(len(own), MaxOwnServers)] {
		row := connection.Fields{"name": p.name, "ok": p.delay != repair.NoAnswer}
		if p.delay > 0 {
			row["ms"] = p.delay
		}
		rows = append(rows, row)
	}
	return rows
}

// The settings a desktop fix changes (src/crown/repair/ClientRepairFixes) by the names of the contract's fixtures.
var settingNames = map[string]string{
	"server":             "server",
	"direct_dns":         "direct DNS",
	"remote_dns":         "remote DNS",
	"vpn_mtu":            "MTU",
	"inbound_socks_port": "port",
}

// numberSettings go as the number they are: no secret, and an address rule would read 1400 as a host.
var numberSettings = map[string]bool{"MTU": true, "port": true}

var number = regexp.MustCompile(`^-?\d{1,9}$`)

// settingKey bounds a setting name the client did not map (contract: a short key, never a value).
var settingKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// fixChange is a setting a fix changed: a server by reference, a number as it is, anything else through
// connection.Address (scheme and host when unambiguous, else only set).
func fixChange(change repair.FixChange, server func(int64) connection.Server) connection.Fields {
	setting, known := settingNames[change.Setting]
	if !known {
		setting = "other"
		if settingKey.MatchString(change.Setting) {
			setting = change.Setting
		}
	}
	fields := connection.Fields{"setting": setting}
	switch {
	case setting == "server":
		fields["before"], fields["after"] = serverRef(change.Before, server), serverRef(change.After, server)
	case numberSettings[setting] && number.MatchString(change.Before) && number.MatchString(change.After):
		fields["before"], fields["after"] = change.Before, change.After
	default:
		fields["before"], fields["after"] = connection.Address(change.Before), connection.Address(change.After)
	}
	return fields
}

// serverRef is a server fix's value, a profile id, as a ServerRef: an own server by its name, else foreign.
func serverRef(value string, server func(int64) connection.Server) connection.Server {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return connection.Foreign
	}
	return server(id)
}

// server is run.Server, every server foreign without one.
func (run Run) server(id int64) connection.Server {
	if run.Server == nil || id <= 0 {
		return connection.Foreign
	}
	return run.Server(id)
}

func oneIf(condition bool) int {
	if condition {
		return 1
	}
	return 0
}
