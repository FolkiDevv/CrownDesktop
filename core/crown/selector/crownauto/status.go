package crownauto

import (
	"cmp"
	"slices"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing-box/protocol/group"
)

// The member states of auto-selector the client knows (AutoSelectorMonitor: "ok" and "degraded" are usable, "dead"
// is a failure it persists, "untested" is neither).
const (
	memberUntested = "untested"
	memberOK       = "ok"
	memberDegraded = "degraded"
	memberDead     = "dead"
)

// memberState is the state of auto-selector the client reads for a server state of the model: doubtful and
// recovering servers still carry traffic, so they are usable, with a problem.
func memberState(state selector.ServerState) string {
	switch state {
	case selector.Working:
		return memberOK
	case selector.Doubtful, selector.Recovering:
		return memberDegraded
	case selector.Down:
		return memberDead
	default:
		return memberUntested
	}
}

// The phases of auto-selector («Авто» watcher, regime.HintSignal): a hint waits for "ready".
const (
	phaseStarting  = "starting"
	phaseProbing   = "probing"
	phaseReady     = "ready"
	phaseSuspended = "suspended"
)

// status is the state of o in the message of auto-selector, which the RPC, the «Авто» watcher, the telemetry and the
// client read unchanged.
func (r *runner) status(o *Outbound) group.AutoSelectorStatus {
	r.access.Lock()
	defer r.access.Unlock()
	status := group.AutoSelectorStatus{
		Tag:              o.Tag(),
		Pinned:           o.pinned,
		Strategy:         o.options.Strategy,
		FailbackChecks:   r.machineParams().RecoverChecks,
		FailbackDelay:    r.machineParams().Settle,
		MembersTotal:     len(o.options.Outbounds),
		LastSwitchAt:     o.lastSwitchAt,
		LastSwitchReason: r.whyLocked(o),
		NextRoundAt:      r.nextAt,
	}
	if status.Strategy == "" {
		status.Strategy = group.StrategyLatency
	}
	if r.machine == nil || !r.running {
		status.Phase = phaseStarting
		for i, tag := range o.options.Outbounds {
			status.Members = append(status.Members, group.AutoSelectorMemberStatus{
				Tag: tag, Rank: i + 1, State: memberUntested, Priority: o.priority[tag],
			})
		}
		return status
	}
	snap := r.machine.Snapshot()
	policy, _ := snap.Policy(o.Tag())
	status.Selected = r.pickLocked(o, false, nil, false)
	status.SelectedUDP = r.pickLocked(o, true, nil, false)
	switch {
	case snap.Offline:
		status.Phase = phaseSuspended
		status.Suspended = true
		status.SuspendedSince = r.offlineSince
	case policy.State == selector.Start:
		status.Phase = phaseProbing
	default:
		status.Phase = phaseReady
		status.RoundsCompleted = max(r.results, 1)
	}
	type member struct {
		tag    string
		server selector.ServerStatus
	}
	members := make([]member, 0, len(o.options.Outbounds))
	for _, tag := range o.options.Outbounds {
		if server, ok := snap.Server(tag); ok && !slices.ContainsFunc(members, func(m member) bool { return m.tag == tag }) {
			members = append(members, member{tag, server})
		}
	}
	// The rank is the order of the policy: the tier, then the health, then the latency with what the record is worth.
	slices.SortStableFunc(members, func(a, b member) int {
		return cmp.Or(
			cmp.Compare(o.priority[a.tag], o.priority[b.tag]),
			cmp.Compare(healthRank(a.server.State), healthRank(b.server.State)),
			cmp.Compare(scoreKey(a.server), scoreKey(b.server)),
		)
	})
	for rank, m := range members {
		s := m.server
		state := memberState(s.State)
		if s.State != selector.Untested {
			status.MembersProbed++
		}
		if state == memberOK || state == memberDegraded {
			status.MembersAlive++
		}
		if s.State == selector.Working {
			status.MembersQualified++
		}
		if s.State == selector.Down {
			status.MembersCooldown++
		}
		if s.Checking {
			status.ProbesInFlight++
		}
		stats := r.stats[m.tag]
		if stats == nil {
			stats = &serverStats{}
		}
		ms := int(s.Latency / time.Millisecond)
		entry := group.AutoSelectorMemberStatus{
			Tag:         m.tag,
			Rank:        rank + 1,
			State:       state,
			Selected:    m.tag == status.Selected,
			SelectedUDP: m.tag == status.SelectedUDP,
			Qualified:   s.State == selector.Working,
			Active:      s.State == selector.Working || s.State == selector.Recovering,
			Samples:     stats.good + stats.failures,
			Failures:    stats.failures,
			Probes:      stats.probes,
			Streak:      stats.streak,
			DialTotal:   stats.dialTotal,
			DialFail:    stats.dialFail,
			LastOK:      s.LastGood,
			LastProbe:   stats.lastProbe,
			LastError:   stats.lastError,
			Priority:    o.priority[m.tag],
			LastFailure: s.LastBad,
		}
		// A latency from before is no result of this network: the client must not persist it. Down has none either:
		// it may have failed before any check in this network.
		if s.State == selector.Working || s.State == selector.Doubtful || s.State == selector.Recovering {
			entry.AverageMs, entry.MinMs, entry.MaxMs = ms, ms, ms
		}
		if s.State == selector.Down {
			entry.CooldownUntil = s.RetryAt
		}
		status.Members = append(status.Members, entry)
	}
	return status
}

// machineParams are the numbers the machine runs with.
func (r *runner) machineParams() selector.Params {
	p := r.params
	d := selector.DefaultParams()
	if p.RecoverChecks <= 0 {
		p.RecoverChecks = d.RecoverChecks
	}
	if p.Settle <= 0 {
		p.Settle = d.Settle
	}
	return p
}

func healthRank(state selector.ServerState) int {
	switch state {
	case selector.Working:
		return 0
	case selector.Recovering:
		return 1
	case selector.Untested:
		return 2
	case selector.Doubtful:
		return 3
	default:
		return 4
	}
}

func scoreKey(server selector.ServerStatus) time.Duration {
	if server.Latency <= 0 {
		return 1<<63 - 1
	}
	return server.Latency + server.Penalty
}
