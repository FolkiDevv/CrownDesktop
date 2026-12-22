package sender

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The nickname rule is the contract's pattern, for the request and the board alike.
func TestRunnerNameIsTheContracts(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "contract", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "pattern: '" + runnerName.String() + "'"; strings.Count(string(raw), want) != 2 {
		t.Fatalf("%q is not the contract's nickname pattern", runnerName)
	}
}

// A read, a score and a rename each go as one /v1/runner request of the contract's envelope, and take the board back.
func TestRunnerReadSubmitRename(t *testing.T) {
	e := newEnv(t)
	ok := reply{code: 200, body: fixture(t, "runner.200.json")}
	e.b.answer("/v1/runner", ok, ok, ok)
	calls := []struct {
		score int32
		name  string
	}{{0, ""}, {360, ""}, {0, "Nova"}}
	for _, call := range calls {
		board, err := e.s.Runner(context.Background(), call.score, call.name)
		if err != nil || board.Rank != 3 || board.Best != 360 || len(board.Top) != 10 || board.Nickname != "Nova" ||
			board.Nicknames[2] != "Nova" || board.Nicknames[1] != "Метеор" {
			t.Fatal(board, err)
		}
	}
	requests := e.b.took()
	if len(requests) != len(calls) {
		t.Fatal(e.b.paths())
	}
	for i, r := range requests {
		j := r.json(t)
		identities, _ := j["identities"].([]any)
		if r.path != "/v1/runner" || r.header.Get("Content-Encoding") != "gzip" || j["schema"] != 1.0 || len(identities) != 1 {
			t.Fatalf("envelope %d: %s %v", i, r.path, j)
		}
		pair, _ := identities[0].(map[string]any)
		if pair["hwid"] != testHWID || len(pair) != 2 {
			t.Fatalf("identity %d: %v", i, pair)
		}
		score, hasScore := j["score"]
		if hasScore != (calls[i].score != 0) || hasScore && score != float64(calls[i].score) {
			t.Fatalf("score %d: %v", i, j)
		}
		name, hasName := j["nickname"]
		if hasName != (calls[i].name != "") || hasName && name != calls[i].name {
			t.Fatalf("nickname %d: %v", i, j)
		}
		if len(j) != 2+btoi(hasScore)+btoi(hasName) {
			t.Fatalf("extra fields %d: %v", i, j)
		}
	}
	// The leaderboard is no attempt of the sender: the «Телеметрия» status stays as it was.
	if status := e.tm.Status(); status.LastDeliveryT != 0 || status.LastFailureT != 0 {
		t.Fatalf("%+v", status)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Invalid input and no consent send nothing: telemetry off, a farewell running. A build without the backend's address
// is TestTelemetryWithoutABackendIsOff of core/crown/api.
func TestRunnerRefusesWithoutSending(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{"<b>", "a", "seventeen_letters", "Nova Star", "név"} {
		if _, err := e.s.Runner(context.Background(), 0, name); !errors.Is(err, errRunnerNickname) {
			t.Fatal(name, err)
		}
	}
	for _, score := range []int32{-1, MaxRunnerScore + 1} {
		if _, err := e.s.Runner(context.Background(), score, ""); !errors.Is(err, errRunnerScore) {
			t.Fatal(score, err)
		}
	}
	// The last own subscription went: telemetry is off and the farewell runs; its pairs stay but carry no consent.
	setDevice(e.tm)
	if e.tm.Enabled() || len(e.tm.Pairs()) == 0 {
		t.Fatal("expected a farewell with pairs")
	}
	for _, score := range []int32{0, 500} {
		if _, err := e.s.Runner(context.Background(), score, "Ёжик"); !errors.Is(err, errRunnerOff) {
			t.Fatal(score, err)
		}
	}
	if paths := e.b.paths(); paths != "" {
		t.Fatal(paths)
	}

}

// The route provider runs once for the plan, then again before opening each path.
// Change consent at the last lookup, after the sender has acquired its slot and
// built the body. The first path failing must not authorize a fallback.
func TestRunnerConsentBeforeEachSend(t *testing.T) {
	for _, change := range []string{"off", "different pairs", "off and back on", "same pairs"} {
		for _, path := range []Path{PathCore, PathDirect} {
			t.Run(change+"/"+path.Key(), func(t *testing.T) {
				e := newEnv(t)
				core := dialTo{addr: e.b.addr(), fail: path == PathDirect}
				direct := dialTo{addr: e.b.addr()}
				lookups := 0
				e.s.SetRoutes(func() Routes {
					lookups++
					if lookups == 2 && path == PathCore || lookups == 3 && path == PathDirect {
						switch change {
						case "off":
							setDevice(e.tm)
						case "different pairs":
							setDevice(e.tm, ownURL+"2")
						case "off and back on":
							setDevice(e.tm)
							setDevice(e.tm, ownURL)
						case "same pairs":
							setDevice(e.tm, ownURL)
						}
					}
					return Routes{Core: core.dial, Direct: direct.dial}
				})
				e.b.answer("/v1/runner", reply{code: 200, body: fixture(t, "runner.200.json")})
				_, err := e.s.Runner(context.Background(), 360, "")
				if change == "same pairs" {
					if err != nil || e.b.paths() != "/v1/runner" {
						t.Fatalf("unchanged consent: %v, %s", err, e.b.paths())
					}
					return
				}
				if !errors.Is(err, errRunnerOff) || len(e.b.took()) != 0 || direct.count() != 0 ||
					(path == PathCore && core.count() != 0) || (path == PathDirect && core.count() != 1) {
					t.Fatalf("revoked: %v, requests %q, dials core=%d direct=%d", err, e.b.paths(), core.count(), direct.count())
				}
			})
		}
	}
}

func TestRunnerFailedScoreIsNotReplayed(t *testing.T) {
	e := newEnv(t)
	e.b.answer("/v1/runner", reply{code: 404}, reply{code: 200, body: fixture(t, "runner.200.json")})
	if _, err := e.s.Runner(context.Background(), 360, ""); !errors.Is(err, errRunnerUnavailable) {
		t.Fatal(err)
	}
	if _, err := e.s.Runner(context.Background(), 0, ""); err != nil {
		t.Fatal(err)
	}
	got := e.b.took()
	if len(got) != 2 || got[0].json(t)["score"] != float64(360) || got[1].json(t)["score"] != nil || len(queued(e.tm)) != 0 {
		t.Fatalf("unexpected replay: %s, queue %v", e.b.paths(), queued(e.tm))
	}
}

// Without an answer, from an older backend without /v1/runner, and on a board the contract does not allow, the call
// fails and the sender's state does not change.
func TestRunnerFailures(t *testing.T) {
	e := newEnv(t)
	e.b.answer("/v1/runner",
		reply{code: 404, body: `{"error":"not_found"}`},
		reply{code: 400, body: fixture(t, "sync.400.json")},
		reply{code: 200, body: `{"top":[1,2],"nicknames":["Aa","Bb"],"nickname":"","best":0,"rank":0}`},
		reply{code: 200, body: `{"top":[],"nicknames":[],"best":0,"rank":0}`},
		reply{code: 200, body: `{"top":[5],"nicknames":["Aa"],"nickname":"Bb","best":5,"rank":1}`},
		reply{code: 200, body: `not json`},
	)
	for i := 0; i < 6; i++ {
		if board, err := e.s.Runner(context.Background(), 0, ""); !errors.Is(err, errRunnerUnavailable) || board.Top != nil {
			t.Fatal(i, board, err)
		}
	}
	e.b.srv.Close()
	if _, err := e.s.Runner(context.Background(), 360, ""); !errors.Is(err, errRunnerUnavailable) {
		t.Fatal(err)
	}
	if status := e.tm.Status(); status.LastFailureT != 0 || e.s.mustWait(e.c.Now()) {
		t.Fatalf("%+v", status)
	}
}

// 429 and 503 with Retry-After hold every request of the device until then, the sender's attempts too.
func TestRunnerRetryAfter(t *testing.T) {
	for _, code := range []int{429, 503} {
		e := newEnv(t)
		e.b.answer("/v1/runner", reply{code: code, retryAfter: "60"})
		for i := 0; i < 2; i++ {
			if _, err := e.s.Runner(context.Background(), 0, ""); !errors.Is(err, errRunnerUnavailable) {
				t.Fatal(code, "expected a failure")
			}
		}
		if status := e.tm.Status(); status.LastFailureT != 0 || !e.s.mustWait(e.c.Now()) {
			t.Fatalf("%d: %+v", code, status)
		}
		if r := e.attempt(t); r.note != "waiting for Retry-After" {
			t.Fatal(code, r)
		}
		if paths := e.b.paths(); paths != "/v1/runner" {
			t.Fatal(code, paths)
		}
		e.c.Add(61 * time.Second)
		e.b.answer("/v1/runner", reply{code: 200, body: fixture(t, "runner.200.json")})
		if _, err := e.s.Runner(context.Background(), 0, ""); err != nil {
			t.Fatal(code, err)
		}
	}
}

// A runner call waits for the sender's running attempt, at most until its context ends.
func TestRunnerWaitsForAttempt(t *testing.T) {
	e := newEnv(t)
	e.s.attempting <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := e.s.Runner(ctx, 0, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	<-e.s.attempting
	if paths := e.b.paths(); paths != "" {
		t.Fatal(paths)
	}
}

func TestRunnerBoardValid(t *testing.T) {
	named := func(board RunnerBoard) RunnerBoard {
		board.Nicknames = make([]string, len(board.Top))
		for i := range board.Nicknames {
			board.Nicknames[i] = "Other"
		}
		return board
	}
	for _, board := range []RunnerBoard{
		{Top: []int32{}},
		{Top: []int32{}, Nickname: "Nova"},
		{Top: []int32{99, 50, 50, 40}, Best: 50, Rank: 2},
		{Top: []int32{99, 50, 50, 40}, Best: 40, Rank: 4},
		{Top: []int32{99, 50, 50, 40, 35, 29, 19, 17, 15, 10}, Best: 5, Rank: 15},
		{Top: []int32{99, 50, 50, 40, 35, 29, 19, 17, 15, 10}, Best: 10, Rank: 10},
	} {
		board = named(board)
		if board.Best > 0 {
			board.Nickname = "Nova"
			if board.Rank <= runnerTop {
				board.Nicknames[board.Rank-1] = "Nova"
			}
		}
		if !board.valid() {
			t.Fatal("rejected a valid board", board)
		}
		if board.Rank = 3; board.valid() {
			t.Fatal("accepted an inconsistent rank", board)
		}
	}
	for _, board := range []RunnerBoard{
		named(RunnerBoard{Top: []int32{1, 2}}),                                     // ascending
		named(RunnerBoard{Top: []int32{0}}),                                        // zero score in the top
		named(RunnerBoard{Top: []int32{MaxRunnerScore + 1}}),                       // over the maximum
		named(RunnerBoard{Top: make([]int32, 11)}),                                 // over ten
		{Top: []int32{5}, Nicknames: []string{}},                                   // nicknames out of step
		{Top: []int32{5}, Nicknames: []string{"x"}},                                // invalid nickname
		named(RunnerBoard{Top: []int32{5}, Best: 5, Rank: 1}),                      // best without a nickname
		named(RunnerBoard{Top: []int32{5}, Best: 5, Rank: 1, Nickname: "Nova"}),    // the caller's place under another
		named(RunnerBoard{Top: []int32{9, 5}, Best: 7, Rank: 2, Nickname: "Nova"}), // a best within the top, not in it
		named(RunnerBoard{Top: []int32{}, Best: 0, Rank: 1}),                       // a rank without a score
		named(RunnerBoard{Top: []int32{}, Best: -1, Rank: 1, Nickname: "Nova"}),    // negative best
		named(RunnerBoard{Top: []int32{}, Nickname: "<b>"}),                        // invalid own nickname
		named(RunnerBoard{Top: []int32{9}, Best: 7, Rank: 1, Nickname: "Nova"}),    // fewer than ten, the caller missing
		named(RunnerBoard{Top: []int32{9, 9}, Best: 9, Rank: 1, Nickname: "Nova"}), // a tie, the caller not first
	} {
		if board.valid() {
			t.Fatal("accepted an invalid board", board)
		}
	}
}
