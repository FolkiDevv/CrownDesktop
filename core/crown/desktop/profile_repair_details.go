package desktop

import (
	"maps"
	"slices"
	"time"

	"ThroneCore/crown/repair"
)

type repairDetails struct {
	Enabled bool                            `json:"enabled"`
	Live    bool                            `json:"live"`
	Probe   bool                            `json:"probe"`
	Current repair.Step                     `json:"current,omitempty"`
	Checks  map[repair.Step]repairCheckView `json:"checks,omitempty"`
}

type repairCheckView struct {
	Status   repair.Status    `json:"status"`
	Skip     repair.Skip      `json:"skip,omitempty"`
	Findings []repair.Finding `json:"findings,omitempty"`
	Latency  *int64           `json:"latency,omitempty"`
}

func (w *profileWindow) canRepair() bool {
	if !w.state.Visible || w.source.systemDir == "" || w.source.library == nil || w.list.port == 0 ||
		w.repaired != nil || w.choiceDone != nil || w.pending != nil || w.importDone != nil ||
		w.routeJob != nil || w.restoreRequired() || w.protectionIssue == "guard_lost" || w.protectionIssue == "blocked" {
		return false
	}
	return w.cancel == nil || w.state.Phase == "connected"
}

func (w *profileWindow) repairDetails() *repairDetails {
	if w.list.port == 0 {
		return nil
	}
	d := &repairDetails{Enabled: w.canRepair(), Live: w.cancel != nil, Probe: w.cancel != nil && w.probes != nil, Current: w.result.current}
	if len(w.result.checks) != 0 {
		d.Checks = make(map[repair.Step]repairCheckView, len(w.result.checks))
		for step, result := range w.result.checks {
			v := repairCheckView{Status: result.Status, Skip: result.Skip, Findings: result.Findings}
			if latency, ok := result.Values[repair.ValueLatencyMs]; ok && step == repair.SitesVPN {
				v.Latency = &latency
			}
			d.Checks[step] = v
		}
	}
	return d
}

type repairProgress struct {
	stage   string
	current repair.Step
	checks  repair.Results
}

func (w *profileWindow) applyRepairProgress(p repairProgress) {
	w.result.view.Status = p.stage
	w.result.current = p.current
	w.result.checks = p.checks
}

// Inspect only the last committed provider data, without refreshing it or
// retaining any source identifiers. Match DesktopRepairChecks::subscription.
func (b *sourceBrowser) subscriptionCheck(now time.Time) repair.StepResult {
	if b.unavailable {
		return repair.NotChecked(repair.SkipError)
	}
	found := map[repair.Finding]bool{}
	any := false
	for _, s := range b.items {
		if b.disabled[s.group] {
			continue
		}
		any = true
		switch s.expiryNotice(now) {
		case "expired":
			found[repair.FindingSubscriptionExpired] = true
		case "expiring":
			found[repair.FindingSubscriptionEndsSoon] = true
		}
		switch s.trafficNotice() {
		case "exhausted":
			found[repair.FindingTrafficExhausted] = true
		case "low":
			found[repair.FindingTrafficLow] = true
		}
		if s.records == 0 {
			found[repair.FindingSubscriptionEmpty] = true
		}
	}
	if !any {
		return repair.NotChecked(repair.SkipNoSubscription)
	}
	r := repair.Ok(slices.Sorted(maps.Keys(found))...)
	switch {
	case found[repair.FindingSubscriptionExpired] || found[repair.FindingSubscriptionEmpty] || found[repair.FindingTrafficExhausted]:
		r.Status = repair.Fail
	case len(found) > 0:
		r.Status = repair.Warn
	}
	return r
}
