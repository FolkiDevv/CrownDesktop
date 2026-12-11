package api

import (
	"context"

	"ThroneCore/crown/repair"
)

func init() { repairVerdict = RepairVerdictOf }

// RepairVerdictOf answers CrownRepairVerdict: repair.Verdict over the results of a run. not_checked names the steps
// left «не проверено», in the order they run and whatever the kind: the skipped ones the verdict counts in
// Outcome.NotChecked (not those that do not apply to the connection method).
func RepairVerdictOf(_ context.Context, request *RepairVerdictRequest) (*RepairVerdict, error) {
	results, err := parseResults(request.GetResults())
	if err != nil {
		return nil, err
	}
	outcome := repair.Verdict(results)
	verdict := &RepairVerdict{
		Kind:         string(outcome.Kind),
		Cause:        string(outcome.Cause),
		NothingFound: outcome.NothingFound,
	}
	for _, fix := range outcome.Fixes {
		verdict.Fixes = append(verdict.Fixes, &RepairVerdictFix{Step: string(fix.Step), Fix: string(fix.Fix)})
	}
	for _, step := range repair.Order() {
		if r, ok := results[step]; ok && r.Status == repair.Skipped && r.Skip != repair.SkipNotApplicable {
			verdict.NotChecked = append(verdict.NotChecked, string(step))
		}
	}
	return verdict, nil
}
