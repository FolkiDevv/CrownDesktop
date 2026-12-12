package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ThroneCore/crown/redact"
	"ThroneCore/crown/repair"
	"ThroneCore/crown/repair/report"
)

func init() { repairExport = exportRepair }

// exportRepair answers CrownRepairExport: the report of a run as a zip of report.txt, report.json, core.log and
// config.json, built only from the request and cleaned of the request's servers, subscriptions and secrets. The
// client saves it; nothing is sent anywhere.
func exportRepair(_ context.Context, request *RepairExportRequest) (*RepairExportResponse, error) {
	if request == nil {
		return nil, errors.New("repair export: no request")
	}
	if err := checkRedactionLists(request.GetServers(), request.GetSubscriptions(), request.GetSecrets()); err != nil {
		return nil, err
	}
	if err := checkProfiles(request); err != nil {
		return nil, err
	}
	servers, secrets := profileValues(request)
	createdAt := request.GetCreatedAtMs()
	if createdAt <= 0 {
		createdAt = time.Now().UnixMilli()
	}
	in := report.Input{
		Results:   resultsFromProto(request.GetResults()),
		Verdict:   verdictFromProto(request.GetVerdict()),
		Device:    deviceFromProto(request.GetDevice()),
		Log:       request.GetLog(),
		Config:    request.GetConfig(),
		CreatedAt: createdAt,
	}
	// One redactor for the whole archive: a name has one label in every file. No named servers and no other
	// profiles' names: every server is numbered, as in the «Починка» export of Crown.
	redactor := redact.New(servers, request.GetSubscriptions(), secrets, nil, nil)
	archive, err := report.Archive(in, redactor)
	if err != nil {
		return nil, err
	}
	return &RepairExportResponse{Archive: archive, FileName: report.FileName(createdAt)}, nil
}

// resultsFromProto are the results by step; a step this core does not know is left out (the report lists the plan's
// steps), and a key it does not know is kept as it came.
func resultsFromProto(results []*RepairStepResult) repair.Results {
	out := repair.Results{}
	for _, r := range results {
		step, err := repair.ParseStep(r.GetStep())
		if err != nil {
			continue
		}
		result := repair.StepResult{
			Status:      repair.Status(r.GetStatus()),
			Findings:    typed[repair.Finding](r.GetFindings()),
			Skip:        repair.Skip(r.GetSkip()),
			Fix:         repair.Fix(r.GetFix()),
			UndoneFix:   repair.Fix(r.GetUndoneFix()),
			RolledBack:  typed[repair.Fix](r.GetRolledBack()),
			Values:      r.GetValues(),
			Note:        r.GetNote(),
			StartedAtMs: r.GetStartedAtMs(),
			ElapsedMs:   r.GetElapsedMs(),
		}
		if c := r.GetFixChange(); c != nil {
			result.FixChange = &repair.FixChange{Setting: c.GetSetting(), Before: c.GetBefore(), After: c.GetAfter()}
		}
		if s := r.GetServers(); s != nil {
			result.Servers = &repair.ServersSummary{
				Total: int(s.GetTotal()), Answering: int(s.GetAnswering()), WhitelistTotal: int(s.GetWhitelistTotal()),
				WhitelistAnswering: int(s.GetWhitelistAnswering()), ChosenID: s.GetChosenId(),
				CurrentAnswers: s.GetCurrentAnswers(),
			}
		}
		out[step] = result
	}
	return out
}

// verdictFromProto is nil for a run stopped before the end.
func verdictFromProto(v *RepairVerdict) *repair.Outcome {
	// A client that always fills the message sends an empty one for a stopped run.
	if v.GetKind() == "" {
		return nil
	}
	outcome := &repair.Outcome{
		Kind:         repair.Kind(v.GetKind()),
		Cause:        repair.Cause(v.GetCause()),
		NothingFound: v.GetNothingFound(),
		NotChecked:   len(v.GetNotChecked()) > 0,
	}
	for _, f := range v.GetFixes() {
		outcome.Fixes = append(outcome.Fixes, repair.StepFix{Step: repair.Step(f.GetStep()), Fix: repair.Fix(f.GetFix())})
	}
	return outcome
}

func deviceFromProto(d *RepairDevice) report.Device {
	return report.Device{
		OS: d.GetOs(), OSVersion: d.GetOsVersion(), App: d.GetApp(), Build: d.GetBuild(), Core: d.GetCore(),
		Network: d.GetNetwork(), State: d.GetState(),
	}
}

func typed[K ~string](keys []string) []K {
	if len(keys) == 0 {
		return nil
	}
	out := make([]K, len(keys))
	for i, k := range keys {
		out[i] = K(k)
	}
	return out
}

// The most values a request may list and their total size: they bound the redactor's work over up to 10 MB of
// text. A request over them is refused, never cleaned in part.
const (
	maxRedactionValues = 20000
	maxRedactionBytes  = 1 << 20
)

// profileValues are the request's servers and secrets followed by the server names and the secret values of its
// profiles (RepairReportExport.redactor of FolkiDevv/Crown) and of the config's outbounds, each value once. The config
// is the one of the last Start, the earlier configs those of the Starts before it within the log: a profile deleted or
// changed since then is no longer among the profiles, yet its server and credentials are still in the config and in
// the log.
func profileValues(request *RepairExportRequest) (servers, secrets []string) {
	var serverSet, secretSet orderedValues
	serverSet.add(request.GetServers()...)
	secretSet.add(request.GetSecrets()...)
	for _, p := range request.GetProfiles() {
		serverSet.add(redact.ServerNames(p.GetServer(), p.GetOutbound())...)
		secretSet.add(redact.SecretValues(p.GetOutbound())...)
	}
	for _, config := range append([]string{request.GetConfig()}, request.GetEarlierConfigs()...) {
		names, values := configValues(config)
		serverSet.add(names...)
		secretSet.add(values...)
	}
	return serverSet.list, secretSet.list
}

// configValues are the server names and the secret values of a sing-box config's outbounds and endpoints, read as a
// Custom profile's full config is: its DNS, route and inbounds are not walked. A name that is the tag of one of its DNS
// servers is not a server: an outbound's `domain_resolver` names the DNS server "dns-direct" under a "server" key.
func configValues(config string) (servers, secrets []string) {
	if config == "" {
		return nil, nil
	}
	wrapped, err := json.Marshal(map[string]string{"config": config})
	if err != nil {
		return nil, nil
	}
	var parsed struct {
		DNS struct {
			Servers []struct {
				Tag string `json:"tag"`
			} `json:"servers"`
		} `json:"dns"`
	}
	dnsTags := map[string]bool{}
	if json.Unmarshal([]byte(config), &parsed) == nil {
		for _, s := range parsed.DNS.Servers {
			dnsTags[strings.ToLower(strings.TrimSpace(s.Tag))] = true
		}
	}
	for _, name := range redact.ServerNames("", string(wrapped)) {
		if !dnsTags[name] {
			servers = append(servers, name)
		}
	}
	return servers, redact.SecretValues(string(wrapped))
}

// orderedValues keeps each value once, in the order first added.
type orderedValues struct {
	list []string
	seen map[string]bool
}

func (o *orderedValues) add(values ...string) {
	if o.seen == nil {
		o.seen = map[string]bool{}
	}
	for _, v := range values {
		if !o.seen[v] {
			o.seen[v] = true
			o.list = append(o.list, v)
		}
	}
}

// The most profiles and earlier configs a request may carry and their total size: they bound the parsing and the
// values taken from them, which the limits of the explicit lists (maxRedactionValues) do not count: a subscription of
// thousands of servers still gets its report. A request over them is refused, never cleaned in part. The config of
// the last Start is read for values up to maxProfilesBytes too (the archive leaves out one over report.MaxConfig, the
// log stays and still needs its values).
const (
	maxProfiles       = 20000
	maxEarlierConfigs = 32
	maxProfilesBytes  = 32 << 20
)

func checkProfiles(request *RepairExportRequest) error {
	profiles, earlier := request.GetProfiles(), request.GetEarlierConfigs()
	if len(profiles) > maxProfiles {
		return fmt.Errorf("repair export: %d profiles, more than %d", len(profiles), maxProfiles)
	}
	if len(earlier) > maxEarlierConfigs {
		return fmt.Errorf("repair export: %d earlier configs, more than %d", len(earlier), maxEarlierConfigs)
	}
	total := 0
	for _, p := range profiles {
		total += len(p.GetServer()) + len(p.GetOutbound())
	}
	for _, config := range earlier {
		total += len(config)
	}
	if total > maxProfilesBytes {
		return fmt.Errorf("repair export: %d bytes of profiles and earlier configs, more than %d", total, maxProfilesBytes)
	}
	if len(request.GetConfig()) > maxProfilesBytes {
		return fmt.Errorf("repair export: a config of %d bytes, more than %d", len(request.GetConfig()), maxProfilesBytes)
	}
	return nil
}

func checkRedactionLists(lists ...[]string) error {
	count, total := 0, 0
	for _, list := range lists {
		count += len(list)
		for _, value := range list {
			total += len(value)
		}
	}
	if count > maxRedactionValues {
		return fmt.Errorf("repair export: %d values to hide, more than %d", count, maxRedactionValues)
	}
	if total > maxRedactionBytes {
		return fmt.Errorf("repair export: %d bytes of values to hide, more than %d", total, maxRedactionBytes)
	}
	return nil
}
