package desktop

import (
	"context"
	"path/filepath"
	"slices"
	"sync"

	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
	"google.golang.org/protobuf/proto"
)

type peerDecision uint8

const (
	peerGranted peerDecision = iota + 1
	peerRevoked
)

type peerMember struct {
	id           int64
	subscription telemetry.Subscription
}

// A group URL identifies a candidate, never the consent decision or HWID.
// A successful read with explicit denials can revoke. An empty, incomplete
// or stale read must leave the previous durable switch untouched.
func (w *profileWindow) peerRoster(revision int64, groups []subscription.Group) ([]peerMember, bool) {
	return w.resolvePeerRoster(revision, groups, 0)
}

// Only a verified commit can explain the disappearance of one exact group.
func (w *profileWindow) resolvePeerRoster(revision int64, groups []subscription.Group, removed int64) ([]peerMember, bool) {
	p := w.peer
	if revision <= 0 || revision != w.list.generation || len(groups) == 0 || w.browser.unavailable || p.policy.decision == nil {
		return nil, false
	}
	var members []peerMember
	for _, g := range groups {
		if g.Own || !telemetry.IsOwn(g.URL, p.hashes) {
			continue
		}
		if g.ID <= 0 || !w.source.library.options.AllowURL(g.URL) {
			return nil, false
		}
		decision, hwid := p.policy.decision(revision, g.ID, g.URL)
		member := peerMember{id: g.ID}
		switch decision {
		case peerGranted:
			a := w.list.requestIdentities[g.ID]
			used, ok := w.requestHWID(revision, g.ID, g.URL, &a)
			if !ok || used != hwid || !telemetry.ValidHWID(used) || !a.updatedAt.Equal(g.UpdatedAt) {
				w.forgetRequest(g.ID)
				return nil, false
			}
			// The switch follows an own subscription even without a short
			// UUID. Only the core's identity pairs can enable the ranking.
			member.subscription = telemetry.Subscription{URL: g.URL, HWID: used}
		case peerRevoked:
			w.forgetRequest(g.ID)
			if hwid != "" {
				return nil, false
			}
		default:
			w.forgetRequest(g.ID)
			return nil, false
		}
		members = append(members, member)
	}
	// Removing a previously granted row is ambiguous even if a different
	// row has an explicit denial. Never turn partial evidence into withdrawal.
	for _, old := range p.members {
		if old.id != removed && old.subscription.URL != "" && !slices.ContainsFunc(groups, func(g subscription.Group) bool {
			return !g.Own && g.ID == old.id && g.URL == old.subscription.URL
		}) {
			return nil, false
		}
	}
	return members, (len(members) > 0 || removed > 0) && len(members) <= telemetry.MaxIdentities
}

func peerSubscriptions(members []peerMember) []telemetry.Subscription {
	var subs []telemetry.Subscription
	for _, m := range members {
		if m.subscription.URL != "" {
			subs = append(subs, m.subscription)
		}
	}
	return subs
}

// All mutable fields except the wait group belong to the profile event
// loop. A renderer replacement neither launches nor re-registers the peer.
type profileTelemetryPeer struct {
	removalSaved     <-chan struct{}
	currentAuthority func() bool
	policy           telemetryPeerPolicy
	hashes           []string
	ctx              context.Context
	cancel           context.CancelFunc
	wg               sync.WaitGroup
	ready            chan *telemetryPipe
	members          []peerMember
	revision         int64
	files            store.Dir
	active           bool
}

func (w *profileWindow) prepareTelemetryPeer(ctx context.Context) {
	l := w.source.library
	if l.peer == nil || l.telemetryStand != nil || l.options.allowPlan != nil || ctx.Err() != nil {
		return
	}
	cfg := telemetry.Std().Config()
	if !l.peer.permits(cfg) {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	// Keep the launch policy immutable. Resolve consent from the current
	// owner on each roster read, never a callback copied before withdrawal.
	authority := l.peer
	policy := *authority
	current := func() bool {
		return w.source.library == l && l.peer == authority && authority.source == policy.source && authority.decision != nil
	}
	policy.decision = func(rev, id int64, raw string) (peerDecision, string) {
		if !current() {
			return 0, ""
		}
		return authority.decision(rev, id, raw)
	}
	w.peer = &profileTelemetryPeer{currentAuthority: current, ctx: ctx, cancel: cancel, policy: policy, hashes: slices.Clone(cfg.DomainHashes)}
}

func (w *profileWindow) updateTelemetryPeer(revision int64, groups []subscription.Group) {
	p := w.peer
	if p == nil || p.ctx.Err() != nil {
		return
	}
	if w.cancel != nil || w.finished != nil {
		p.cancel()
		return
	}
	members, ok := w.peerRoster(revision, groups)
	if !ok {
		if p.active || p.ready != nil {
			p.cancel()
		}
		return
	}
	if p.ready != nil && p.revision != revision {
		p.cancel()
		return
	}
	p.revision = revision
	if slices.Equal(members, p.members) {
		return
	}
	if p.active {
		p.removalSaved = nil
		p.members = members
		w.telemetry.SubscriptionsChanged(peerSubscriptions(members))
		return
	}
	if p.ready != nil {
		// The committed roster changed while proving the child. Never let a
		// delayed launch register the superseded identity, or silently retry.
		p.cancel()
		return
	}
	p.members = members
	p.files = store.Dir(filepath.Join(w.source.systemDir, "telemetry-peer"))
	ready := make(chan *telemetryPipe)
	p.ready = ready
	p.wg.Go(func() {
		defer close(ready)
		defer p.cancel()
		_ = p.policy.serve(p.ctx, ready)
	})
}

// Cancel before the VPN worker starts. Join the verified peer and its
// launch lease on the worker, never on the renderer's command path.
func (w *profileWindow) retireTelemetryPeer() *profileTelemetryPeer {
	p := w.peer
	if p != nil {
		p.cancel()
	}
	return p
}

func (w *profileWindow) peerReady() <-chan *telemetryPipe {
	if w.peer == nil {
		return nil
	}
	return w.peer.ready
}

func (w *profileWindow) acceptTelemetryPeer(pipe *telemetryPipe) {
	p := w.peer
	p.ready = nil
	if pipe == nil {
		p.cancel()
		return
	}
	if p.ctx.Err() != nil || pipe.ctx.Err() != nil || w.cancel != nil || w.finished != nil || len(p.members) == 0 || !privateStandDir(string(p.files)) {
		p.cancel()
		pipe.close()
		return
	}
	w.telemetry.Close()
	p.active = true
	client := telemetryclient.New(pipe.ctx, telemetryclient.Options{
		IsolatedStand: true, Files: p.files, Device: p.policy.device, Subscriptions: peerSubscriptions(p.members),
		Call: func(ctx context.Context, method string, in, out proto.Message) error {
			switch method {
			case "CrownTelemetryRestoreState", "CrownTelemetrySetDevice", "CrownTelemetryStatus", "CrownTelemetryExportState", "CrownTelemetryRemoteHistory", "CrownTelemetryRunner":
				return pipe.call(ctx, method, in, out)
			}
			return errTelemetryPipe
		},
	})
	w.telemetry = client
	// A rejected restart journal may stop the client without issuing even
	// RestoreState. Retire this peer on that path as well as on pipe loss.
	p.wg.Go(func() {
		select {
		case <-client.Done():
		case <-p.ctx.Done():
		}
		p.cancel()
		pipe.close()
	})
}
