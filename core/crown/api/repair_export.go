package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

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
	if err := checkRedactionLists(request); err != nil {
		return nil, err
	}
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
	redactor := newReportRedactor(request.GetServers(), request.GetSubscriptions(), request.GetSecrets())
	archive, err := report.Archive(in, redactor)
	if err == nil {
		err = redactor.Err()
	}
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

// The most values a request may list and their total size (with the escaped forms): they bound the cleaning's trie (its walk is bounded by
// redactionBudget). A request over them is refused, never cleaned in part.
const (
	maxRedactionValues = 20000
	maxRedactionBytes  = 256 << 10
)

func checkRedactionLists(request *RepairExportRequest) error {
	count, total := 0, 0
	for _, list := range [][]string{request.GetServers(), request.GetSubscriptions(), request.GetSecrets()} {
		count += len(list)
		for _, value := range list {
			// The trie also holds the value's JSON-escaped forms, up to 6 times longer.
			escaped, _ := json.Marshal(value)
			total += len(value) + len(escaped)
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
