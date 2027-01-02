package desktop

import (
	"context"
	"runtime"
	"sync/atomic"

	"ThroneCore/crown/telemetry"
)

// Bind only while the owner holds the original transition session. It
// must join its fetch workers before closing the session. A later Open,
// even for the same retained point, needs a new binding.
func (q *QtReturn) upgradeDevice(ctx context.Context, facts deviceFacts, allow func(int64, int64, string, string) bool) (*subscriptionDevice, error) {
	if q == nil || q.session == nil || q.point == nil || ctx.Err() != nil || allow == nil || facts.persistedID != "" {
		return nil, errProfileData
	}
	switch facts.platform {
	case "linux", "windows", "darwin":
	default:
		return nil, errProfileData
	}
	session, point := q.session, q.point
	lock := session.Lock
	if !lock.Held() || lock.WriteError != nil {
		return nil, errProfileData
	}
	persisted, err := session.PersistedDeviceID(point)
	if err != nil || ctx.Err() != nil {
		return nil, errProfileData
	}
	if facts.platform == "linux" {
		facts.persistedID = persisted
	}
	var revoked atomic.Bool
	current := func() bool {
		return !revoked.Load() && ctx.Err() == nil && q.session == session && q.point == point &&
			session.Lock == lock && lock.Held() && session.ConfigDir == lock.ConfigDir()
	}
	return &subscriptionDevice{
		facts: facts,
		allow: func(revision, group int64, raw, hwid string) bool {
			return current() && allow(revision, group, raw, hwid) && current()
		},
		// Never do file I/O in a database transaction or on the renderer loop.
		// Once a mismatch is seen, restoring the old bytes cannot revive a grant.
		checkFile: func() bool {
			if !current() || !session.MatchesDeviceID(point) {
				revoked.Store(true)
				return false
			}
			return current()
		},
	}, nil
}

// The private package supplies both the transition and a separate peer
// policy. UI actions, restored settings and stand URLs cannot opt in.
func (o LibraryOptions) libraryPeer(ctx context.Context) (*telemetryPeerPolicy, error) {
	p := o.peer
	if o.upgrade == nil {
		if o.system != nil {
			return nil, errProfileData
		}
		if o.allowPlan != nil {
			return nil, nil
		}
		return p, nil
	}
	if p == nil || p.source == nil || p.source.checkFile != nil || o.allowPlan != nil ||
		!p.permits(telemetry.Std().Config()) {
		return nil, errProfileData
	}
	original := p.source
	if original.allow == nil || original.system != nil {
		return nil, errProfileData
	}
	cfg := *p
	facts := original.facts
	current := func() bool {
		return p.source == original && original.facts == facts && original.allow != nil && p.decision != nil &&
			p.pin == cfg.pin && p.seal != nil && p.device == cfg.device
	}
	var err error
	input := facts
	if o.system != nil {
		// A supplied identity and a native reader are mutually exclusive.
		if input != (deviceFacts{}) || o.system.permit == nil {
			return nil, errProfileData
		}
		input.platform = runtime.GOOS
	}
	cfg.source, err = o.upgrade.upgradeDevice(ctx, input, func(r, id int64, raw, value string) bool {
		return current() && original.allow(r, id, raw, value)
	})
	if err != nil {
		return nil, err
	}
	if o.system != nil {
		cfg.source.system = o.system.bind(cfg.source.facts.persistedID, current)
	}
	cfg.decision = func(r, id int64, raw string) (peerDecision, string) {
		if !current() {
			return 0, ""
		}
		return p.decision(r, id, raw)
	}
	return &cfg, nil
}
