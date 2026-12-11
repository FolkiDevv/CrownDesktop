package sender

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

// The last own subscription goes: the farewell event is queued, then the queue and the pending log go with the stored
// pairs, without /v1/sync; once all went the queue, the pairs and the status are cleared.
func TestTheFarewellSendsAndClears(t *testing.T) {
	e := newEnv(t)
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	if result, err := e.s.SendLog(context.Background(), LogRequest{Reason: "button", Log: []byte("log\n")}); err != nil || result.Outcome != LogQueued {
		t.Fatal(result, err)
	}
	setDevice(e.tm, foreignURL)
	if e.tm.Enabled() || !e.tm.Status().Farewell {
		t.Fatalf("%+v", e.tm.Status())
	}
	if got := queued(e.tm); len(got) != 2 || got[1] != "farewell" {
		t.Fatal(got)
	}
	// Records of the client are not queued while off; only the farewell is.
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	if len(queued(e.tm)) != 2 {
		t.Fatal(queued(e.tm))
	}
	r := e.attempt(t)
	if got := e.b.paths(); got != "/v1/events /v1/logs" || r.note != "farewell done" {
		t.Fatal(got, r)
	}
	sent := events(t, e.b.took())
	if len(sent) != 2 || sent[1]["type"] != "farewell" {
		t.Fatal(sent)
	}
	status := e.tm.Status()
	if status.Farewell || status.PendingEvents != 0 || status.LogPending || status.LastDeliveryT != 0 || len(e.tm.Pairs()) != 0 {
		t.Fatalf("%+v %v", status, e.tm.Pairs())
	}
	// Nothing more goes.
	e.b.reset()
	if r := e.attempt(t); e.b.paths() != "" || r.note != "telemetry off" {
		t.Fatal(r, e.b.paths())
	}
}

// A farewell that cannot reach the backend keeps trying; an own subscription that comes back cancels it: its event
// goes, the rest of the queue stays and sending goes on as before.
func TestAnOwnSubscriptionCancelsTheFarewell(t *testing.T) {
	e := newEnv(t)
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	setDevice(e.tm, foreignURL)
	e.b.answer("/v1/events", reply{code: 500})
	if r := e.attempt(t); r.outcome != OutcomeUnreachable || r.next != retry || !e.tm.Status().Farewell {
		t.Fatal(r)
	}
	setDevice(e.tm, ownURL)
	if !e.tm.Enabled() || e.tm.Status().Farewell {
		t.Fatalf("%+v", e.tm.Status())
	}
	if got := queued(e.tm); len(got) != 1 || got[0] != "connect_attempt" {
		t.Fatal(got)
	}
	e.b.reset()
	if r := e.attempt(t); r.outcome != OutcomeDelivered || e.b.paths() != "/v1/sync /v1/events" {
		t.Fatal(r, e.b.paths())
	}
}

// A farewell gives up after 7 days: everything is cleared, nothing goes.
func TestTheFarewellGivesUpAfterAWeek(t *testing.T) {
	e := newEnv(t)
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	setDevice(e.tm, foreignURL)
	e.c.Add(FarewellMax + time.Minute)
	if r := e.attempt(t); e.b.paths() != "" || r.note != "farewell over 7 days: cleared" {
		t.Fatal(r, e.b.paths())
	}
	if status := e.tm.Status(); status.Farewell || status.PendingEvents != 0 || len(e.tm.Pairs()) != 0 {
		t.Fatalf("%+v", status)
	}
}

// The farewell survives a restart: Export and Restore keep its state and its queued event, and the next process
// finishes it.
func TestTheFarewellSurvivesARestart(t *testing.T) {
	e := newEnv(t)
	setDevice(e.tm, foreignURL)
	_, blob, err := e.tm.ExportState(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	tm2 := newTelemetry(t, e.c.Now)
	s2 := newSenderOf(t, tm2, e.b, e.c.Now)
	if err := tm2.RestoreState(blob); err != nil {
		t.Fatal(err)
	}
	setDevice(tm2, foreignURL)
	drainKicks(s2)
	if !tm2.Status().Farewell {
		t.Fatalf("%+v", tm2.Status())
	}
	r := s2.attempt(context.Background(), "test")
	sent := events(t, e.b.took())
	if r.note != "farewell done" || len(sent) != 1 || sent[0]["type"] != "farewell" {
		t.Fatal(r, sent)
	}
}

// The exit attempt runs at once and ends within ExitTimeout.
func TestTheExitAttempt(t *testing.T) {
	e := newEnv(t)
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	if err := e.s.Trigger(context.Background(), ReasonExit); err != nil {
		t.Fatal(err)
	}
	if e.b.paths() != "/v1/sync /v1/events" || len(e.tm.Pending(10, 1<<20)) != 0 {
		t.Fatal(e.b.paths())
	}
	// A backend that does not answer: the attempt gives up at ExitTimeout.
	hang := make(chan struct{})
	defer close(hang)
	slow := httptest.NewTLSServer(blockingHandler(hang))
	t.Cleanup(slow.Close)
	e.s.baseURL = slow.URL
	e.s.rootCAs.AddCert(slow.Certificate())
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	started := time.Now()
	if err := e.s.Trigger(context.Background(), ReasonExit); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > ExitTimeout+2*time.Second {
		t.Fatalf("the exit attempt took %v", took)
	}
	if len(e.tm.Pending(10, 1<<20)) != 1 {
		t.Fatal("the event went")
	}
}
