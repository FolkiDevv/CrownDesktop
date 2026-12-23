package selector

import "time"

// Snapshot is the state of a machine for the client, the «Авто» watcher and the telemetry.
type Snapshot struct {
	// Offline: the network is unavailable by the word of the Crown core.
	Offline  bool
	Servers  []ServerStatus
	Policies []PolicyStatus
}

// ServerStatus is the health of one server.
type ServerStatus struct {
	Tag   string
	State ServerState
	// Latency is the smoothed latency of its good checks, zero when unknown; until its first check in this network,
	// the one from before.
	Latency time.Duration
	// Penalty is what its stalls in this network add to the latency in the order (Experience).
	Penalty time.Duration
	UDP     UDP
	// LastGood and LastBad are the times of its last results in this network, zero for none.
	LastGood, LastBad time.Time
	// RetryAt is when a failed server is checked again.
	RetryAt time.Time
	// Checking: a check of it is in flight.
	Checking bool
}

// PolicyStatus is the state of one auto-selector.
type PolicyStatus struct {
	Tag      string
	State    State
	Selected string
	// Tier is the tier of the selection and Preferred the tier that goes first, as indexes of PolicyConfig.Tiers.
	Tier      int
	Preferred int
	// Silent: NoAnswer was sent and no server answered since.
	Silent bool
	// Answering: the tiers before Preferred of which a server works, as TierAnswers and TierSilent told them.
	Answering []int
}

// State is the state of one server; Untested for an unknown one.
func (m *Machine) State(server string) ServerState {
	if s := m.byTag[server]; s != nil {
		return s.state
	}
	return Untested
}

// Snapshot returns the state of the machine.
func (m *Machine) Snapshot() Snapshot {
	snap := Snapshot{Offline: m.down}
	for _, s := range m.servers {
		snap.Servers = append(snap.Servers, ServerStatus{
			Tag: s.tag, State: s.state, Latency: s.latency, Penalty: s.penalty, UDP: s.udp,
			LastGood: s.lastGood, LastBad: s.lastBad, RetryAt: s.retryAt, Checking: s.probe != nil,
		})
	}
	for _, p := range m.policies {
		snap.Policies = append(snap.Policies, PolicyStatus{
			Tag: p.tag, State: p.state, Selected: p.selected.tag,
			Tier: p.tierOf[p.selected], Preferred: p.preferred, Silent: p.silent, Answering: p.answeringBefore(),
		})
	}
	return snap
}

// Server returns the health of the server tag; ok is false for an unknown one.
func (snap Snapshot) Server(tag string) (status ServerStatus, ok bool) {
	for _, s := range snap.Servers {
		if s.Tag == tag {
			return s, true
		}
	}
	return ServerStatus{}, false
}

// Policy returns the state of the policy tag; ok is false for an unknown one.
func (snap Snapshot) Policy(tag string) (status PolicyStatus, ok bool) {
	for _, p := range snap.Policies {
		if p.Tag == tag {
			return p, true
		}
	}
	return PolicyStatus{}, false
}
