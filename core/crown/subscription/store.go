package subscription

import (
	"context"
	"errors"
	"sync"
	"time"
)

// StateVersion is the version of State this package writes.
const StateVersion = 1

// Group is one subscription with its records. URL holds the token: keep it out of logs and show Host.
type Group struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	Host string `json:"host"`
	// Own marks «Мои серверы»: servers the user imported one by one. It has no URL and is never fetched.
	Own bool `json:"own,omitempty"`
	// UserAgent is the subscription's own User-Agent; "" for the default.
	UserAgent string   `json:"user_agent,omitempty"`
	Records   []Record `json:"records"`
	// Selected is the chosen record's ID; 0: none.
	Selected int64 `json:"selected,omitempty"`
	Info     Info  `json:"info"`
	// IntervalHours is the user's own update interval; 0: the provider's or the default.
	IntervalHours int       `json:"interval_hours,omitempty"`
	UpdatedAt     time.Time `json:"updated_at,omitempty"`
	// TriedAt and Failure are the last attempt that did not apply, for the retry and the Сообщение подписки.
	TriedAt time.Time   `json:"tried_at,omitempty"`
	Failure FailureKind `json:"failure,omitempty"`
	Notice  string      `json:"notice,omitempty"`
}

// Record finds a record by ID.
func (g *Group) Record(id int64) (Record, bool) {
	for _, r := range g.Records {
		if r.ID == id {
			return r, true
		}
	}
	return Record{}, false
}

// State is everything this package keeps: the groups and the next free ID. #299 owns where it lives.
type State struct {
	Version int     `json:"version"`
	NextID  int64   `json:"next_id"`
	Groups  []Group `json:"groups"`
}

// Group finds a group by ID.
func (s *State) Group(id int64) *Group {
	for i := range s.Groups {
		if s.Groups[i].ID == id {
			return &s.Groups[i]
		}
	}
	return nil
}

// OwnGroup finds «Мои серверы»; nil until the first server is added.
func (s *State) OwnGroup() *Group {
	for i := range s.Groups {
		if s.Groups[i].Own {
			return &s.Groups[i]
		}
	}
	return nil
}

// allocate gives the next free ID: higher than any ID in the state, so a damaged counter never reuses one.
func (s *State) allocate() int64 {
	highest := s.NextID - 1
	for _, g := range s.Groups {
		highest = max(highest, g.ID)
		for _, r := range g.Records {
			highest = max(highest, r.ID)
		}
	}
	s.NextID = highest + 2
	return highest + 1
}

// Store keeps State. Save must be atomic: a failed Save leaves the previous State readable. The storage of #299 is to
// implement it; MemoryStore serves tests and the first path.
type Store interface {
	Load(ctx context.Context) (State, error)
	Save(ctx context.Context, state State) error
}

// ErrNoGroup: the group is not in the state.
var ErrNoGroup = errors.New("subscription: no such group")

// MemoryStore keeps State in memory. It copies on Load and Save, as a real store would.
type MemoryStore struct {
	mu    sync.Mutex
	state State
	// SaveErr, when set, makes Save fail (tests of a failed write).
	SaveErr error
}

func (m *MemoryStore) Load(context.Context) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneState(m.state), nil
}

func (m *MemoryStore) Save(_ context.Context, state State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.SaveErr != nil {
		return m.SaveErr
	}
	state.Version = StateVersion
	m.state = cloneState(state)
	return nil
}

func cloneState(s State) State {
	out := s
	out.Groups = make([]Group, len(s.Groups))
	for i, g := range s.Groups {
		g.Records = append([]Record(nil), g.Records...)
		for j, r := range g.Records {
			if r.Server != nil {
				server := *r.Server
				g.Records[j].Server = &server
			}
		}
		out.Groups[i] = g
	}
	return out
}
