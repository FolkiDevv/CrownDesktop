package desktop

import (
	"context"
	"crypto/sha256"
	"strconv"
	"strings"

	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

type requestOrigin uint8

const (
	confirmedImport requestOrigin = iota + 1
	manualRefresh
	batchRefresh
	scheduledRefresh
	remoteRefresh
)

// Only the worker writes the result. The owner takes it after COMMIT.
// No URL, headers or identity are carried to the renderer or saved.
type requestRun struct {
	addition *importAddition
	problem  *refreshProblem

	origin  requestOrigin
	roster  *refreshRoster
	result  *committedFetch
	refresh *standRefresh
}

type committedFetch struct {
	origin            requestOrigin
	revision, group   int64
	records, settings [sha256.Size]byte
}

// Retain only a comparison value for the effective request. The validated
// fields contain no NULs. A match never supplies an identity or permission.
func (s requestSettings) fingerprint() [sha256.Size]byte {
	fields := []string{s.agent, s.hwid, s.os, s.osVersion, s.model, strconv.FormatBool(s.send)}
	return sha256.Sum256([]byte(strings.Join(fields, "\x00")))
}

// Eligibility describes the Qt subscription rule only. A matching archived
// group still counts. This result cannot register a device or grant consent.
type subscriptionEligibility struct {
	revision  int64
	providers int
	eligible  bool
	last      *committedFetch
}

func (w *profileWindow) beginRequest(plan subscription.Plan, id int64, guard *batchGuard) requestRun {
	run := requestRun{roster: w.batch.roster}
	switch {
	case guard != nil:
		run.origin = batchRefresh
	case id > 0 && w.browser.running == id:
		run.origin = manualRefresh
	case id > 0:
		run.origin = scheduledRefresh
	case plan.Kind == subscription.PlanSubscription:
		run.origin = confirmedImport
	}
	return run
}

func (w *profileWindow) reconcileEligibility(ctx context.Context) {
	r := w.batch.roster
	if r == nil {
		w.lastFetch = nil
		return
	}
	r.eligibility = nil
	groups, ok := w.verifiedSubscriptionGroups(ctx)
	if !ok {
		w.lastFetch = nil
		w.list.requestIdentities = nil
		return
	}
	cfg := telemetry.Std().Config()
	e := &subscriptionEligibility{revision: w.list.generation}
	for _, g := range groups {
		if g.Own {
			continue
		}
		if telemetry.IsOwn(g.URL, cfg.DomainHashes) {
			e.providers++
		}
		if f := w.lastFetch; f != nil && f.revision == e.revision && f.records == r.records && f.group == g.ID && !w.browser.disabled[g.ID] {
			e.last = f
		}
	}
	e.eligible = cfg.Configured() && e.providers > 0
	if f := w.lastFetch; f != nil && f.revision == e.revision && f.records != r.records {
		// The repository was replaced after COMMIT. It may still contain
		// matching providers, but it does not attest to this request.
		w.list.requestIdentities = nil
	}
	w.lastFetch = e.last
	r.eligibility = e
}
