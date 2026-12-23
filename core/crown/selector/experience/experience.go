// Package experience is what «Авто» remembers of the networks the device was in (ADR 0014), so that coming back to one
// is not a start from nothing.
//
// The state machine of package selector learns the present from its checks: what answers, and how fast. This package
// keeps only what the checks cannot tell:
//
//   - the pick: the server each auto-selector last worked with in a network. The device that comes back starts with it,
//     instead of the server of the network it left, which may be blocked here;
//   - the stalls: which servers let the traffic freeze here while they answered their checks. A small check passes where
//     a video hangs, the traffic alone tells, and it takes a freeze to learn it again after every sleep or connect.
//
// The stalls become one number the machine orders by, Penalty: the latency the record is worth (estimate.go; what it
// guarantees is proved in Estimate.lean). One stall is forgiven, hours of traffic without one weigh against the rest,
// and a record fades by half every HalfLife. A failure a check can see is not kept: the checks see it again.
//
// The package has no clock, no network and no files: the caller gives the time, and keeps what Export returns. The names
// of the networks, the selectors and the servers are hashed as they come in, so what is kept has none of them. Its times
// are of the wall clock (Round(0)): the monotonic one may stand still while the device sleeps.
package experience

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"slices"
	"sync"
	"time"
)

const (
	// maxPlaces, maxServers and maxPicks bound the memory: the place left longest ago goes first, in a place the server
	// with the least record and the pick made longest ago.
	maxPlaces, maxServers, maxPicks = 16, 100, 100
	// keepEvery is how often time without trouble alone is worth keeping (Revision).
	keepEvery = 5 * time.Minute
	// pickAge is how long a pick says something of a network.
	pickAge = 14 * 24 * time.Hour
	// stallStep: stalls of a server closer than this are one. Two selectors, or two names of one server, tell of the
	// same one.
	stallStep = time.Minute
)

// record is the past of one server in one place as of at: it fades from then on.
type record struct {
	stalls, hours float64
	at            time.Time
	// until is what the hours are counted to, stalledAt the last stall; not kept.
	until, stalledAt time.Time
}

func (r *record) fade(now time.Time) {
	if d := now.Sub(r.at); d > 0 {
		f := math.Exp2(-float64(d) / float64(HalfLife))
		r.stalls *= f
		r.hours *= f
		r.at = now
	} else if d < -time.Minute {
		r.at = now // the clock was set back: do not wait for the old time to come again
	}
}

// weight is how much there is to the record: a stall is worth more than an hour without one.
func (r *record) weight() float64 { return r.stalls*trustHours + r.hours }

type pick struct {
	server string
	at     time.Time
}

type place struct {
	seen    time.Time
	servers map[string]*record
	picks   map[string]pick
}

// Memory is every place «Авто» remembers. Safe for concurrent use.
type Memory struct {
	access   sync.Mutex
	places   map[string]*place
	revision int64
	// keptAt is when time without trouble last changed revision.
	keptAt time.Time
}

// New is an empty memory.
func New() *Memory { return &Memory{places: map[string]*place{}} }

// Revision changes when there is something new to keep (Export): at once after a stall or another pick, every keepEvery
// while the servers only work.
func (m *Memory) Revision() int64 {
	m.access.Lock()
	defer m.access.Unlock()
	return m.revision
}

func (m *Memory) reviseLocked(now time.Time) {
	m.revision++
	m.keptAt = now
}

// restedLocked reports whether keepEvery passed since the last revision; the clock may have been set back.
func (m *Memory) restedLocked(now time.Time) bool { return now.Sub(m.keptAt).Abs() >= keepEvery }

func (m *Memory) placeLocked(key string, now time.Time) *place {
	p := m.places[key]
	if p == nil {
		p = &place{servers: map[string]*record{}, picks: map[string]pick{}}
		m.places[key] = p
		m.trimLocked(p)
	}
	p.seen = now
	return p
}

// trimLocked forgets the places left longest ago, never keep.
func (m *Memory) trimLocked(keep *place) {
	for len(m.places) > maxPlaces {
		oldest, at := "", time.Time{}
		for k, other := range m.places {
			if other != keep && (oldest == "" || other.seen.Before(at) || (other.seen.Equal(at) && k < oldest)) {
				oldest, at = k, other.seen
			}
		}
		delete(m.places, oldest)
	}
}

// record is the record of the server key, faded to now; a new one takes the room of the least one in a full place.
func (p *place) record(key string, now time.Time) *record {
	r := p.servers[key]
	if r == nil {
		if len(p.servers) >= maxServers {
			least, weight := "", math.Inf(1)
			for k, other := range p.servers {
				other.fade(now)
				if w := other.weight(); w < weight || (w == weight && k < least) {
					least, weight = k, w
				}
			}
			delete(p.servers, least)
		}
		r = &record{at: now}
		p.servers[key] = r
	}
	r.fade(now)
	return r
}

// View is the memory as one machine uses it: its servers by tag, in the place it is in now. It implements
// selector.Experience. The machine's driver serializes its calls; Memory guards what views share.
type View struct {
	memory   *Memory
	keys     map[string]string   // of the servers, by tag
	tags     map[string][]string // of the servers, by key
	policies map[string]string   // the names of the policies, by tag
	held     map[string]bool     // of the policies, by tag
	place    string
}

// View is the memory for the servers names: by tag, what names a server whatever its tag, "" for one that cannot be told
// again, which has no record. policies are the names of the policies in the same way; one without a name goes by its
// tag. Until Enter the view is nowhere: it knows and learns nothing.
func (m *Memory) View(names, policies map[string]string) *View {
	v := &View{memory: m, keys: map[string]string{}, tags: map[string][]string{}, policies: policies, held: map[string]bool{}}
	for tag, name := range names {
		if key := digest("server", name); key != "" {
			v.keys[tag] = key
			v.tags[key] = append(v.tags[key], tag)
		}
	}
	for _, tags := range v.tags {
		slices.Sort(tags)
	}
	return v
}

// policy is the key of the policy tag.
func (v *View) policy(tag string) string {
	if name := v.policies[tag]; name != "" {
		return digest("policy", name)
	}
	return digest("policy", tag)
}

// digest names what is kept: a hash of kind and name, "" for no name.
func digest(kind, name string) string {
	if name == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(kind + " " + name))
	return hex.EncodeToString(sum[:digestSize])
}

const digestSize = 12

// Enter says which place the device is in now; "" for one that cannot be told again. The machine's own word on a
// change of network goes after it.
func (v *View) Enter(place string) { v.place = digest("place", place) }

// Known reports whether the device was in the place it is in now before.
func (v *View) Known() bool {
	v.memory.access.Lock()
	defer v.memory.access.Unlock()
	return v.memory.places[v.place] != nil
}

// Hold stops the picks of policy from being remembered while the user has a server of it chosen by hand: the traffic goes
// there, and what policy would take instead proves nothing.
func (v *View) Hold(policy string, held bool) { v.held[policy] = held }

// Picked: policy works with server now.
func (v *View) Picked(policy, server string, now time.Time) {
	if v.place == "" || v.held[policy] {
		return
	}
	m := v.memory
	m.access.Lock()
	defer m.access.Unlock()
	now = now.Round(0)
	p, by, key := m.placeLocked(v.place, now), v.policy(policy), v.keys[server]
	if p.picks[by].server != key || m.restedLocked(now) { // the same one lives on (pickAge)
		m.reviseLocked(now)
	}
	if key == "" {
		delete(p.picks, by) // the server before it is not where the policy was left
		return
	}
	p.picks[by] = pick{key, now}
	if len(p.picks) > maxPicks {
		oldest := by
		for k, other := range p.picks {
			if c := other.at.Compare(p.picks[oldest].at); c < 0 || (c == 0 && k < oldest && k != by) {
				oldest = k
			}
		}
		delete(p.picks, oldest)
	}
}

// Pick are the tags of the server policy last worked with here, none when that is not known or too long ago.
func (v *View) Pick(policy string, now time.Time) []string {
	if v.place == "" {
		return nil
	}
	v.memory.access.Lock()
	defer v.memory.access.Unlock()
	p := v.memory.places[v.place]
	if p == nil {
		return nil
	}
	last, ok := p.picks[v.policy(policy)]
	if !ok || now.Round(0).Sub(last.at) > pickAge {
		return nil
	}
	return v.tags[last.server]
}

// Carried: server carried the traffic for d without a stall, until now.
func (v *View) Carried(server string, now time.Time, d time.Duration) {
	key := v.keys[server]
	if v.place == "" || key == "" || d <= 0 {
		return
	}
	now = now.Round(0)
	m := v.memory
	m.access.Lock()
	defer m.access.Unlock()
	r := m.placeLocked(v.place, now).record(key, now)
	// Time already counted, by another selector or under another tag, does not count twice. A mark far ahead is of a
	// clock set back since.
	if ahead := r.until.Sub(now); ahead >= 0 && ahead <= time.Minute {
		return
	} else if from := now.Add(-d); ahead < 0 && r.until.After(from) {
		d = now.Sub(r.until)
	}
	r.until = now
	r.hours += d.Hours()
	if m.restedLocked(now) {
		m.reviseLocked(now)
	}
}

// Stalled: server let the traffic stall while it answered its checks, and another server did not.
func (v *View) Stalled(server string, now time.Time) {
	key := v.keys[server]
	if v.place == "" || key == "" {
		return
	}
	now = now.Round(0)
	m := v.memory
	m.access.Lock()
	defer m.access.Unlock()
	r := m.placeLocked(v.place, now).record(key, now)
	if !r.stalledAt.IsZero() && now.Sub(r.stalledAt).Abs() < stallStep {
		return
	}
	r.stalledAt = now
	r.stalls++
	m.reviseLocked(now)
}

// Penalty is the latency the record of server is worth here.
func (v *View) Penalty(server string, now time.Time) time.Duration {
	r := v.record(server, now)
	return penalty(r.stalls, r.hours)
}

// Stalls reports whether server let the traffic stall here within a HalfLife, or more often before it.
func (v *View) Stalls(server string, now time.Time) bool { return v.record(server, now).stalls >= 0.5 }

// record is the record of server here, faded to now.
func (v *View) record(server string, now time.Time) record {
	key := v.keys[server]
	if v.place == "" || key == "" {
		return record{}
	}
	v.memory.access.Lock()
	defer v.memory.access.Unlock()
	p := v.memory.places[v.place]
	if p == nil || p.servers[key] == nil {
		return record{}
	}
	r := *p.servers[key]
	r.fade(now.Round(0))
	return r
}

// sortedKeys are the keys of a map in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, cmp.Compare[string])
	return keys
}
