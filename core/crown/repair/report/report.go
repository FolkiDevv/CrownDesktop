// Package report builds the «Починка» report (design.md D8, connection-repair «Экспорт отчёта»): report.json for
// tools and report.txt for a person, with every check in its order, its result, the explanation, the start and the
// time it took, the fixes and the verdict, and the archive of the report with the client's log and config.
//
// It ports S/repair/RepairReport.kt and the archive of S/repair/RepairReportExport.kt of FolkiDevv/Crown. The
// explanations are in English: the report goes to a specialist, whatever the language of the app. No network, no
// disk: everything comes from the caller, and the archive is cleaned by the caller's Redactor.
package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"ThroneCore/crown/repair"
)

// Format is the version of report.json.
const Format = 1

// Device is what the report says about the computer and the app.
type Device struct {
	// OS: windows, linux, darwin…; OSVersion: its version as the client reads it.
	OS        string
	OSVersion string
	App       string
	// Build: the build kind (release, preview, debug…).
	Build string
	// Core: the core's versions.
	Core string
	// Network: the kind of the physical network (ethernet, wifi…; "none" without one).
	Network string
	// State: other state, one line each and no addresses (the connection method, the port, the traffic mode…).
	State map[string]string
}

// stateKeys are the keys of Device.State in a stable order.
func (d Device) stateKeys() []string {
	keys := make([]string, 0, len(d.State))
	for key := range d.State {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// The JSON of report.json. Its field order is the order of the struct (Go's maps would sort the keys).
type jsonReport struct {
	Format  int          `json:"format"`
	Created string       `json:"created"`
	Verdict jsonVerdict  `json:"verdict"`
	Device  orderedMap   `json:"device"`
	Steps   []jsonStep   `json:"steps"`
	Fixes   []jsonFixRef `json:"fixes"`
}

type jsonVerdict struct {
	Kind         string `json:"kind"`
	Cause        string `json:"cause,omitempty"`
	NothingFound *bool  `json:"nothing_found,omitempty"`
	NotChecked   *bool  `json:"not_checked,omitempty"`
	Text         string `json:"text"`
}

type jsonStep struct {
	Step        string           `json:"step"`
	Status      string           `json:"status"`
	Explanation string           `json:"explanation,omitempty"`
	Findings    []string         `json:"findings,omitempty"`
	SkipReason  string           `json:"skip_reason,omitempty"`
	Fix         string           `json:"fix,omitempty"`
	FixUndone   string           `json:"fix_undone,omitempty"`
	FixChange   *jsonChange      `json:"fix_change,omitempty"`
	RolledBack  []string         `json:"rolled_back,omitempty"`
	Values      map[string]int64 `json:"values,omitempty"`
	Servers     *jsonServers     `json:"servers,omitempty"`
	Note        string           `json:"note,omitempty"`
	Started     string           `json:"started,omitempty"`
	ElapsedMs   *int64           `json:"elapsed_ms,omitempty"`
}

type jsonChange struct {
	Setting string `json:"setting"`
	Before  string `json:"before"`
	After   string `json:"after"`
}

type jsonServers struct {
	Total              int  `json:"total"`
	Answering          int  `json:"answering"`
	WhitelistTotal     int  `json:"whitelist_total"`
	WhitelistAnswering int  `json:"whitelist_answering"`
	CurrentAnswers     bool `json:"current_answers"`
	// Chosen: a server for the checks through the VPN was chosen; its id stays out of the report.
	Chosen bool `json:"chosen"`
}

type jsonFixRef struct {
	Step   string      `json:"step"`
	Fix    string      `json:"fix"`
	Change *jsonChange `json:"change,omitempty"`
}

// orderedMap is a JSON object with its keys in the given order.
type orderedMap struct {
	keys   []string
	values map[string]string
}

func (m orderedMap) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, key := range m.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := marshal(key)
		if err != nil {
			return nil, err
		}
		v, err := marshal(m.values[key])
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// marshal is json.Marshal without the HTML escaping: the labels of the cleaning (<server-1>) stay readable.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// JSON is report.json: verdict nil is a run stopped before the end (it has no verdict).
func JSON(results repair.Results, verdict *repair.Outcome, device Device, createdAt int64) string {
	deviceJSON := orderedMap{
		keys: []string{"os", "os_version", "app", "build", "core", "network"},
		values: map[string]string{
			"os": device.OS, "os_version": device.OSVersion, "app": device.App, "build": device.Build,
			"core": device.Core, "network": device.Network,
		},
	}
	for _, key := range device.stateKeys() {
		if _, taken := deviceJSON.values[key]; taken {
			continue
		}
		deviceJSON.keys = append(deviceJSON.keys, key)
		deviceJSON.values[key] = device.State[key]
	}
	report := jsonReport{
		Format:  Format,
		Created: iso(createdAt),
		Verdict: verdictJSON(verdict),
		Device:  deviceJSON,
		Steps:   []jsonStep{},
		Fixes:   []jsonFixRef{},
	}
	for _, step := range repair.Order() {
		result, ok := results[step]
		item := jsonStep{Step: string(step)}
		if !ok {
			item.Status = "not_run"
			report.Steps = append(report.Steps, item)
			continue
		}
		elapsed := result.ElapsedMs
		item.Status = string(result.Status)
		item.Explanation = Explain(step, result)
		item.Findings = keys(result.Findings)
		if result.Status == repair.Skipped || result.Skip != "" {
			item.SkipReason = string(result.Skip)
		}
		item.Fix = string(result.Fix)
		item.FixUndone = string(result.UndoneFix)
		item.FixChange = changeJSON(result.FixChange)
		item.RolledBack = keys(result.RolledBack)
		if len(result.Values) > 0 {
			item.Values = result.Values
		}
		if s := result.Servers; s != nil {
			item.Servers = &jsonServers{
				Total: s.Total, Answering: s.Answering, WhitelistTotal: s.WhitelistTotal,
				WhitelistAnswering: s.WhitelistAnswering, CurrentAnswers: s.CurrentAnswers, Chosen: s.ChosenID != 0,
			}
		}
		item.Note = result.Note
		if result.StartedAtMs > 0 {
			item.Started = iso(result.StartedAtMs)
		}
		item.ElapsedMs = &elapsed
		report.Steps = append(report.Steps, item)
	}
	for _, f := range fixes(results, verdict) {
		report.Fixes = append(report.Fixes, jsonFixRef{
			Step: string(f.Step), Fix: string(f.Fix), Change: changeJSON(results[f.Step].FixChange),
		})
	}
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		// Nothing in the report can fail to encode: strings, numbers and booleans only.
		panic(err)
	}
	return b.String()
}

// Text is report.txt; notes (the cut of the log…) go to a section of their own.
func Text(results repair.Results, verdict *repair.Outcome, device Device, createdAt int64, notes ...string) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("===== Crown «Починка» (connection repair) report =====")
	line("created   : %s", iso(createdAt))
	line("verdict   : %s", verdictLine(verdict))
	line("os        : %s %s", device.OS, device.OSVersion)
	line("app       : %s, %s", device.App, device.Build)
	line("core      : %s", device.Core)
	line("network   : %s", device.Network)
	for _, key := range device.stateKeys() {
		line("%-10s: %s", key, device.State[key])
	}
	line("")
	line("===== checks =====")
	for i, step := range repair.Order() {
		result, ok := results[step]
		status := "not run"
		if ok {
			status = string(result.Status)
		}
		fmt.Fprintf(&b, "%d. %s: %s", i+1, step, status)
		if ok {
			if result.StartedAtMs > 0 {
				fmt.Fprintf(&b, ", started %s", clock(result.StartedAtMs))
			}
			fmt.Fprintf(&b, ", %d ms", result.ElapsedMs)
		}
		line("")
		if !ok {
			continue
		}
		line("   %s", Explain(step, result))
		if result.Fix != "" {
			line("   fixed: %s%s", fixText(result.Fix), changeText(result.FixChange))
		}
		if result.UndoneFix != "" {
			line("   fix undone (the run was stopped): %s%s", fixText(result.UndoneFix), changeText(result.FixChange))
		}
		if len(result.RolledBack) > 0 {
			texts := make([]string, len(result.RolledBack))
			for i, fix := range result.RolledBack {
				texts[i] = fixText(fix)
			}
			line("   tried and put back: %s", strings.Join(texts, "; "))
		}
		if result.Note != "" {
			line("   note: %s", result.Note)
		}
	}
	line("")
	line("===== fixes =====")
	all := fixes(results, verdict)
	if len(all) == 0 {
		line("none")
	}
	for _, f := range all {
		line("%s: %s%s", f.Step, fixText(f.Fix), changeText(results[f.Step].FixChange))
	}
	if len(notes) > 0 {
		line("")
		line("===== notes =====")
		for _, note := range notes {
			line("%s", note)
		}
	}
	return b.String()
}

func changeJSON(change *repair.FixChange) *jsonChange {
	if change == nil {
		return nil
	}
	return &jsonChange{Setting: change.Setting, Before: change.Before, After: change.After}
}

// changeText is "(server was 67, now 21)": no "key: value" form, which a log cleaning could take for a server
// address and hide.
func changeText(change *repair.FixChange) string {
	if change == nil {
		return ""
	}
	return fmt.Sprintf(" (%s was %s, now %s)", change.Setting, change.Before, change.After)
}

// fixes are the verdict's fixes, or for a stopped run the fixes of the results, in the order of the checks.
func fixes(results repair.Results, verdict *repair.Outcome) []repair.StepFix {
	if verdict != nil {
		return verdict.Fixes
	}
	var all []repair.StepFix
	for _, step := range repair.Order() {
		if r, ok := results[step]; ok && r.Fix != "" {
			all = append(all, repair.StepFix{Step: step, Fix: r.Fix})
		}
	}
	return all
}

func verdictJSON(verdict *repair.Outcome) jsonVerdict {
	v := jsonVerdict{Text: verdictLine(verdict)}
	switch {
	case verdict == nil:
		v.Kind = "stopped"
	case verdict.Kind == repair.KindCauseFound:
		v.Kind, v.Cause = string(verdict.Kind), string(verdict.Cause)
	case verdict.Kind == repair.KindUnknown:
		nothingFound, notChecked := verdict.NothingFound, verdict.NotChecked
		v.Kind, v.NothingFound, v.NotChecked = string(verdict.Kind), &nothingFound, &notChecked
	default:
		v.Kind = string(verdict.Kind)
	}
	return v
}

func verdictLine(verdict *repair.Outcome) string {
	switch {
	case verdict == nil:
		return "none: the run was stopped before the end"
	case verdict.Kind == repair.KindFixed:
		return "fixed by the app"
	case verdict.Kind == repair.KindCauseFound:
		return "cause found: " + causeText(verdict.Cause)
	case !verdict.NothingFound:
		return "cause unknown: a check failed that no known cause explains"
	case verdict.NotChecked:
		return "cause unknown: the checks that ran found no problem, some did not run"
	default:
		return "cause unknown: no check found a problem"
	}
}

var causeTexts = map[repair.Cause]string{
	repair.CauseClock:                 "the clock of the computer is off",
	repair.CauseNoInternet:            "no internet without the VPN",
	repair.CauseOtherVPN:              "another VPN, TUN adapter or proxy client is active",
	repair.CauseServiceDown:           "the TUN service is missing or stopped",
	repair.CausePortBusy:              "Crown's port is taken by another program",
	repair.CauseFirewall:              "a firewall rule blocks Crown's core",
	repair.CauseSubscriptionEnded:     "the subscription ended (term or traffic)",
	repair.CauseSubscriptionEmpty:     "the subscription has no servers",
	repair.CauseNoServers:             "no servers added",
	repair.CauseWhitelistsNoServers:   "whitelists in the network, no servers for whitelists",
	repair.CauseWhitelistsServersDown: "whitelists in the network, the servers for whitelists do not answer",
	repair.CauseAllServersDown:        "no server answers",
	repair.CauseCurrentServerDown:     "the current server does not answer, others do",
}

func causeText(cause repair.Cause) string { return textOr(causeTexts, cause) }

var fixTexts = map[repair.Fix]string{
	repair.FixSwitchedServer:       "switched to a working server",
	repair.FixDirectDNSWhitelisted: "direct DNS changed to a whitelisted one",
	repair.FixVPNDNSAlternative:    "DNS through the VPN changed to an alternative",
	repair.FixSubscriptionUpdated:  "subscription updated",
	repair.FixMTULowered:           "MTU lowered to 1280",
	repair.FixServiceStarted:       "the TUN service started",
	repair.FixStaleProxyCleared:    "the system proxy to a closed local port turned off",
	repair.FixPortChanged:          "Crown's port changed to a free one",
}

func fixText(fix repair.Fix) string { return textOr(fixTexts, fix) }

var findingTexts = map[repair.Finding]string{
	repair.FindingNoNetwork:            "no network connection",
	repair.FindingNothingAnswers:       "connected to a network, but nothing answers",
	repair.FindingWhitelistsFound:      "whitelists in the network: only allowed sites open",
	repair.FindingNoWhitelists:         "no whitelists in the network",
	repair.FindingClockOff:             "the clock of the computer is off by more than a minute",
	repair.FindingOtherVPN:             "another app's VPN is active",
	repair.FindingOtherTUN:             "another TUN or VPN adapter is active",
	repair.FindingOtherClient:          "Throne or another Crown is running",
	repair.FindingForeignProxy:         "the system proxy is another app's",
	repair.FindingStaleProxy:           "the system proxy points at a local port nobody listens on",
	repair.FindingPortBusy:             "Crown's port is taken by another program",
	repair.FindingServiceMissing:       "the TUN service is not installed",
	repair.FindingServiceStopped:       "the TUN service is stopped",
	repair.FindingFirewallBlock:        "a firewall rule blocks Crown's core",
	repair.FindingDNSNoAnswer:          "the direct DNS server does not answer",
	repair.FindingSubscriptionExpired:  "the subscription has expired",
	repair.FindingTrafficExhausted:     "the subscription traffic is used up",
	repair.FindingSubscriptionEmpty:    "the subscription has no servers",
	repair.FindingSubscriptionEndsSoon: "the subscription ends soon",
	repair.FindingTrafficLow:           "little subscription traffic left",
	repair.FindingNoServers:            "no servers added",
	repair.FindingNoServerAnswers:      "no server answers",
	repair.FindingCurrentServerDown:    "the current server does not answer",
	repair.FindingVPNDNSNoAnswer:       "DNS through the VPN does not answer",
	repair.FindingVPNSitesDown:         "sites do not open through the VPN",
	repair.FindingRUSitesDown:          "Russian sites do not open directly",
}

var skipTexts = map[repair.Skip]string{
	repair.SkipNoInternet:      "no internet",
	repair.SkipNoWorkingServer: "no working server",
	repair.SkipOtherVPN:        "another VPN or proxy client is active",
	repair.SkipVPNOff:          "the VPN is off",
	repair.SkipVPNStartFailed:  "the VPN started for the checks did not connect",
	repair.SkipNoSubscription:  "no subscription",
	repair.SkipUnsupportedDNS:  "the DNS server kind is not supported by the check",
	repair.SkipNoTimeSource:    "no trusted host told the time",
	repair.SkipTestsBusy:       "another test was running",
	repair.SkipTimedOut:        "timed out",
	repair.SkipError:           "the check failed unexpectedly",
	repair.SkipStopped:         "stopped by the user",
	repair.SkipNotApplicable:   "does not apply to the connection method",
	repair.SkipUnsupportedOS:   "not available on this OS",
	repair.SkipServiceDown:     "the TUN service does not work",
	repair.SkipPortBusy:        "Crown's port is taken by another program",
}

func skipText(reason repair.Skip) string {
	if reason == "" {
		return skipTexts[repair.SkipError]
	}
	return textOr(skipTexts, reason)
}

// textOr is the text of a key, or the key itself for one this version does not know (a newer client).
func textOr[K ~string](texts map[K]string, key K) string {
	if text, ok := texts[key]; ok {
		return text
	}
	return string(key)
}

// Explain is one line on what a check found: the findings, the numbers, or why it was not done.
func Explain(step repair.Step, result repair.StepResult) string {
	if result.Status == repair.Skipped {
		return "not checked: " + skipText(result.Skip)
	}
	var parts []string
	for _, finding := range result.Findings {
		parts = append(parts, textOr(findingTexts, finding))
	}
	values := result.Values
	switch step {
	case repair.Internet, repair.RUDirect:
		if asked, ok := values[repair.ValueAsked]; ok {
			parts = append(parts, fmt.Sprintf("%d of %d addresses answered", values[repair.ValueReached], asked))
		}
	case repair.Clock:
		if offset, ok := values[repair.ValueClockOffsetS]; ok {
			parts = append(parts, fmt.Sprintf("computer clock minus reference: %d s", offset))
		}
	case repair.Subscription:
		if days, ok := values[repair.ValueDaysLeft]; ok {
			parts = append(parts, fmt.Sprintf("%d days left", days))
		}
	case repair.SitesVPN:
		if latency, ok := values[repair.ValueLatencyMs]; ok {
			parts = append(parts, fmt.Sprintf("delay %d ms", latency))
		}
	case repair.Servers:
		if s := result.Servers; s != nil {
			parts = append(parts, fmt.Sprintf("%d of %d servers answer", s.Answering, s.Total))
			if s.WhitelistTotal > 0 {
				parts = append(parts, fmt.Sprintf("%d of %d servers for whitelists answer", s.WhitelistAnswering, s.WhitelistTotal))
			}
			switch {
			case s.ChosenID == 0:
				parts = append(parts, "no server for the checks through the VPN")
			case s.CurrentAnswers:
				parts = append(parts, "the current server is used for the checks through the VPN")
			default:
				parts = append(parts, "another answering server is used for the checks through the VPN")
			}
		}
	}
	if len(parts) == 0 {
		if result.Status == repair.Fail {
			return "failed"
		}
		return "no problem found"
	}
	return strings.Join(parts, "; ")
}

func keys[K ~string](all []K) []string {
	if len(all) == 0 {
		return nil
	}
	out := make([]string, len(all))
	for i, k := range all {
		out[i] = string(k)
	}
	return out
}

func iso(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z") }

func clock(ms int64) string { return time.UnixMilli(ms).UTC().Format("15:04:05.000Z") }
