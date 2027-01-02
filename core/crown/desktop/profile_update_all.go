package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"ThroneCore/crown/subscription"
)

// A confirmation covers this roster only. Keep neither URLs nor identity
// headers here. The worker verifies the exact committed records before fetch
// and again in the write transaction, including on a failed response.
type refreshRoster struct {
	parameters   map[int64]parameterView
	agentDefault [sha256.Size]byte
	eligibility  *subscriptionEligibility
	ids          []int64
	skipped      int
	records      [sha256.Size]byte
}

type batchView struct {
	State     string   `json:"state"`
	Start     string   `json:"start,omitempty"`
	Cancel    string   `json:"cancel,omitempty"`
	Total     int      `json:"total"`
	Skipped   int      `json:"skipped"`
	Updated   int      `json:"updated"`
	Failed    int      `json:"failed"`
	FailedIDs []string `json:"failed_ids,omitempty"`
}

type refreshBatch struct {
	roster    *refreshRoster
	confirmed *refreshRoster
	view      batchView
	revision  int64
}

// A re-read never expands the originally confirmed set. Only the single
// validated import path can advance the record digest for the next item.
func (w *profileWindow) refreshRoster(revision int64, raw []byte, groups []subscription.Group) {
	b := &w.batch
	b.roster = nil
	if b.confirmed == nil {
		b.view = batchView{}
	}
	if revision != w.list.generation || !w.source.supportsSelectors() {
		return
	}
	r := &refreshRoster{records: sha256.Sum256(raw)}
	for i := range groups {
		g := &groups[i]
		if g.Own {
			continue
		}
		if w.browser.disabled[g.ID] || sourceHost(g.Host) == "" || !w.source.library.options.AllowURL(g.URL) {
			r.skipped++
			continue
		}
		r.ids = append(r.ids, g.ID)
	}
	b.roster = r
}

func batchHandle() string {
	var token [8]byte
	rand.Read(token[:])
	return hex.EncodeToString(token[:])
}

func (w *profileWindow) batchView(ready bool) *batchView {
	b := &w.batch
	if b.confirmed != nil {
		v := b.view
		if w.state.Phase == "stopping" {
			v.State, v.Cancel = "stopping", ""
		}
		return &v
	}
	r := b.roster
	if b.revision != w.list.generation {
		b.view = batchView{}
		b.revision = w.list.generation
	}
	if b.view.State == "interrupted" {
		v := b.view
		return &v
	}
	if r == nil || w.browser.unavailable {
		b.view = batchView{}
		return &batchView{State: "unavailable"}
	}
	if len(r.ids) == 0 {
		b.view = batchView{}
		return &batchView{State: "empty", Skipped: r.skipped}
	}
	if !ready || w.routeJob != nil || w.startupPending || w.startupDone != nil || w.state.Error == "restore_required" {
		b.view.Start = ""
		return &batchView{State: "busy", Total: len(r.ids), Skipped: r.skipped}
	}
	if b.view.State == "" {
		b.view = batchView{State: "ready", Total: len(r.ids), Skipped: r.skipped}
	}
	if b.view.Start == "" {
		b.view.Start = batchHandle()
	}
	v := b.view
	return &v
}

func (w *profileWindow) batchCommand(ctx context.Context, c cardChange, v *batchView) {
	if !w.state.Visible || c.ID == "" || c.Name != "" || v == nil {
		return
	}
	b := &w.batch
	switch c.Action {
	case "refresh_all":
		if c.ID != v.Start || b.confirmed != nil || b.roster == nil {
			return
		}
		b.confirmed = b.roster
		b.view = batchView{State: "running", Total: v.Total, Skipped: v.Skipped, Cancel: batchHandle()}
		w.nextBatchItem(ctx)
	case "cancel_all":
		if c.ID == v.Cancel && b.confirmed != nil && w.importCancel != nil {
			w.state.Phase = "stopping"
			w.importCancel()
		}
	}
}

// The shared import slot excludes automatic refresh, selection and other
// mutations. Run one bounded worker at a time and publish every commit on
// the owner loop before the next fetch. No retry or new consent is inferred.
func (w *profileWindow) nextBatchItem(ctx context.Context) {
	b := &w.batch
	id := b.confirmed.ids[b.view.Updated+b.view.Failed]
	w.startImport(ctx, subscription.Plan{}, id, &batchGuard{records: b.roster.records})
}

type batchGuard struct{ records [sha256.Size]byte }

func (w *profileWindow) finishBatchItem(ctx context.Context, r importResult, stopping bool) {
	b := &w.batch
	v := &b.view
	if r.err == nil {
		id := b.confirmed.ids[v.Updated+v.Failed]
		if r.notice == "" {
			v.Updated++
		} else {
			v.Failed++
			// A quoted handle and delimiter need 19 bytes. Keep exact counts
			// even when the optional list alone would exceed one protocol line.
			if v.Failed <= jsonLimit/19 {
				v.FailedIDs = append(v.FailedIDs, sourceCard(id))
			} else {
				v.FailedIDs = nil
			}
		}
		b.revision = w.list.generation
		w.scheduleRefresh(ctx)
	}
	switch {
	case stopping || ctx.Err() != nil:
		v.State = "cancelled"
	case r.err != nil || r.cancelled || r.batch == nil || b.roster == nil || b.roster.records != r.batch.records ||
		!slices.Equal(b.confirmed.ids, b.roster.ids) || b.confirmed.skipped != b.roster.skipped:
		v.State = "interrupted"
	case v.Updated+v.Failed < v.Total:
		w.nextBatchItem(ctx)
		return
	case v.Failed == 0:
		v.State = "updated"
	case v.Updated == 0:
		v.State = "failed"
	default:
		v.State = "partial"
	}
	v.Cancel = ""
	b.confirmed = nil
}

// The normal fetcher retains its configured deadline (30s by default).
// Also bound the complete item including reads, reconciliation and write.
func (src ProfileSource) batchTimeout() time.Duration {
	return max(subscription.DefaultTimeout, src.library.options.Fetcher.Timeout) + 15*time.Second
}
