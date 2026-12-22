package sender

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"time"

	"ThroneCore/crown/telemetry"
)

// The leaderboard of the game (FolkiDevv/CrownDesktop#240): POST /v1/runner of contract 1.4.0 reads the board, submits
// the score of a finished run and sets the public nickname. Only with telemetry on, with the pairs of the own
// subscriptions as the device's identity; nothing of it is queued, kept for later or sent by a farewell.

const (
	// MaxRunnerScore is the highest score the contract takes.
	MaxRunnerScore = 1_000_000
	// RunnerTimeout bounds one call, the wait for a running attempt included.
	RunnerTimeout = 10 * time.Second
	// runnerTop is the most scores the board lists.
	runnerTop = 10
	// maxRunnerBytes bounds the board's answer: ten scores and nicknames are under a kilobyte.
	maxRunnerBytes = 4096
)

// runnerName is a nickname of the contract: 2 to 16 Latin or Cyrillic letters, digits, _ and -.
var runnerName = regexp.MustCompile(`^[A-Za-zА-Яа-яЁё0-9_-]{2,16}$`)

var (
	errRunnerScore       = errors.New("runner: invalid score")
	errRunnerNickname    = errors.New("runner: invalid nickname")
	errRunnerOff         = errors.New("runner: telemetry unavailable")
	errRunnerUnavailable = errors.New("runner: leaderboard unavailable")
)

// RunnerBoard is the board as the caller sees it. It holds no identity or subscription data of anyone.
type RunnerBoard struct {
	// Top: at most ten best scores, one per device, descending; Nicknames: their nicknames in the same order.
	Top       []int32
	Nicknames []string
	// Nickname: the caller's, "" before its first score or rename.
	Nickname string
	// Best: the caller's best score, 0 for none; Rank: one plus the number of better scores, 0 without a score.
	Best int32
	Rank int64
}

// valid: the board is one the contract allows. The caller comes first among equal scores, so a best within the top is
// at its own place there under its own nickname.
func (b RunnerBoard) valid() bool {
	if len(b.Top) > runnerTop || len(b.Top) != len(b.Nicknames) || b.Best < 0 || b.Best > MaxRunnerScore || b.Rank < 0 ||
		(b.Best == 0) != (b.Rank == 0) {
		return false
	}
	if (b.Nickname != "" || b.Best > 0) && !runnerName.MatchString(b.Nickname) {
		return false
	}
	better := 0
	for i, score := range b.Top {
		if !runnerName.MatchString(b.Nicknames[i]) || score <= 0 || score > MaxRunnerScore || (i > 0 && score > b.Top[i-1]) {
			return false
		}
		if score > b.Best {
			better++
		}
	}
	switch {
	case b.Best == 0:
		return true
	case better == runnerTop:
		return b.Rank > runnerTop
	default:
		return b.Rank == int64(better)+1 && better < len(b.Top) && b.Top[better] == b.Best && b.Nicknames[better] == b.Nickname
	}
}

// Runner reads the board, with score > 0 submits a finished run, with a nickname sets the caller's. It fails with
// telemetry off or switched off meanwhile, during a Retry-After of the backend, without an answer and on an answer the
// contract does not allow (an older backend without /v1/runner answers 404).
func (s *Sender) Runner(ctx context.Context, score int32, nickname string) (RunnerBoard, error) {
	if nickname != "" && !runnerName.MatchString(nickname) {
		return RunnerBoard{}, errRunnerNickname
	}
	if score < 0 || score > MaxRunnerScore {
		return RunnerBoard{}, errRunnerScore
	}
	pairs, consent := s.t.RunnerConsent()
	if len(pairs) == 0 {
		return RunnerBoard{}, errRunnerOff
	}
	ctx, cancel := context.WithTimeout(ctx, RunnerTimeout)
	defer cancel()
	select {
	case s.attempting <- struct{}{}:
	case <-consent.Done():
		return RunnerBoard{}, errRunnerOff
	case <-ctx.Done():
		return RunnerBoard{}, ctx.Err()
	}
	defer func() { <-s.attempting }()
	if consent.Err() != nil {
		return RunnerBoard{}, errRunnerOff
	}
	if s.mustWait(s.now()) {
		return RunnerBoard{}, errRunnerUnavailable
	}

	body, err := json.Marshal(struct {
		Schema     int                  `json:"schema"`
		Identities []telemetry.Identity `json:"identities"`
		Score      int32                `json:"score,omitempty"`
		Nickname   string               `json:"nickname,omitempty"`
	}{telemetry.Schema, pairs, score, nickname})
	if err != nil {
		return RunnerBoard{}, err
	}
	compressed := gzipBytes(body)
	// Derive the transport context directly from consent so SetDevice cancels
	// the request even during connection setup. Keep the caller's deadline too.
	deadline, _ := ctx.Deadline() // WithTimeout above always sets one.
	sendCtx, stopSend := context.WithDeadline(consent, deadline)
	defer stopSend()
	stop := context.AfterFunc(ctx, stopSend)
	defer stop()
	if err := ctx.Err(); err != nil {
		return RunnerBoard{}, err
	}
	a := attemptRun{s: s, ctx: sendCtx, paths: plan(s.currentRoutes())}
	answer, err := a.post(func(Path) request {
		return request{endpoint: "/v1/runner", body: compressed, gzipped: true, maxBody: maxRunnerBytes}
	})
	if a.current != nil {
		a.current.close()
	}
	if consent.Err() != nil {
		return RunnerBoard{}, errRunnerOff
	}
	if err != nil {
		return RunnerBoard{}, errRunnerUnavailable
	}
	if answer.Code == 429 || answer.Code == 503 {
		// The backend's pause holds for every request of the device; the attempt status stays the sender's own.
		s.holdOff(retryAfter(answer.RetryAfter))
		log.Printf("telemetry: runner answered %d", answer.Code)
		return RunnerBoard{}, errRunnerUnavailable
	}
	return runnerBoardOf(answer)
}

// runnerBoardOf is the board of a 200. A missing field is a malformed answer; zero is a valid result without a score.
func runnerBoardOf(answer Answer) (RunnerBoard, error) {
	var wire struct {
		Top       []int32  `json:"top"`
		Nicknames []string `json:"nicknames"`
		Nickname  *string  `json:"nickname"`
		Best      *int32   `json:"best"`
		Rank      *int64   `json:"rank"`
	}
	if answer.Code != 200 || json.Unmarshal(answer.Body, &wire) != nil || wire.Top == nil || wire.Nicknames == nil ||
		wire.Nickname == nil || wire.Best == nil || wire.Rank == nil {
		return RunnerBoard{}, errRunnerUnavailable
	}
	board := RunnerBoard{Top: wire.Top, Nicknames: wire.Nicknames, Nickname: *wire.Nickname, Best: *wire.Best, Rank: *wire.Rank}
	if !board.valid() {
		return RunnerBoard{}, errRunnerUnavailable
	}
	return board, nil
}

// holdOff: nothing goes to the backend for d, a Retry-After, as waitFor sets it; 0 changes nothing. The schedule's
// next timed attempt waits for it on its own (admit, delayAfter).
func (s *Sender) holdOff(d time.Duration) {
	if d <= 0 {
		return
	}
	s.access.Lock()
	s.st.NotBefore = s.now().Add(d).UnixMilli()
	s.access.Unlock()
	s.changed()
}
