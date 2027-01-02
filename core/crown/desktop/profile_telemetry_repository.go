package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"slices"
	"time"

	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

// Read only the private desktop repository. An archive bit or missing row
// cannot supply consent. The policy's independent decision and the accepted
// request are joined by peerRoster after this read, outside the transaction.
func (w *profileWindow) committedPeerGroups() ([]subscription.Group, bool) {
	p, l := w.peer, w.source.library
	if p == nil || p.ctx.Err() != nil || !w.source.supportsSelectors() || w.source.DB == nil ||
		l.telemetryStand != nil || l.options.allowPlan != nil || l.options.AllowURL == nil ||
		w.importDone != nil || w.choiceDone != nil || w.repaired != nil || w.cancel != nil || w.finished != nil {
		return nil, false
	}
	cfg := telemetry.Std().Config()
	if !p.policy.permits(cfg) || !l.peer.permits(cfg) || l.peer.pin != p.policy.pin || l.peer.device != p.policy.device || !slices.Equal(cfg.DomainHashes, p.hashes) {
		return nil, false
	}

	return w.verifiedSubscriptionGroups(p.ctx)
}

// Both local classification and the peer consume the same verified projection.
// Peer permissions are checked separately before any registration.
func (w *profileWindow) verifiedSubscriptionGroups(parent context.Context) ([]subscription.Group, bool) {
	if w.batch.roster == nil || w.browser.unavailable || w.browser.disabled == nil {
		return nil, false
	}
	// Recheck the same commit used by the source browser. A second read
	// also covers changes during the asynchronous image and PID checks.
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	tx, err := w.source.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, false
	}
	defer tx.Rollback()
	var revision int64
	var prefs, raw []byte
	var state subscription.State
	if tx.QueryRowContext(ctx, readLibrary).Scan(&revision, &prefs, &raw) != nil ||
		revision != w.list.generation || sha256.Sum256(prefs) != w.list.settings ||
		sha256.Sum256(raw) != w.batch.roster.records || json.Unmarshal(raw, &state) != nil || !validLibrary(state) {
		return nil, false
	}
	// Check the whole projection, including the absence of an extra URL
	// omitted from the records. Never retain a second copy of the URLs.
	pending := make(map[int64]string, len(state.Groups))
	for _, g := range state.Groups {
		pending[g.ID] = g.URL
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,url,archive FROM groups")
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var rawURL string
		var archive int
		if rows.Scan(&id, &rawURL, &archive) != nil || (archive != 0 && archive != 1) ||
			(archive == 1) != w.browser.disabled[id] {
			return nil, false
		}
		if expected, ok := pending[id]; !ok || rawURL != expected {
			return nil, false
		}
		delete(pending, id)
	}
	if rows.Err() != nil || len(pending) != 0 || ctx.Err() != nil {
		return nil, false
	}
	// Settings can change without advancing the library revision. Recheck
	// only attested requests in this same snapshot, including at peer handoff.
	// Keep provider classification independent of request evidence.
	l := w.source.library
	for i := range state.Groups {
		g := &state.Groups[i]
		a, bound := w.list.requestIdentities[g.ID]
		last := w.lastFetch != nil && w.lastFetch.group == g.ID
		if !bound && !last {
			continue
		}
		settings, ok := effectiveRequest(ctx, tx, g, true)
		if bound && (l == nil || !l.hasIdentity() || l.peer == nil) {
			ok = false
		}
		current := settings.fingerprint()
		if bound && (!ok || a.settings != current) {
			w.forgetRequest(g.ID)
		}
		if last && (!ok || w.lastFetch.settings != current) {
			w.lastFetch = nil
			if e := w.batch.roster.eligibility; e != nil {
				e.last = nil
			}
		}
	}
	if ctx.Err() != nil {
		return nil, false
	}
	return state.Groups, true
}

func (w *profileWindow) refreshCommittedPeer() {
	if w.peer == nil || w.peer.ctx.Err() != nil {
		return
	}
	groups, ok := w.committedPeerGroups()
	if !ok {
		w.list.requestIdentities = nil
		w.peer.cancel()
		return
	}
	w.updateTelemetryPeer(w.list.generation, groups)
}

// Only the owner event loop receives a real launch result. Re-resolve
// consent even if the SQL revision did not move while the seal was held.
func (w *profileWindow) currentPeerLaunch() bool {
	p := w.peer
	if p == nil || p.ready == nil || p.revision != w.list.generation {
		return false
	}
	groups, ok := w.committedPeerGroups()
	if !ok {
		return false
	}
	members, current := w.peerRoster(p.revision, groups)
	return current && slices.Equal(members, p.members) && p.ctx.Err() == nil
}

func (w *profileWindow) finishTelemetryLaunch(pipe *telemetryPipe) {
	if pipe != nil && !w.currentPeerLaunch() {
		w.peer.cancel()
		w.peer.ready = nil
		pipe.close()
		return
	}
	w.acceptTelemetryPeer(pipe)
}

// A settings-only commit may change the effective request. Preserve
// their provenance only across one verified revision of the same records,
// then require the authority's decision for that new revision. A pending
// launch remains pinned to the original revision.
func (w *profileWindow) recheckPeerEdit(previous profileList) {
	p := w.peer
	if p == nil || p.ctx.Err() != nil || p.revision == 0 || p.revision == w.list.generation {
		return
	}
	if !p.active || p.ready != nil || p.revision != previous.generation || w.list.generation != previous.generation+1 {
		p.cancel()
		return
	}
	// Revalidate the old bindings before carrying them across this edit.
	w.list.requestIdentities = previous.requestIdentities
	groups, ok := w.committedPeerGroups()
	if !ok {
		w.list.requestIdentities = nil
		p.cancel()
		return
	}
	previous.requestIdentities = w.list.requestIdentities
	w.list.requestIdentities = committedRequests(previous, subscription.State{Groups: groups}, subscription.Report{}, acceptedRequestIdentity{})
	w.updateTelemetryPeer(w.list.generation, groups)
}
