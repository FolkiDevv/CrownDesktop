package crownauto

import (
	"net"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing/common/json/badoption"
)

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
