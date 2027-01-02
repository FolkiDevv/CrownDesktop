package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"maps"
	"slices"
	"time"
)

type providerChange struct {
	action string
	id     int64
	token  string
}

func (c *providerChange) decode(action string, raw []byte) bool {
	c.action = action
	if action == "request_remove_source" {
		return json.Unmarshal(raw, &c.id) == nil && c.id > 0
	}
	if json.Unmarshal(raw, &c.token) != nil || len(c.token) != 32 {
		return false
	}
	b, err := hex.DecodeString(c.token)
	return err == nil && hex.EncodeToString(b) == c.token
}

type providerPrompt struct {
	offer    *sourceView
	roster   *refreshRoster
	disabled map[int64]bool
	token    string
	expires  time.Time
	timer    <-chan time.Time
}

// Qt's last-tab rule counts personal and archived groups, not just
// providers. The transaction verifies the complete order independently.
func (w *profileWindow) canRemoveProvider(v *sourceView) bool {
	b := &w.browser
	if v == nil || v != b.offer || v.revision != w.list.generation || v.revision <= 0 ||
		b.unavailable || b.disabled == nil || b.index < 0 || b.index >= len(b.items) || b.items[b.index].group != v.group || !w.canToggleSource(v.ID) ||
		len(b.items) < 2 && w.cards.builtinOwn == 0 || w.batch.roster == nil || w.batch.confirmed != nil ||
		w.finished != nil || w.routeJob != nil || w.traffic != nil || w.startupPending || w.startupDone != nil || w.startupState.Connect ||
		w.protectionPending || w.restoring || w.savedBlocked != nil || w.list.routes == nil || w.list.routes.saved != nil || w.list.routes.group ||
		w.question != 0 || w.queue != nil && w.queue.Len() != 0 || w.source.library.telemetryStand != nil || w.stand != nil {
		return false
	}
	switch w.state.Phase {
	case "ready", "empty", "failed":
		return true
	}
	return false
}

func (w *profileWindow) providerOffer(v *sourceView) (bool, string) {
	b := &w.browser
	ok := w.canRemoveProvider(v)
	if r := b.removal; r != nil {
		if ok && v == r.offer && w.batch.roster == r.roster && maps.Equal(b.disabled, r.disabled) && time.Now().Before(r.expires) {
			return true, r.token
		}
		b.removal = nil
	}
	return ok, ""
}

func (w *profileWindow) providerCommand(ctx context.Context, c providerChange) {
	b := &w.browser
	v := b.offer
	ok, token := w.providerOffer(v)
	if !ok || ctx.Err() != nil {
		b.removal = nil
		return
	}
	if c.action == "request_remove_source" {
		if c.id != v.ID || token != "" {
			return
		}
		var nonce [16]byte
		rand.Read(nonce[:])
		const ttl = 30 * time.Second
		b.removal = &providerPrompt{offer: v, roster: w.batch.roster, disabled: maps.Clone(b.disabled), token: hex.EncodeToString(nonce[:]), expires: time.Now().Add(ttl), timer: time.After(ttl)}
		return
	}
	if token == "" || c.token != token {
		return
	}
	r := b.removal
	b.removal = nil
	if c.action != "confirm_remove_source" {
		return
	}

	// Capture existing membership only. A removal never starts a peer.
	var peer *profileTelemetryPeer
	if p := w.peer; p != nil && p.active && p.ready == nil && p.revision == w.list.generation && p.currentAuthority != nil && p.currentAuthority() {
		if groups, ok := w.committedPeerGroups(); ok {
			if members, ok := w.peerRoster(p.revision, groups); ok && slices.Equal(members, p.members) {
				peer = p
			}
		}
	}
	// Invalidated evidence cannot keep an active session alive, even
	// when SQLite subsequently rejects this separate user edit.
	if p := w.peer; p != nil && p.active && peer == nil {
		p.cancel()
	}
	b.offer = nil
	src, prior := w.source, w.list
	op, cancel := context.WithCancel(ctx)
	done := make(chan choiceResult, 1)
	w.choiceDone, w.cancelChoice = done, cancel
	go func() {
		next, receipt, err := src.deleteProvider(op, prior, r)
		if err != nil {
			done <- choiceResult{err: err}
			return
		}
		receipt.peer = peer
		done <- choiceResult{list: next, removed: receipt, sourcesChanged: true}
	}()
}

// A single-use owner-loop result. No URL, identity, durable token or replay.
type providerCommit struct {
	group, revision int64
	records         [sha256.Size]byte
	peer            *profileTelemetryPeer
}

// The owner drains the choice worker before closeClient. A canceled write
// can still return a committed deletion. Reuse only the live, dedicated
// offline peer and its original context, never the canceled write context.
func (w *profileWindow) stopProviderRemoval(c *providerCommit) {
	p := w.peer
	if p == nil {
		return
	}
	// A later roster supersedes the removal notification, but its grant
	// must still wait for the in-flight withdrawal to reach disk.
	draining := c == nil && p.removalSaved == nil
	if draining && (w.telemetry == nil || !p.active || !w.telemetry.StopAfterWithdrawal()) {
		p.cancel()
		return
	}
	defer p.cancel()
	if p.ctx.Err() != nil || !p.active || p.ready != nil || p.currentAuthority == nil || !p.currentAuthority() ||
		w.telemetry == nil || !w.telemetry.Registered() {
		return
	}
	// Cover the repository recheck and an unresponsive peer with one bound.
	// Even a result consumed just before QUIT may still be awaiting export.
	timer := time.AfterFunc(time.Second, p.cancel)
	defer timer.Stop()
	if c != nil {
		if c.peer != p {
			return
		}
		w.scheduleAfterCommit(p.ctx, c)
	}
	if draining {
		// Check only the existing roster. Never enqueue it again on exit.
		groups, ok := w.committedPeerGroups()
		if !ok || p.revision != w.list.generation {
			return
		}
		members, ok := w.peerRoster(p.revision, groups)
		if !ok || !slices.Equal(members, p.members) {
			return
		}
	}
	if p.revision == w.list.generation && (draining || p.removalSaved != nil) {
		// While draining, only cancellation or client termination can wake us.
		select {
		case <-p.removalSaved:
		case <-p.ctx.Done():
		case <-w.telemetry.Done():
		}
	}
}

func (w *profileWindow) refreshRemovedPeer(c *providerCommit) {
	p := w.peer
	if p == nil || p.ctx.Err() != nil || !p.active && p.ready == nil {
		return
	}
	if p != c.peer || !p.active || p.ready != nil || p.revision+1 != c.revision || c.revision != w.list.generation ||
		w.batch.roster == nil || w.batch.roster.records != c.records || p.currentAuthority == nil || !p.currentAuthority() {
		p.cancel()
		return
	}
	groups, ok := w.committedPeerGroups()
	if !ok {
		p.cancel()
		return
	}
	for _, g := range groups {
		if g.ID == c.group {
			p.cancel()
			return
		}
	}
	// Reauthorize every survivor. Deletion cannot add or replace a grant.
	removed := int64(0)
	for _, m := range p.members {
		if m.id == c.group {
			removed = c.group
		}
	}
	members, ok := w.resolvePeerRoster(c.revision, groups, removed)
	if !ok || p.ctx.Err() != nil {
		p.cancel()
		return
	}
	for _, m := range members {
		if m.subscription.URL != "" && !slices.Contains(p.members, m) {
			p.cancel()
			return
		}
	}
	p.revision = c.revision
	if !slices.Equal(members, p.members) {
		p.members = members
		p.removalSaved = w.telemetry.SubscriptionsChanged(peerSubscriptions(members))
	}
}
