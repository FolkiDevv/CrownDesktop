package experience

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

// The kept form of the memory: JSON, for the client to store as it is (core/crown/api). Every name in it is a digest.
type storedMemory struct {
	Version int                    `json:"v"`
	Places  map[string]storedPlace `json:"places"`
}

type storedPlace struct {
	Seen    int64                   `json:"seen"`
	Servers map[string]storedRecord `json:"servers,omitempty"`
	Picks   map[string]storedPick   `json:"picks,omitempty"`
}

type storedRecord struct {
	At     int64   `json:"at"`
	Hours  float64 `json:"hours"`
	Stalls float64 `json:"stalls"`
}

type storedPick struct {
	At     int64  `json:"at"`
	Server string `json:"server"`
}

const (
	storeVersion = 1
	// MaxStored is the most bytes Import reads.
	MaxStored = 4 << 20
	// A record above these is no record of this package: at the HalfLife a server that never rests stays under maxHours,
	// and one that stalls every stallStep under maxStalls.
	maxHours, maxStalls = 200.0, 10000.0
	// leastWeight is the record not worth keeping any more.
	leastWeight = 0.01
)

// Export is the memory to keep, and the revision it is of. It is empty at revision 0, before the memory was
// given or learned anything: what was kept before stays then.
func (m *Memory) Export(now time.Time) (data []byte, revision int64) {
	now = now.Round(0)
	m.access.Lock()
	defer m.access.Unlock()
	stored := storedMemory{Version: storeVersion, Places: map[string]storedPlace{}}
	for key, p := range m.places {
		sp := storedPlace{Seen: p.seen.Unix(), Servers: map[string]storedRecord{}, Picks: map[string]storedPick{}}
		for server, r := range p.servers {
			r.fade(now)
			if r.weight() >= leastWeight {
				sp.Servers[server] = storedRecord{At: r.at.Unix(), Hours: round(r.hours), Stalls: round(r.stalls)}
			}
		}
		for policy, last := range p.picks {
			if now.Sub(last.at) <= pickAge {
				sp.Picks[policy] = storedPick{At: last.at.Unix(), Server: last.server}
			}
		}
		if len(sp.Servers)+len(sp.Picks) > 0 {
			stored.Places[key] = sp
		}
	}
	if m.revision == 0 && len(stored.Places) == 0 {
		return nil, 0
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return nil, m.revision // no value here fails to marshal
	}
	return data, m.revision
}

func round(x float64) float64 { return math.Round(x*1e4) / 1e4 }

// Import reads what Export kept into a new memory; empty data is none. A memory that has read a copy or learned something
// reads no more: it is newer than any copy of it, and a late one would bring back what it has dropped. A time in the
// future (the clock was set back) counts as now, or the record would not fade until then. What is out of bounds is left
// out; data of another form is an error and adds nothing.
func (m *Memory) Import(data []byte, now time.Time) error {
	if len(data) == 0 {
		return nil
	}
	if len(data) > MaxStored {
		return errors.New("experience: too much data")
	}
	var stored storedMemory
	if err := json.Unmarshal(data, &stored); err != nil {
		return fmt.Errorf("experience: %w", err)
	}
	if stored.Version != storeVersion {
		return fmt.Errorf("experience: version %d", stored.Version)
	}
	now = now.Round(0)
	// The ones seen last, before anything waits for the memory.
	keys := slices.DeleteFunc(sortedKeys(stored.Places), func(key string) bool { return !isDigest(key) })
	slices.SortStableFunc(keys, func(a, b string) int {
		return past(stored.Places[b].Seen, now).Compare(past(stored.Places[a].Seen, now))
	})
	m.access.Lock()
	defer m.access.Unlock()
	if m.revision != 0 {
		return nil
	}
	for _, key := range keys[:min(len(keys), maxPlaces)] {
		sp := stored.Places[key]
		p := &place{seen: past(sp.Seen, now), servers: map[string]*record{}, picks: map[string]pick{}}
		for _, server := range sortedKeys(sp.Servers) {
			if sr := sp.Servers[server]; len(p.servers) < maxServers && isDigest(server) && sr.valid() {
				p.servers[server] = &record{stalls: sr.Stalls, hours: sr.Hours, at: past(sr.At, now)}
			}
		}
		for _, policy := range sortedKeys(sp.Picks) {
			if last := sp.Picks[policy]; len(p.picks) < maxPicks && isDigest(policy) && isDigest(last.Server) {
				p.picks[policy] = pick{last.Server, past(last.At, now)}
			}
		}
		if len(p.servers)+len(p.picks) > 0 {
			m.places[key] = p
		}
	}
	m.reviseLocked(now)
	return nil
}

func isDigest(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == 2*digestSize
}

func past(unix int64, now time.Time) time.Time {
	if t := time.Unix(unix, 0); unix > 0 && t.Before(now) {
		return t
	}
	return now
}

func (r storedRecord) valid() bool {
	return r.Hours >= 0 && r.Hours <= maxHours && r.Stalls >= 0 && r.Stalls <= maxStalls
}
