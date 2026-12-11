package sender

import (
	"context"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/telemetry"
)

// An attempt goes in Kotlin's order: /v1/sync, the packets, the pending log bundle; every body is gzip but the zip of
// the log, every request carries the User-Agent and the route.
func TestAnAttemptGoesInOrder(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 3; i++ {
		e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected", "connect_ms": 840 + i})
	}
	if result, err := e.s.SendLog(context.Background(), LogRequest{Reason: "button", Log: []byte("a log line\n")}); err != nil || result.Outcome != LogQueued {
		t.Fatal(result, err)
	}
	r := e.attempt(t)
	if r.next != done || r.outcome != OutcomeDelivered || r.path != "default" || r.packets != 1 || r.events != 3 || r.sync != 200 {
		t.Fatal(r)
	}
	if got := e.b.paths(); got != "/v1/sync /v1/events /v1/logs" {
		t.Fatal(got)
	}
	for _, req := range e.b.took() {
		if req.header.Get("User-Agent") != UserAgent {
			t.Errorf("%s: User-Agent %q", req.path, req.header.Get("User-Agent"))
		}
		switch req.path {
		case "/v1/sync", "/v1/events":
			if req.header.Get("Content-Encoding") != "gzip" || req.header.Get("Content-Type") != "application/json" {
				t.Errorf("%s: %v", req.path, req.header)
			}
			if route := req.json(t)["route"]; route != "direct" {
				t.Errorf("%s: route %v", req.path, route)
			}
		case "/v1/logs":
			if req.header.Get("Content-Type") != "application/zip" || req.header.Get("Crown-Log-Id") == "" ||
				req.header.Get("Crown-Identity") == "" || req.header.Get("Content-Encoding") != "" {
				t.Errorf("logs: %v", req.header)
			}
		}
	}
	sync := e.b.took()[0].json(t)
	if sync["vc"] == nil || sync["last_n"] != 0.0 || len(sync["identities"].([]any)) != 1 {
		t.Errorf("sync %v", sync)
	}
	batch := e.b.took()[1].json(t)
	if batch["platform"] == nil || len(batch["events"].([]any)) != 3 {
		t.Errorf("batch %v", batch)
	}
	status := e.tm.Status()
	if status.PendingEvents != 0 || status.LastDeliveryT != t0.UnixMilli() || status.LastFailureKind != "" || status.LogPending {
		t.Fatalf("%+v", status)
	}
}

// Nothing to do: no events, no log — the attempt still syncs (the remote changes come with it).
func TestAnEmptyQueueStillSyncs(t *testing.T) {
	e := newEnv(t)
	r := e.attempt(t)
	if r.outcome != OutcomeDelivered || e.b.paths() != "/v1/sync" {
		t.Fatal(r, e.b.paths())
	}
}

// The answers of /v1/events (D10 of the telemetry design): 200 parsed deletes, 200 unparsed keeps, 400/413/422
// delete counted as rejected, 429/503 wait for Retry-After (at most a day), anything else keeps.
func TestTheAnswersOfEvents(t *testing.T) {
	for _, c := range []struct {
		name      string
		answer    reply
		left      int
		rejected  int64
		outcome   string
		next      next
		notBefore time.Duration
	}{
		{"200", reply{code: 200, body: fixture(t, "events.200.json")}, 0, 0, OutcomeDelivered, done, 0},
		{"200 html", reply{code: 200, body: "<html>captive portal</html>"}, 2, 0, OutcomeUnreachable, retry, 0},
		{"200 negative", reply{code: 200, body: `{"accepted":-1,"duplicates":0,"dropped":0}`}, 2, 0, OutcomeUnreachable, retry, 0},
		{"400", reply{code: 400, body: fixture(t, "events.400.json")}, 0, 2, OutcomeRejected, done, 0},
		{"413", reply{code: 413, body: fixture(t, "events.413.json")}, 0, 2, OutcomeRejected, done, 0},
		{"422", reply{code: 422, body: fixture(t, "events.422.json")}, 0, 2, OutcomeRejected, done, 0},
		{"429", reply{code: 429, body: fixture(t, "events.429.json"), retryAfter: "120"}, 2, 0, OutcomeWaiting, done, 2 * time.Minute},
		{"429 over a day", reply{code: 429, body: fixture(t, "events.429.json"), retryAfter: "999999"}, 2, 0, OutcomeWaiting, done, MaxRetryAfter},
		{"503 no Retry-After", reply{code: 503, body: fixture(t, "events.503.json")}, 2, 0, OutcomeWaiting, retry, 0},
		{"500", reply{code: 500, body: "oops"}, 2, 0, OutcomeUnreachable, retry, 0},
		{"404", reply{code: 404}, 2, 0, OutcomeUnreachable, retry, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
			e.tm.Emit("connect_attempt", map[string]any{"outcome": "failed"})
			e.b.answer("/v1/events", c.answer)
			r := e.attempt(t)
			if r.outcome != c.outcome || r.next != c.next {
				t.Fatal(r)
			}
			if left := len(e.tm.Pending(1000, 1<<30)); left != c.left {
				t.Fatalf("%d events left", left)
			}
			if got := e.tm.Dropped().Rejected; got != c.rejected {
				t.Fatalf("rejected %d", got)
			}
			nb := e.s.notBefore(e.c.Now())
			if c.notBefore == 0 && !nb.IsZero() || c.notBefore != 0 && nb.Sub(e.c.Now()) != c.notBefore {
				t.Fatalf("not before %v", nb)
			}
			if status := e.tm.Status(); c.outcome != OutcomeDelivered && status.LastFailureKind != c.outcome {
				t.Fatalf("%+v", status)
			}
			if c.notBefore != 0 {
				// Nothing goes before Retry-After, whatever the cause.
				e.b.reset()
				if r := e.attempt(t); e.b.paths() != "" || !strings.Contains(r.note, "Retry-After") {
					t.Fatal(r, e.b.paths())
				}
				e.c.Add(c.notBefore + time.Second)
				if e.attempt(t); e.b.paths() == "" {
					t.Fatal("nothing went after Retry-After")
				}
			}
		})
	}
}

// /v1/sync: 429 and 503 end the attempt, any other code skips the step and the packets go on the same route.
func TestTheAnswersOfSync(t *testing.T) {
	for _, c := range []struct {
		answer reply
		paths  string
	}{
		{reply{code: 429, body: fixture(t, "sync.429.json"), retryAfter: "60"}, "/v1/sync"},
		{reply{code: 503, body: fixture(t, "sync.503.json")}, "/v1/sync"},
		{reply{code: 400, body: fixture(t, "sync.400.json")}, "/v1/sync /v1/events"},
		{reply{code: 500}, "/v1/sync /v1/events"},
		{reply{code: 200, body: "not json"}, "/v1/sync /v1/events"},
	} {
		e := newEnv(t)
		e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
		e.b.answer("/v1/sync", c.answer)
		r := e.attempt(t)
		if got := e.b.paths(); got != c.paths {
			t.Errorf("sync %d: %s (%v)", c.answer.code, got, r)
		}
	}
}

// More events than one packet takes go in packets of at most MaxPacketEvents, all of them in one attempt.
func TestPacketsSplitAndStop(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < MaxPacketEvents+20; i++ {
		e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected", "connect_ms": i})
	}
	drainKicks(e.s)
	r := e.attempt(t)
	if r.packets != 2 || r.events != MaxPacketEvents+20 || r.next != done {
		t.Fatal(r)
	}
	sizes := []int{}
	for _, req := range e.b.took() {
		if req.path == "/v1/events" {
			sizes = append(sizes, len(req.json(t)["events"].([]any)))
		}
	}
	if len(sizes) != 2 || sizes[0] != MaxPacketEvents || sizes[1] != 20 {
		t.Fatal(sizes)
	}
}

// No answer on any path: the events stay, the attempt says unreachable, or no_network without a network.
func TestNoAnswer(t *testing.T) {
	e := newEnv(t)
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	e.b.srv.Close()
	r := e.attempt(t)
	if r.outcome != OutcomeUnreachable || r.next != retry || len(e.tm.Pending(10, 1<<20)) != 1 {
		t.Fatal(r)
	}
	core := &dialTo{fail: true}
	e.s.SetRoutes(func() Routes { return Routes{Core: core.dial, NoNetwork: true} })
	if r := e.attempt(t); r.outcome != OutcomeNoNetwork || core.count() == 0 {
		t.Fatal(r)
	}
	if status := e.tm.Status(); status.LastFailureKind != OutcomeNoNetwork {
		t.Fatalf("%+v", status)
	}
}

// A refused packet that held queue_dropped gives its counts back for the next one.
func TestARefusedQueueDroppedGivesItsCountsBack(t *testing.T) {
	e := newEnv(t)
	e.tm.AddDropped(telemetry.Dropped{Overflow: 7})
	e.b.answer("/v1/events", reply{code: 400, body: fixture(t, "events.400.json")})
	e.attempt(t)
	sent := events(t, e.b.took())
	if len(sent) != 1 || sent[0]["type"] != "queue_dropped" || sent[0]["overflow"] != 7.0 {
		t.Fatal(sent)
	}
	if dropped := e.tm.Dropped(); dropped.Overflow != 7 || dropped.Rejected != 1 {
		t.Fatalf("%+v", dropped)
	}
	e.b.reset()
	e.attempt(t)
	sent = events(t, e.b.took())
	if len(sent) != 1 || sent[0]["overflow"] != 7.0 || sent[0]["rejected"] != 1.0 || e.tm.Dropped().Any() {
		t.Fatal(sent, e.tm.Dropped())
	}
}

// Without the backend's address in the build nothing is sent and nothing is kept.
func TestUnconfiguredSendsNothing(t *testing.T) {
	c := &clock{now: t0}
	b := newBackend(t)
	tm := telemetry.NewAt(telemetry.Config{}, c.Now, func() int64 { return 0 }, func() telemetry.NetContext { return telemetry.NetContext{} })
	s := newSenderOf(t, tm, b, c.Now)
	setDevice(tm, ownURL)
	if r := s.attempt(context.Background(), "test"); b.paths() != "" || r.note != "no telemetry in this build" {
		t.Fatal(r)
	}
	if err := s.Trigger(context.Background(), ReasonExit); err != nil || b.paths() != "" {
		t.Fatal(err)
	}
}

// Telemetry off (no own subscription) and no farewell: idle.
func TestOffSendsNothing(t *testing.T) {
	c := &clock{now: t0}
	b := newBackend(t)
	tm := newTelemetry(t, c.Now)
	s := newSenderOf(t, tm, b, c.Now)
	setDevice(tm, foreignURL)
	if r := s.attempt(context.Background(), "test"); b.paths() != "" || r.note != "telemetry off" {
		t.Fatal(r)
	}
}
