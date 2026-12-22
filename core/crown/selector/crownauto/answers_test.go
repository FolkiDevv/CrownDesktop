package crownauto

import (
	"net"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing/common/json/badoption"
)

func (t *traffic) stalls() []stall {
	stalls, _ := t.scanStalls()
	return stalls
}

// A tab opened just after a scan need not wait for the following whole second.
// The extra look must recheck the evidence, including replies to other tabs.
func TestActiveTrafficBetweenScans(t *testing.T) {
	for _, outcome := range []string{"hang", "answered", "closed", "single"} {
		t.Run(outcome, func(t *testing.T) {
			now := time.Unix(100, 0)
			tr := newTraffic(func() time.Time { return now })
			a, b := tr.add("s", false), tr.add("s", false)
			a.read()
			now = now.Add(200 * time.Millisecond)
			start := now
			a.wrote()
			now = start.Add(400 * time.Millisecond)
			got, delay := tr.scanStalls()
			if len(got) != 0 || delay != 600*time.Millisecond {
				t.Fatalf("premature report or late scan: %v, %v", got, delay)
			}
			now = start.Add(800 * time.Millisecond)
			if outcome != "single" {
				b.wrote()
			}
			if outcome == "answered" {
				b.read()
			}
			if outcome == "closed" {
				tr.remove(a)
			}
			now = start.Add(time.Second)
			got = tr.stalls()
			if outcome == "hang" {
				if len(got) != 1 || !got[0].Since.Equal(start) {
					t.Fatalf("missed the active wait: %v", got)
				}
			} else if len(got) != 0 {
				t.Fatalf("unexpected report: %v", got)
			}
			now = start.Add(1600 * time.Millisecond)
			want := tr.every
			if outcome == "closed" {
				want = 200 * time.Millisecond // the second tab is still waiting
			}
			if got, delay := tr.scanStalls(); len(got) != 0 || delay != want {
				t.Fatalf("repeat report or unnecessary wake: %v, %v", got, delay)
			}
		})
	}
}

func TestActiveTrafficChecksEarly(t *testing.T) {
	for _, mode := range []string{"tcp", "parallel tcp", "udp"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Unix(100, 0)
			tr := newTraffic(func() time.Time { return now })
			c := tr.add("s", mode == "udp")
			next := c
			if mode == "parallel tcp" {
				next = tr.add("s", false)
			}
			c.wrote()
			c.read()
			start := now.Add(2 * time.Second) // a pause between buffered video segments
			now = start
			c.wrote()
			now = start.Add(600 * time.Millisecond)
			next.wrote()
			now = start.Add(time.Second - time.Millisecond)
			if got := tr.stalls(); len(got) != 0 {
				t.Fatalf("too early: %+v", got)
			}
			now = start.Add(time.Second)
			got := tr.stalls()
			if len(got) != 1 || got[0].UDP != c.udp || !got[0].Since.Equal(start) || got[0].again {
				t.Fatalf("missing active stall: %+v", got)
			}
			// A second interruption within the normal cooldown cannot cause another probe.
			next.read()
			next.wrote()
			now = now.Add(600 * time.Millisecond)
			next.wrote()
			now = now.Add(time.Second)
			if got := tr.stalls(); len(got) != 0 {
				t.Fatalf("repeated within cooldown: %+v", got)
			}
		})
	}
}

// The cooldown of a server reported silent outlives its connection: short connections one after another must not
// bring a check every second. The server is forgotten once the cooldown is over.
func TestStallCooldownOutlivesConnection(t *testing.T) {
	for _, udp := range []bool{false, true} {
		now := time.Unix(100, 0)
		tr := newTraffic(func() time.Time { return now })
		stalledWait := func() (*track, time.Time) {
			c := tr.add("s", udp)
			c.wrote()
			c.read()
			start := now
			c.wrote()
			now = start.Add(600 * time.Millisecond)
			c.wrote()
			now = start.Add(time.Second)
			return c, start
		}
		c, _ := stalledWait()
		if got := tr.stalls(); len(got) != 1 {
			t.Fatalf("udp %v: missing first stall: %+v", udp, got)
		}
		reported := now
		tr.answers() // as the runner does before each scan: an answer not yet reported keeps the server anyway
		tr.remove(c)
		c, start := stalledWait()
		if got := tr.stalls(); len(got) != 0 {
			t.Fatalf("udp %v: a new connection skipped the cooldown: %+v", udp, got)
		}
		// A new wait gets a look at expiry on either protocol.
		now = reported.Add(tr.after - 67*time.Millisecond)
		got, delay := tr.scanStalls()
		if len(got) != 0 || delay != 67*time.Millisecond {
			t.Fatalf("udp %v: new wait got %v after %v", udp, got, delay)
		}
		now = now.Add(delay)
		if got := tr.stalls(); len(got) != 1 || !got[0].Since.Equal(start) {
			t.Fatalf("udp %v: no report after the cooldown: %+v", udp, got)
		}
		// The same wait must not schedule another look. UDP repeats use stallAgain.
		now = now.Add(tr.after - 67*time.Millisecond)
		c.wrote()
		if got, delay := tr.scanStalls(); len(got) != 0 || delay != tr.every {
			t.Fatalf("udp %v: reported wait got %v after %v", udp, got, delay)
		}
		tr.answers()
		tr.remove(c)
		now = now.Add(tr.after)
		tr.stalls()
		if len(tr.servers) != 0 {
			t.Fatalf("udp %v: server kept after its cooldown", udp)
		}
	}
}

// In the Edge run, the selected server stopped answering about three seconds after
// a check triggered by another page. The next tick fell just before the cooldown
// expired. Recheck at expiry, without losing the protection of a late answer.
func TestActiveTabsAcrossStallCooldown(t *testing.T) {
	for _, outcome := range []string{"silent", "answered"} {
		t.Run(outcome, func(t *testing.T) {
			now := time.Unix(100, 0)
			tr := newTraffic(func() time.Time { return now })
			page, tab := tr.add("s", false), tr.add("s", false)
			page.read()
			page.wrote()
			now = now.Add(600 * time.Millisecond)
			page.wrote()
			now = now.Add(400 * time.Millisecond)
			if got := tr.stalls(); len(got) != 1 {
				t.Fatalf("expected the first stall, got %v", got)
			}
			reported := now
			now = reported.Add(2900 * time.Millisecond)
			page.read()
			now = reported.Add(3 * time.Second)
			start := now
			page.wrote()
			now = start.Add(time.Second)
			tab.wrote()
			now = reported.Add(tr.after - 67*time.Millisecond)
			got, delay := tr.scanStalls()
			if len(got) != 0 || delay != 67*time.Millisecond {
				t.Fatalf("expected a look at cooldown expiry, got %v after %v", got, delay)
			}
			if outcome == "answered" {
				tab.read()
			}
			now = now.Add(delay)
			got = tr.stalls()
			if outcome == "answered" {
				if len(got) != 0 {
					t.Fatalf("another tab answered: %v", got)
				}
			} else if len(got) != 1 || !got[0].Since.Equal(start) {
				t.Fatalf("missed the new wait: %v", got)
			}
		})
	}
}

// An upload can start before the last answer of another tab. Its later writes still
// show that traffic continued after the next request went unanswered.
func TestActiveUploadAcrossAnotherTabsReply(t *testing.T) {
	now := time.Unix(100, 0)
	tr := newTraffic(func() time.Time { return now })
	upload, tab := tr.add("s", false), tr.add("s", false)
	upload.wrote()
	now = now.Add(time.Second)
	tab.read()
	now = now.Add(time.Millisecond)
	start := now
	tab.wrote()
	now = start.Add(600 * time.Millisecond)
	upload.wrote()
	now = start.Add(time.Second)
	if got := tr.stalls(); len(got) != 1 || !got[0].Since.Equal(start) {
		t.Fatalf("missed the new wait during the upload: %+v", got)
	}
}

func TestActiveStallNeedsContinuedSilenceOfItsProtocol(t *testing.T) {
	now := time.Unix(100, 0)
	tr := newTraffic(func() time.Time { return now })
	a, b := tr.add("s", false), tr.add("s", false)
	a.read()
	a.wrote()
	now = now.Add(2 * time.Second)
	if got := tr.stalls(); len(got) != 0 {
		t.Fatalf("one slow request: %+v", got)
	}
	b.wrote()
	now = now.Add(time.Millisecond)
	b.read()
	if got := tr.stalls(); len(got) != 0 {
		t.Fatalf("another address is answering: %+v", got)
	}
	b.wrote()
	now = now.Add(stallAfter)
	if got := tr.stalls(); len(got) != 1 || got[0].UDP {
		t.Fatalf("ordinary TCP stall: %+v", got)
	}
	u := tr.add("s", true)
	u.read()
	u.wrote()
	now = now.Add(time.Second)
	u.wrote()
	if got := tr.stalls(); len(got) != 1 || !got[0].UDP {
		t.Fatalf("TCP cooldown hid stalled UDP: %+v", got)
	}
}

// A burst of requests after an idle period still gives the server its normal time to answer.
func TestTrafficAfterIdleWaitsForNormalCheck(t *testing.T) {
	now := time.Unix(100, 0)
	tr := newTraffic(func() time.Time { return now })
	tcp, udp := tr.add("s", false), tr.add("s", true)
	tcp.read()
	udp.read()
	now = now.Add(time.Minute)
	start := now
	tcp.wrote()
	udp.wrote()
	now = start.Add(time.Second)
	tcp.wrote()
	udp.wrote()
	if got := tr.stalls(); len(got) != 0 {
		t.Fatalf("checked an idle server too early: %+v", got)
	}
	now = start.Add(stallAfter)
	if got := tr.stalls(); len(got) != 2 || got[0].UDP || !got[1].UDP {
		t.Fatalf("expected both protocols to report: %+v", got)
	}
}

// A connection whose initial write was hidden by another connection's reply must start a fresh wait
// on its next write so it is not blinded forever if the whole server then goes silent.
func TestWriteAfterAnotherConnsReplyDoesNotHideStall(t *testing.T) {
	now := time.Unix(100, 0)
	tr := newTraffic(func() time.Time { return now })
	a, b := tr.add("s", false), tr.add("s", false)
	a.wrote()
	now = now.Add(500 * time.Millisecond)
	b.wrote()
	b.read() // lastTCPRead > a.waitSince hides a's initial write
	now = now.Add(500 * time.Millisecond)
	retryAt := now
	a.wrote() // new request/ping on a while the whole server is now silent
	now = retryAt.Add(stallAfter)
	got := tr.stalls()
	if len(got) != 1 || got[0].UDP || !got[0].Since.Equal(retryAt) {
		t.Fatalf("stalled connection stayed hidden after retry write: %+v", got)
	}
}

// An early active-stall report (< stallAfter) upgrades once to a full wait after cooldown
// when the same connection stays silent, without repeating again afterwards.
func TestEarlyActiveStallUpgradesToFullWait(t *testing.T) {
	now := time.Unix(100, 0)
	tr := newTraffic(func() time.Time { return now })
	c := tr.add("s", false)
	c.read()
	start := now.Add(time.Second)
	now = start
	c.wrote()
	now = start.Add(600 * time.Millisecond)
	c.wrote()
	now = start.Add(time.Second)
	got := tr.stalls()
	if len(got) != 1 || !got[0].Since.Equal(start) || got[0].again {
		t.Fatalf("missing early active stall: %+v", got)
	}
	// After cooldown expires and waited >= stallAfter, the same wait upgrades once.
	now = now.Add(tr.after)
	got = tr.stalls()
	if len(got) != 1 || !got[0].Since.Equal(start) || got[0].again {
		t.Fatalf("missing upgraded full stall: %+v", got)
	}
	// Once reported at >= stallAfter, TCP does not repeat the same wait again.
	now = now.Add(tr.after)
	if got := tr.stalls(); len(got) != 0 {
		t.Fatalf("full TCP wait repeated again: %+v", got)
	}
}

// Short retry connections opened while a server is already stalling (after an earlier stall report,
// even >stallAfter since the last read) still trigger fast active detection instead of timing out unseen.
func TestShortRetriesDuringOngoingStallTriggerFastCheck(t *testing.T) {
	now := time.Unix(100, 0)
	tr := newTraffic(func() time.Time { return now })
	c1 := tr.add("s", false)
	c1.read()
	now = now.Add(time.Second)
	c1.wrote()
	now = now.Add(stallAfter)
	if got := tr.stalls(); len(got) != 1 {
		t.Fatalf("missing initial stall: %+v", got)
	}
	// 6s after the first stall report (> stallAfter since last read, cooldown expired),
	// a retry connection writes while c1 keeps writing, and stalls for 1s.
	now = now.Add(stallAfter + time.Second)
	retryStart := now
	c2 := tr.add("s", false)
	c2.wrote()
	now = retryStart.Add(600 * time.Millisecond)
	c1.wrote()
	now = retryStart.Add(time.Second)
	got := tr.stalls()
	if len(got) != 1 || !got[0].Since.Equal(retryStart) {
		t.Fatalf("retry during ongoing stall missed fast check: %+v", got)
	}
}

// Only an answer to what a connection sent is reported, once, with when it was sent and when the server last answered;
// data that only goes on coming is not (#222).
func TestTrafficReportsAnswers(t *testing.T) {
	base := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	now := base
	at := func(d time.Duration) { now = base.Add(d) }
	tr := newTraffic(func() time.Time { return now })
	c := tr.add("a", false)
	c.read()
	if answers := tr.answers(); len(answers) != 0 {
		t.Fatalf("a read with nothing sent reported: %+v", answers)
	}

	at(time.Second)
	c.wrote()
	at(1200 * time.Millisecond)
	c.read()
	want := selector.ConnAnswered{Server: "a", Sent: base.Add(time.Second), At: base.Add(1200 * time.Millisecond)}
	if answers := tr.answers(); len(answers) != 1 || answers[0].Server != want.Server || !answers[0].Sent.Equal(want.Sent) ||
		!answers[0].At.Equal(want.At) {
		t.Fatalf("answers %+v, want %+v", answers, want)
	}
	at(1500 * time.Millisecond)
	c.read()
	if answers := tr.answers(); len(answers) != 0 {
		t.Fatalf("the same answer reported twice: %+v", answers)
	}

	// Two answers between the calls are one report, of the latest. A UDP flow's answer is no result of its server (its
	// check is TCP); a short connection of another server that got its answer and closed before the call still counts,
	// and its server is forgotten once that is reported.
	u := tr.add("b", true)
	short := tr.add("c", false)
	at(2 * time.Second)
	c.wrote()
	u.wrote()
	short.wrote()
	at(2100 * time.Millisecond)
	c.read()
	short.read()
	tr.remove(short)
	at(2500 * time.Millisecond)
	c.wrote()
	at(2600 * time.Millisecond)
	c.read()
	u.read()
	answers := tr.answers()
	if len(answers) != 2 || answers[0].Server != "a" || !answers[0].Sent.Equal(base.Add(2500*time.Millisecond)) ||
		answers[1].Server != "c" || !answers[1].Sent.Equal(base.Add(2*time.Second)) {
		t.Fatalf("answers %+v", answers)
	}
	if _, kept := tr.servers["c"]; kept {
		t.Fatal("a server without connections is still watched after its answer was reported")
	}

	// A new connection of the forgotten server starts it anew: its answer is reported like any other.
	again := tr.add("c", false)
	at(3 * time.Second)
	again.wrote()
	at(3100 * time.Millisecond)
	again.read()
	if answers := tr.answers(); len(answers) != 1 || answers[0].Server != "c" || !answers[0].Sent.Equal(base.Add(3*time.Second)) {
		t.Fatalf("the answer of a server watched again: %+v", answers)
	}
}

// talk sends a line through conn every 20 ms and reads the answer that server echoes, until the returned stop.
func talk(t *testing.T, conn net.Conn, s *server) (stop func()) {
	t.Helper()
	s.access.Lock()
	remote := s.conns[len(s.conns)-1]
	s.access.Unlock()
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, 64)
		for {
			n, err := remote.Read(buf)
			if err != nil {
				return
			}
			if _, err := remote.Write(buf[:n]); err != nil {
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		buf := make([]byte, 64)
		for {
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
			}
			if _, err := conn.Write([]byte("ping")); err != nil {
				return
			}
			if _, err := conn.Read(buf); err != nil {
				return
			}
		}
	}()
	return func() {
		close(done)
		conn.Close()
		remote.Close()
		wg.Wait()
	}
}

// Traffic that the selected server answers spares its watch: under traffic it is checked far less often than idle.
// Answers through another server spare only that server: the selected one is watched as before (#222).
func TestAnsweredTrafficSparesTheWatchOfItsServer(t *testing.T) {
	// About 10 watches idle in the window; the bounds below are shares of what idle shows, so a slow machine that checks
	// less often fails none of them.
	const window = 2 * time.Second
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority", WatchInterval: badoption.Duration(200 * time.Millisecond)})
	auto.runner.traffic.every = 20 * time.Millisecond
	b.start()
	ready(t, auto)
	checksOfA := func() int {
		before := b.servers["a"].checked()
		time.Sleep(window)
		return b.servers["a"].checked() - before
	}

	idle := checksOfA()
	stop := talk(t, dial(t, auto), b.servers["a"])
	time.Sleep(100 * time.Millisecond) // the first answers put off the watch
	busy := checksOfA()
	stop()

	if !auto.SelectOutbound("b") {
		t.Fatal("b not pinned")
	}
	stop = talk(t, dial(t, auto), b.servers["b"])
	time.Sleep(100 * time.Millisecond)
	other := checksOfA()
	stop()

	t.Logf("checks of a in %v: idle %d, under its traffic %d, under b's traffic %d", window, idle, busy, other)
	if idle < 4 {
		t.Fatalf("a checked %d times in %v idle, want about %d", idle, window, window/(200*time.Millisecond))
	}
	if busy > idle/4 {
		t.Fatalf("a checked %d times under its own answered traffic, idle %d", busy, idle)
	}
	if other < idle/2 {
		t.Fatalf("a checked %d times under b's traffic, idle %d: b's answers put off a's watch", other, idle)
	}
	auto.runner.access.Lock()
	selected := auto.runner.machine.Selected(auto.Tag())
	auto.runner.access.Unlock()
	if selected != "a" {
		t.Fatalf("the model selected %s", selected)
	}
}
