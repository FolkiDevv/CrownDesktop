package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
)

// Row states of the history.
const (
	StatePending = "pending"
	StateDone    = "done"
)

const (
	// LeaseMs is how long a claiming client owns its pending change before a resume may take it over.
	LeaseMs = 10 * 60 * 1000
	// MaxRows and MaxAgeMs bound the history (spec «История «Изменения администратора»»: 100 records, 90 days).
	MaxRows  = 100
	MaxAgeMs = 90 * 24 * 60 * 60 * 1000
	// RejectedPerDay is the most new rejected results a day (a sender without the key cannot fill the queue with
	// them).
	RejectedPerDay = 20
	// RejectedKeepMs is how long a reported rejection is remembered (one result per change and reason).
	RejectedKeepMs = 30 * 24 * 60 * 60 * 1000

	dayMs = 24 * 60 * 60 * 1000

	// stateVersion is the format of Save.
	stateVersion = 1
	// maxStateBytes bounds what Load accepts.
	maxStateBytes = 4 << 20
)

// Row is a history row.
type Row struct {
	ID         string `json:"id"`
	N          int64  `json:"n"`
	HWID       string `json:"hwid"`
	ReceivedAt int64  `json:"received_at"`
	State      string `json:"state"`
	LeaseUntil int64  `json:"lease_until"`
	Record     Record `json:"record"`
}

// copy is a deep copy of the row.
func (r *Row) copy() Row {
	c := *r
	c.Record = r.Record.clone()
	return c
}

// Pending is true while the change is not done.
func (r Row) Pending() bool { return r.State == StatePending }

// LastN is the highest n accepted for a HWID, with the pair it was last accepted for.
type LastN struct {
	HWID  string `json:"hwid"`
	LastN int64  `json:"last_n"`
	Sub   string `json:"sub"`
	At    int64  `json:"at"`
}

// Store is the client state of remote changes (design D5, D7): last_n per HWID, the history and the rejections
// already reported. It lives in the memory of the core; Save and Load give the bytes the GUI keeps (PR #63). Safe for
// concurrent use; every decision that matters is taken under one lock.
//
// last_n is per HWID across all its pairs (contract/vectors/README.md step 4): a HWID with nothing stored has 0, so a
// state restored on a device with another HWID starts from 0.
type Store struct {
	mu       sync.Mutex
	lastN    map[string]LastN
	history  map[string]*Row
	rejected map[string]int64
}

// NewStore makes an empty store.
func NewStore() *Store {
	return &Store{lastN: map[string]LastN{}, history: map[string]*Row{}, rejected: map[string]int64{}}
}

// LastN of hwid (0 when nothing is stored for it).
func (s *Store) LastN(hwid string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastN[hwid].LastN
}

// LastNFor is last_n of a /v1/sync request with hwids: the lowest of them, so no change of any of them is skipped.
func (s *Store) LastNFor(hwids []string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(hwids) == 0 {
		return 0
	}
	lowest := s.lastN[hwids[0]].LastN
	for _, h := range hwids[1:] {
		lowest = min(lowest, s.lastN[h].LastN)
	}
	return lowest
}

// Known tells whether id is in the history.
func (s *Store) Known(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.history[id]
	return ok
}

// LastNRows are the stored last_n, by HWID.
func (s *Store) LastNRows() []LastN {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]LastN, 0, len(s.lastN))
	for _, r := range s.lastN {
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].HWID < rows[j].HWID })
	return rows
}

// Claim takes change for this client, under one lock: the id is not known and n is above last_n of its HWID; then
// write puts the settings into the client's store and gives the history record; then the history row goes in as
// pending with a lease until now+leaseMs, last_n of the HWID becomes n, and the history is kept to MaxRows rows and
// MaxAgeMs. False, and nothing written, when the id is known or n is not above last_n. An error of write leaves
// nothing and is returned.
func (s *Store) Claim(change *Change, now, leaseMs int64, write func() (Record, error)) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.history[change.ID]; ok {
		return false, nil
	}
	if change.N <= s.lastN[change.HWID].LastN {
		return false, nil
	}
	record, err := write()
	if err != nil {
		return false, err
	}
	s.history[change.ID] = &Row{
		ID: change.ID, N: change.N, HWID: change.HWID, ReceivedAt: now, State: StatePending, LeaseUntil: now + leaseMs,
		Record: record.clone(),
	}
	s.lastN[change.HWID] = LastN{HWID: change.HWID, LastN: change.N, Sub: change.Sub, At: now}
	s.prune(now)
	return true, nil
}

// prune keeps the newest MaxRows rows younger than MaxAgeMs; a pending row is never removed. Under the lock.
func (s *Store) prune(now int64) {
	for id, r := range s.history {
		if r.ReceivedAt < now-MaxAgeMs && !r.Pending() {
			delete(s.history, id)
		}
	}
	rows := s.ordered()
	if len(rows) <= MaxRows {
		return
	}
	for _, r := range rows[MaxRows:] {
		if !r.Pending() {
			delete(s.history, r.ID)
		}
	}
}

// ordered is the history newest first (received_at, then n). Under the lock.
func (s *Store) ordered() []*Row {
	rows := make([]*Row, 0, len(s.history))
	for _, r := range s.history {
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ReceivedAt != rows[j].ReceivedAt {
			return rows[i].ReceivedAt > rows[j].ReceivedAt
		}
		return rows[i].N > rows[j].N
	})
	return rows
}

// Update stores the progress of a claimed change (state pending or done); leaseUntil keeps a resume off it. False
// when the row is gone.
func (s *Store) Update(id string, record Record, state string, leaseUntil int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.history[id]
	if !ok {
		return false
	}
	r.Record, r.State, r.LeaseUntil = record.clone(), state, leaseUntil
	return true
}

// TakeOver moves the lease of a pending row whose lease ran out (the client died in the middle), so only one resume
// takes it. Nil when it is not pending or its lease still runs.
func (s *Store) TakeOver(id string, now, leaseMs int64) *Row {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.history[id]
	if !ok || !r.Pending() || r.LeaseUntil > now {
		return nil
	}
	r.LeaseUntil = now + leaseMs
	c := r.copy()
	return &c
}

// Stale are the pending rows whose lease ran out, by n.
func (s *Store) Stale(now int64) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rows []*Row
	for _, r := range s.history {
		if r.Pending() && r.LeaseUntil <= now {
			rows = append(rows, r)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].N < rows[j].N })
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}

// Row is a copy of the history row of id, or nil.
func (s *Store) Row(id string) *Row {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.history[id]
	if !ok {
		return nil
	}
	c := r.copy()
	return &c
}

// History is a copy of the history, newest first.
func (s *Store) History() []Row {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.ordered()
	out := make([]Row, len(rows))
	for i, r := range rows {
		out[i] = r.copy()
	}
	return out
}

// ReportRejected queues the rejected result of plan through queue when it is due, and remembers it only when queue
// says it was queued (true): one result per change and reason (a tampered copy with bad_signature must not hide the
// real reason of the true change later), a replay of a known id never (it was answered when it was accepted), and at
// most RejectedPerDay new ones in 24 h. queue runs under the store's lock: it must not block or call the store. The answer is
// whether the result was queued.
func (s *Store) ReportRejected(plan Plan, now int64, queue func() bool) bool {
	if plan.Status != StatusRejected || len(plan.Reasons) == 0 {
		return false
	}
	reason := plan.Reasons[0]
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.history[plan.ChangeID]; known && reason == ReasonReplay {
		return false
	}
	key := reason + ":" + plan.ChangeID
	if _, done := s.rejected[key]; done {
		return false
	}
	today := 0
	for k, at := range s.rejected {
		// A key from a clock that ran ahead more than a day is dropped (it cannot block results for weeks); one up to
		// a day ahead still counts, so stepping the clock back earns no new slots.
		if at < now-RejectedKeepMs || at > now+dayMs {
			delete(s.rejected, k)
		} else if at > now-dayMs {
			today++
		}
	}
	if today >= RejectedPerDay || !queue() {
		return false
	}
	s.rejected[key] = now
	return true
}

// savedState is the format of Save.
type savedState struct {
	Version  int              `json:"v"`
	LastN    []LastN          `json:"last_n"`
	History  []Row            `json:"history"`
	Rejected map[string]int64 `json:"rejected"`
}

// Save gives the state as bytes for the GUI to keep. An error (a record with a value that is not JSON) leaves the
// kept bytes as they were.
func (s *Store) Save() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := savedState{Version: stateVersion, LastN: []LastN{}, History: []Row{}, Rejected: map[string]int64{}}
	for _, r := range s.lastN {
		state.LastN = append(state.LastN, r)
	}
	sort.Slice(state.LastN, func(i, j int) bool { return state.LastN[i].HWID < state.LastN[j].HWID })
	for _, r := range s.ordered() {
		state.History = append(state.History, r.copy())
	}
	for k, v := range s.rejected {
		state.Rejected[k] = v
	}
	return json.Marshal(state)
}

var errState = errors.New("remote: bad state")

// Load replaces the state with what Save gave. A broken or foreign blob is refused with an error and the state stays
// as it was.
func (s *Store) Load(data []byte) error {
	if len(data) > maxStateBytes {
		return errState
	}
	var state savedState
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("%w: %v", errState, err)
	}
	if state.Version != stateVersion {
		return fmt.Errorf("%w: version %d", errState, state.Version)
	}
	lastN := map[string]LastN{}
	for _, r := range state.LastN {
		if r.HWID == "" || r.LastN < 1 {
			return fmt.Errorf("%w: last_n", errState)
		}
		if _, dup := lastN[r.HWID]; dup {
			return fmt.Errorf("%w: last_n", errState)
		}
		lastN[r.HWID] = r
	}
	history := map[string]*Row{}
	for i := range state.History {
		r := state.History[i]
		if !uuidPattern.MatchString(r.ID) || r.N < 1 || !slices.Contains([]string{StatePending, StateDone}, r.State) {
			return fmt.Errorf("%w: history", errState)
		}
		if _, dup := history[r.ID]; dup {
			return fmt.Errorf("%w: history", errState)
		}
		history[r.ID] = &r
	}
	rejected := map[string]int64{}
	for k, v := range state.Rejected {
		rejected[k] = v
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastN, s.history, s.rejected = lastN, history, rejected
	return nil
}
