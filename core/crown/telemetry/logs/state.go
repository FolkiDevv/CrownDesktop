package logs

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

const (
	// Section is the name of the state section of the pending bundle in the telemetry state blob (#96).
	Section = "logs"

	// MaxAge is how long a bundle waits at most (spec: «не дольше 7 дней»).
	MaxAge = 7 * 24 * time.Hour

	// MaxAnswerBytes is the body of a `/v1/logs` answer that is read at most.
	MaxAnswerBytes = 4 * 1024

	// stateVersion is the format of the saved section.
	stateVersion = 1
)

// Pending is the one bundle waiting to go (design D5: «метаданные ожидающего Пакета журнала»), with its zip: the core
// keeps it in memory, the GUI saves it with the state. T is when it was stored and TriedT when an attempt last tried
// to send it (ms UTC, 0: never).
type Pending struct {
	ID         string     `json:"id"`
	Zip        []byte     `json:"zip"`
	T          int64      `json:"t"`
	Reason     Reason     `json:"reason"`
	Identities []Identity `json:"identities"`
	TriedT     int64      `json:"tried_t,omitempty"`
}

// Last is the backend's answer to the last bundle that left: its short number LogID (200), or the Code it was refused
// with (400, 403, 413, 429).
type Last struct {
	ID    string `json:"id"`
	T     int64  `json:"t"`
	LogID string `json:"log_id,omitempty"`
	Code  int    `json:"code,omitempty"`
}

// State is the pending bundle and the answer to the last one sent; safe for concurrent use. The zero value is empty
// and ready.
type State struct {
	mu      sync.Mutex
	pending *Pending
	last    *Last
}

func ms(t time.Time) int64 { return t.UnixMilli() }

// metaOf reads `meta.json` of a bundle zip: the id and the pairs its headers must carry. A zip that is not of the
// bundle's shape (other names, duplicates, other methods, encryption, zip64) is refused.
func metaOf(bundle []byte) (Meta, error) {
	reader, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		return Meta{}, fmt.Errorf("%w: %w", ErrMeta, err)
	}
	seen := map[string]bool{}
	for _, f := range reader.File {
		if !isName(f.Name) || seen[f.Name] {
			return Meta{}, fmt.Errorf("%w: file %q", ErrMeta, f.Name)
		}
		seen[f.Name] = true
		if err := plainEntry(f); err != nil {
			return Meta{}, fmt.Errorf("%w: %w", ErrMeta, err)
		}
	}
	for _, f := range reader.File {
		if f.Name != MetaName {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return Meta{}, fmt.Errorf("%w: %w", ErrMeta, err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, MaxMetaBytes+1))
		rc.Close()
		if err != nil || len(data) > MaxMetaBytes {
			return Meta{}, fmt.Errorf("%w: meta.json unreadable", ErrMeta)
		}
		var meta Meta
		if err := json.Unmarshal(data, &meta); err != nil {
			return Meta{}, fmt.Errorf("%w: %w", ErrMeta, err)
		}
		return meta.normalized()
	}
	return Meta{}, fmt.Errorf("%w: no meta.json", ErrMeta)
}

// Put makes bundle (made by [Build] or [FromRepairArchive]) the one pending bundle at now, and returns the one it
// replaced (nil: none). Its id, pairs and reason are read from its own `meta.json`, so the headers it goes with are
// always those of the file.
func (s *State) Put(bundle []byte, now time.Time) (replaced *Pending, err error) {
	if len(bundle) > MaxBytes {
		return nil, ErrTooLarge
	}
	meta, err := metaOf(bundle)
	if err != nil {
		return nil, err
	}
	pending := &Pending{
		ID: meta.ID, Zip: bytes.Clone(bundle), T: ms(now), Reason: meta.Reason, Identities: meta.Identities,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.pending
	s.pending = pending
	if old != nil && old.ID == pending.ID {
		old = nil
	}
	return clonePending(old), nil
}

// Pending is the pending bundle, nil when none waits.
func (s *State) Pending() *Pending {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clonePending(s.pending)
}

// Last is the answer to the last bundle that left, nil when none.
func (s *State) Last() *Last {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		return nil
	}
	last := *s.last
	return &last
}

func clonePending(p *Pending) *Pending {
	if p == nil {
		return nil
	}
	c := *p
	c.Identities = append([]Identity(nil), p.Identities...)
	return &c
}

// Expired reports whether p is older than [MaxAge] at now, or the clock went back past its making by as much.
func (p *Pending) Expired(now time.Time) bool {
	n, age := ms(now), MaxAge.Milliseconds()
	return n-p.T > age || n < p.T-age
}

// Tried records that an attempt tried bundle id at now and it stays (507, another code, no answer).
func (s *State) Tried(id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil && s.pending.ID == id {
		s.pending.TriedT = ms(now)
	}
}

// AttemptEnded records that an attempt that began at startedAt ended at now: the pending bundle stored before it began
// was tried, whether the attempt reached the bundle or stopped earlier (no network, 429/503, Retry-After). Its button
// then says «Отправим, когда появится связь» instead of waiting out its time. A bundle stored during the attempt is
// left alone: the next attempt is its own.
func (s *State) AttemptEnded(startedAt, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil && s.pending.T <= ms(startedAt) {
		s.pending.TriedT = ms(now)
	}
}

// Done takes bundle id out of the queue: logID on a 200, code when refused (400, 403, 413, 429), neither when it
// expired or could not go. It leaves only if it is still the pending one (a newer bundle may have replaced it
// meanwhile: the newer one stays); the answer is kept either way, for a button still waiting for id. Returns whether
// it left.
func (s *State) Done(id string, now time.Time, logID string, code int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if logID != "" || code != 0 {
		s.last = &Last{ID: id, T: ms(now), LogID: logID, Code: code}
	}
	if s.pending == nil || s.pending.ID != id {
		return false
	}
	s.pending = nil
	return true
}

// Clear drops the pending bundle (the farewell ended) and returns it.
func (s *State) Clear() *Pending {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending
	s.pending = nil
	return p
}

// OutcomeKind is what the button waiting for a bundle sees.
type OutcomeKind int

const (
	// Waiting: not tried since the press yet.
	Waiting OutcomeKind = iota
	// Sent: the backend gave its number.
	Sent
	// Refused: the backend refused it (400, 403, 413, 429).
	Refused
	// Later: tried and still waiting (507, no answer), or no longer the pending one: «отправим, когда появится связь».
	Later
)

// Outcome is what the button waiting for a bundle sees: LogID for [Sent], Code for [Refused].
type Outcome struct {
	Kind  OutcomeKind
	LogID string
	Code  int
}

// Outcome is what the button waiting for bundle id, pressed at since, sees now.
func (s *State) Outcome(id string, since time.Time) Outcome {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last != nil && s.last.ID == id {
		switch {
		case s.last.LogID != "":
			return Outcome{Kind: Sent, LogID: s.last.LogID}
		case s.last.Code != 0:
			return Outcome{Kind: Refused, Code: s.last.Code}
		default:
			return Outcome{Kind: Later}
		}
	}
	switch {
	case s.pending == nil || s.pending.ID != id:
		return Outcome{Kind: Later}
	case s.pending.TriedT != 0 && s.pending.TriedT >= ms(since):
		return Outcome{Kind: Later}
	}
	return Outcome{Kind: Waiting}
}

// ReactionKind is what an answer of `/v1/logs` does to the bundle.
type ReactionKind int

const (
	// Accepted: 200 with `{log_id}` — the number for the user, the bundle goes.
	Accepted ReactionKind = iota
	// Dropped: 400, 403, 413, 429 — the bundle goes.
	Dropped
	// Kept: 507, a 200 without a readable number and any other code — the bundle waits (at most [MaxAge]).
	Kept
)

// Reaction is what an answer does: LogID for [Accepted], Error the contract's error code when the body has one.
type Reaction struct {
	Kind  ReactionKind
	Code  int
	LogID string
	Error string
}

// React is the reaction to an answer of `/v1/logs` with code and body (contract, design D10).
func React(code int, body []byte) Reaction {
	switch code {
	case 200:
		var answer struct {
			LogID any `json:"log_id"`
		}
		if json.Unmarshal(body, &answer) == nil {
			if id, ok := answer.LogID.(string); ok && id != "" && len(id) <= 64 {
				return Reaction{Kind: Accepted, Code: code, LogID: id}
			}
		}
		return Reaction{Kind: Kept, Code: code}
	case 400, 403, 413, 429:
		return Reaction{Kind: Dropped, Code: code, Error: errorCode(body)}
	}
	return Reaction{Kind: Kept, Code: code, Error: errorCode(body)}
}

// errorCode is `error` of the contract's `Error` body, cut and printable; empty when there is none.
func errorCode(body []byte) string {
	var answer struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return ""
	}
	text, _ := answer.Error.(string)
	return printable(text, 64)
}

// printable keeps the characters a number shown to the user may have, at most n of them.
func printable(text string, n int) string {
	var b strings.Builder
	for _, r := range text {
		if b.Len() >= n {
			break
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.", r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// PostFunc sends one bundle to `/v1/logs` with these headers (and `Content-Type: application/zip`) over the route of
// the attempt and returns the HTTP status and at most [MaxAnswerBytes] of the body. An error is no answer at all (no
// network, a timeout): the bundle waits.
type PostFunc func(ctx context.Context, headers map[string]string, body []byte) (code int, answer []byte, err error)

// Step is what [State.Send] did: Waiting when a bundle is still pending after it, Note a line for the log.
type Step struct {
	Waiting bool
	Note    string
}

// Send is the bundle step of an attempt (and of a farewell): the pending bundle through post. 200 → the number is kept
// for the button and the bundle goes; 400, 403, 413, 429 → it goes; 507, another code, no answer → it waits for the
// next attempt (at most [MaxAge]), and the next attempt sends it again with the same `Crown-Log-Id` (the backend then
// gives the same number). The headers come from the pairs its `meta.json` was written with. now gives the time.
func (s *State) Send(ctx context.Context, post PostFunc, now func() time.Time) Step {
	p := s.Pending()
	if p == nil {
		return Step{}
	}
	// Put and Load already refuse an oversized zip and bad pairs: these stay as a guard, as in sendPending of Kotlin.
	drop := ""
	switch {
	case p.Expired(now()):
		drop = "over 7 days"
	case len(p.Zip) > MaxBytes:
		drop = "too large"
	case !sendable(p.Identities):
		drop = "pairs the backend refuses"
	}
	if drop != "" {
		s.Done(p.ID, now(), "", 0)
		return Step{Note: "log dropped: " + drop}
	}
	code, body, err := post(ctx, Headers(p.ID, p.Identities), p.Zip)
	done := now()
	if err != nil {
		s.Tried(p.ID, done)
		return Step{Waiting: true, Note: "log: no answer"}
	}
	if len(body) > MaxAnswerBytes {
		body = body[:MaxAnswerBytes]
	}
	reaction := React(code, body)
	switch reaction.Kind {
	case Accepted:
		// The number is shown to the user: printable characters only, whatever the server sent.
		number := printable(reaction.LogID, 64)
		if number == "" {
			number = "?"
		}
		s.Done(p.ID, done, number, 0)
		return Step{Waiting: s.Pending() != nil, Note: "log sent: number " + number}
	case Dropped:
		s.Done(p.ID, done, "", reaction.Code)
		return Step{Waiting: s.Pending() != nil, Note: fmt.Sprintf("log refused: %d %s", reaction.Code, reaction.Error)}
	}
	s.Tried(p.ID, done)
	return Step{Waiting: true, Note: fmt.Sprintf("log kept: %d %s", reaction.Code, reaction.Error)}
}

// validLast reports whether l is an answer Send stores: a printable number, or one of the refusing codes.
func validLast(l *Last) bool {
	if l.LogID != "" {
		return l.Code == 0 && (l.LogID == "?" || l.LogID == printable(l.LogID, 64))
	}
	switch l.Code {
	case 400, 403, 413, 429:
		return true
	}
	return false
}

// saved is the section as the GUI saves it.
type saved struct {
	V       int      `json:"v"`
	Pending *Pending `json:"pending,omitempty"`
	Last    *Last    `json:"last,omitempty"`
}

// ErrState is a saved section that cannot be read back: another format, broken JSON, a pending bundle that is not one.
var ErrState = errors.New("logs: bad state")

// Save is the section [Section] of the state blob: the pending bundle with its zip and the last answer.
func (s *State) Save() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.Marshal(saved{V: stateVersion, Pending: s.pending, Last: s.last})
}

// Load restores the section saved by [State.Save]. A broken or foreign section is refused and the state stays as it
// was.
func (s *State) Load(data []byte) error {
	var in saved
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("%w: %w", ErrState, err)
	}
	if in.V != stateVersion {
		return fmt.Errorf("%w: version %d", ErrState, in.V)
	}
	if p := in.Pending; p != nil {
		if !uuidForm.MatchString(p.ID) || len(p.Zip) == 0 || len(p.Zip) > MaxBytes {
			return fmt.Errorf("%w: pending bundle", ErrState)
		}
		meta, err := metaOf(p.Zip)
		if err != nil || meta.ID != p.ID {
			return fmt.Errorf("%w: pending bundle meta", ErrState)
		}
		// The headers go with the pairs of the file itself, whatever the section says.
		p.Identities, p.Reason = meta.Identities, meta.Reason
	}
	// The number is shown to the user: only what Send itself would have stored.
	if l := in.Last; l != nil && (!uuidForm.MatchString(l.ID) || !validLast(l)) {
		return fmt.Errorf("%w: last answer", ErrState)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending, s.last = in.Pending, in.Last
	return nil
}
