package crownauto

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing/common/json/badoption"
)

// A connection that waits while another of its server gets answers is a silent address; a server is silent only when
// nothing of it answered since a connection began to wait. Each wait is reported once.
func TestTrafficTellsASilentServerFromASilentAddress(t *testing.T) {
	base := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	now := base
	at := func(d time.Duration) { now = base.Add(d) }
	tr := newTraffic(func() time.Time { return now })

	a1, a2 := tr.add("a", false), tr.add("a", false)
	a1.wrote()
	at(time.Second)
	a2.wrote()
	a2.read()
	at(stallAfter + 2*time.Second)
	if stalls := tr.stalls(); len(stalls) != 0 {
		t.Fatalf("a silent address reported: %+v", stalls)
	}

	at(7 * time.Second)
	a2.wrote()
	at(7*time.Second + stallAfter - time.Millisecond)
	if stalls := tr.stalls(); len(stalls) != 0 {
		t.Fatalf("reported before stallAfter: %+v", stalls)
	}
	at(7*time.Second + stallAfter)
	stalls := tr.stalls()
	want := selector.ConnStalled{Server: "a", Since: base.Add(7 * time.Second)}
	if len(stalls) != 1 || stalls[0].Server != want.Server || stalls[0].UDP || !stalls[0].Since.Equal(want.Since) {
		t.Fatalf("stalls %+v, want %+v", stalls, want)
	}
	at(20 * time.Second)
	if stalls := tr.stalls(); len(stalls) != 0 {
		t.Fatalf("the same wait reported twice: %+v", stalls)
	}

	// A UDP flow of another server; a closed connection is not watched.
	u := tr.add("b", true)
	u.wrote()
	tr.answers() // as the runner's scan does: a server is kept until its answers are reported
	tr.remove(a1)
	tr.remove(a2)
	at(20*time.Second + stallAfter)
	stalls = tr.stalls()
	if len(stalls) != 1 || stalls[0].Server != "b" || !stalls[0].UDP {
		t.Fatalf("stalls %+v", stalls)
	}
	if _, kept := tr.servers["a"]; kept {
		t.Fatal("a server without connections is still watched")
	}
	tr.remove(u)

	// A server that answers TCP and drops UDP: its silent UDP flow is reported, its answered TCP is not.
	tcp, flow := tr.add("c", false), tr.add("c", true)
	at(30 * time.Second)
	flow.wrote()
	tcp.wrote()
	at(31 * time.Second)
	tcp.read()
	at(30*time.Second + stallAfter)
	stalls = tr.stalls()
	if len(stalls) != 1 || stalls[0].Server != "c" || !stalls[0].UDP {
		t.Fatalf("the silent UDP of a server whose TCP answers: %+v", stalls)
	}
	tr.remove(tcp)
	tr.remove(flow)

	// And the other way: a server whose UDP answers while its TCP is frozen.
	tcp, flow = tr.add("d", false), tr.add("d", true)
	at(40 * time.Second)
	tcp.wrote()
	flow.wrote()
	at(41 * time.Second)
	flow.read()
	at(40*time.Second + stallAfter)
	stalls = tr.stalls()
	if len(stalls) != 1 || stalls[0].Server != "d" || stalls[0].UDP {
		t.Fatalf("the frozen TCP of a server whose UDP answers: %+v", stalls)
	}
}

// flowReader reads a UDP flow in the background and gives the server code of every answer.
func flowReader(t *testing.T, flow net.PacketConn) <-chan string {
	t.Helper()
	answers := make(chan string, 256)
	go func() {
		buffer := make([]byte, 256)
		for {
			n, _, err := flow.ReadFrom(buffer)
			if err != nil {
				close(answers)
				return
			}
			code, _, _ := strings.Cut(string(buffer[:n]), " ")
			select {
			case answers <- code:
			default:
			}
		}
	}()
	return answers
}

// answerFrom writes to flow until an answer from server comes, for two seconds at most.
func answerFrom(t *testing.T, flow net.PacketConn, answers <-chan string, server string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := flow.WriteTo([]byte("ping"), destination.UDPAddr()); err != nil {
			t.Fatalf("write: %v", err)
		}
		select {
		case code, ok := <-answers:
			if !ok {
				t.Fatal("the flow closed")
			}
			if code == server {
				return
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatalf("no answer from %s", server)

}

func udpOf(o *Outbound, tag string) selector.UDP {
	o.runner.access.Lock()
	defer o.runner.access.Unlock()
	status, _ := o.runner.machine.Snapshot().Server(tag)
	return status.UDP
}

// A server whose TCP works and UDP breaks: its silent UDP flow checks its UDP, and the flow opens again through the
// other server in place: the application's socket stays, TCP and the selection stay.
func TestBrokenUDPMovesTheFlowInPlace(t *testing.T) {
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
	auto.runner.traffic.after, auto.runner.traffic.every = 150*time.Millisecond, 20*time.Millisecond
	b.start()
	ready(t, auto)
	eventually(t, "a's UDP checked", func() bool { return udpOf(auto, "a") == selector.UDPWorks })
	// A stall that began before the last UDP check is answered by it: let the clock (coarse on Windows) move on.
	time.Sleep(20 * time.Millisecond)
	tcp := dial(t, auto)
	flow, err := auto.ListenPacket(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { flow.Close() })
	answers := flowReader(t, flow)
	answerFrom(t, flow, answers, "a")

	b.servers["a"].setUDP(false)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(b.logs.String())
			auto.runner.traffic.access.Lock()
			for tag, s := range auto.runner.traffic.servers {
				for tr := range s.conns {
					t.Logf("%s tcp %d udp %d wait %d rep %d rep %v", tag, s.lastTCPRead.Load(), s.lastUDPRead.Load(), tr.waitSince.Load(), tr.reported, s.reported)
				}
			}
			auto.runner.traffic.access.Unlock()
			t.Logf("%+v", auto.runner.machine.Snapshot())
		}
	})
	answerFrom(t, flow, answers, "b")
	if udpOf(auto, "a") != selector.UDPBroken {
		t.Fatalf("a's UDP %s", udpOf(auto, "a"))
	}
	if flows := b.servers["a"].flows(); len(flows) != 1 || !flows[0].isClosed() {
		t.Fatal("the flow's connection through a stays open")
	}
	if closed(tcp) {
		t.Fatal("the TCP connection through a closed")
	}
	if status := auto.Status(); status.Selected != "a" || status.SelectedUDP != "b" {
		t.Fatalf("selected %s, for UDP %s", status.Selected, status.SelectedUDP)
	}
	for _, line := range []string{"has had no answer for 150ms (UDP)", "UDP through a: broken", "auto-selector: udp a -> b (udp)",
		"a UDP flow moved from a to b"} {
		if !b.logged(line) {
			t.Fatalf("no %q in the log:\n%s", line, b.logs)
		}
	}
	// A new flow goes through b at once.
	second, err := auto.ListenPacket(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if got := len(b.servers["b"].flows()); got != 2 {
		t.Fatalf("%d flows through b", got)
	}
}

// The selected server fails: its UDP flow opens again through the new selection instead of closing.
func TestFailoverMovesUDPFlows(t *testing.T) {
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority", WatchInterval: badoption.Duration(300 * time.Millisecond)})
	b.start()
	ready(t, auto)
	flow, err := auto.ListenPacket(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { flow.Close() })
	answers := flowReader(t, flow)
	answerFrom(t, flow, answers, "a")

	b.servers["a"].set(false, false)
	b.servers["a"].setUDP(false)
	eventually(t, "the selection moves to b", func() bool { return auto.Status().Selected == "b" })
	answerFrom(t, flow, answers, "b")
}

// A flow with nowhere else to go stays where it is when its server's UDP breaks.
func TestBrokenUDPWithoutAnotherServerKeepsTheFlow(t *testing.T) {
	b := newTestBox(t, "a", "b")
	b.servers["b"].setUDP(false)
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
	auto.runner.traffic.after, auto.runner.traffic.every = 150*time.Millisecond, 20*time.Millisecond
	b.start()
	ready(t, auto)
	eventually(t, "a's UDP checked", func() bool { return udpOf(auto, "a") == selector.UDPWorks })
	time.Sleep(20 * time.Millisecond)
	flow, err := auto.ListenPacket(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { flow.Close() })
	answers := flowReader(t, flow)
	answerFrom(t, flow, answers, "a")

	b.servers["a"].setUDP(false)
	eventually(t, "a's UDP found broken", func() bool {
		flow.WriteTo([]byte("ping"), destination.UDPAddr())
		return udpOf(auto, "a") == selector.UDPBroken
	})
	// b's UDP is unknown until it is checked as the server for UDP; then it is broken too, and the flow comes back to a
	// or stays: it never closes.
	eventually(t, "b's UDP checked", func() bool { return udpOf(auto, "b") == selector.UDPBroken })
	time.Sleep(100 * time.Millisecond)
	b.servers["a"].setUDP(true)
	b.servers["b"].setUDP(true)
	if _, err := flow.WriteTo([]byte("ping"), destination.UDPAddr()); err != nil {
		t.Fatalf("the flow closed: %v", err)
	}
}

// A retried UDP dial does not fall back to a server whose UDP is known broken while another is left; a flow kept on
// such a server after its MoveUDP went out moves at once.
func TestUDPAvoidsBrokenServers(t *testing.T) {
	b := newTestBox(t, "a", "b", "c")
	b.servers["a"].setUDP(false)
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b", "c"}, Strategy: "priority"})
	b.start()
	ready(t, auto)
	t.Cleanup(func() {
		if t.Failed() {
			auto.runner.access.Lock()
			t.Logf("%+v", auto.runner.machine.Snapshot())
			auto.runner.access.Unlock()
			t.Log(b.logs.String())
		}
	})
	// The server for UDP is b or c, whichever worked first.
	forUDP, other := "", ""
	eventually(t, "a broken, another works", func() bool {
		for _, pair := range [][2]string{{"b", "c"}, {"c", "b"}} {
			if udpOf(auto, "a") == selector.UDPBroken && udpOf(auto, pair[0]) == selector.UDPWorks {
				forUDP, other = pair[0], pair[1]
				return true
			}
		}
		return false
	})
	b.servers[forUDP].set(true, false)
	flow, err := auto.ListenPacket(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { flow.Close() })
	if f := flow.(*udpFlow); f.server != other {
		t.Fatalf("the retried flow went to %s, not %s", f.server, other)
	}
	b.servers[forUDP].set(true, true)

	// A flow that opened on a before a's UDP was found broken, kept after the MoveUDP.
	conn, err := b.servers["a"].ListenPacket(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	late := &udpFlow{group: auto, ctx: context.Background(), destination: destination, conn: conn, server: "a",
		track: auto.runner.traffic.add("a", true)}
	t.Cleanup(func() { late.Close() })
	auto.runner.addFlow(auto.Tag(), "a", late)
	eventually(t, "the late flow moves", func() bool {
		late.access.Lock()
		defer late.access.Unlock()
		return late.server != "a"
	})
}

// A move asked for a server the flow has left meanwhile does nothing: MoveUDP and then CloseConns of a, while the first
// move is still opening through b, leave the flow open on b.
func TestStaleMoveLeavesTheFlow(t *testing.T) {
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
	b.start()
	ready(t, auto)
	flow, err := auto.ListenPacket(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { flow.Close() })
	f := flow.(*udpFlow)
	if f.server != "a" {
		t.Fatalf("the flow opened on %s", f.server)
	}
	b.servers["b"].access.Lock()
	b.servers["b"].listenDelay = 200 * time.Millisecond
	b.servers["b"].access.Unlock()
	go f.move("a", false)
	time.Sleep(50 * time.Millisecond)
	go f.move("a", true)
	time.Sleep(600 * time.Millisecond)
	f.access.Lock()
	server, closed := f.server, f.closed
	f.access.Unlock()
	if server != "b" || closed {
		t.Fatalf("the flow on %s, closed %v", server, closed)
	}
}

// A UDP flow that still waits is reported again every stallAgain, marked again; a waiting TCP connection is not.
func TestTrafficReportsAWaitingUDPFlowAgain(t *testing.T) {
	base := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	now := base
	tr := newTraffic(func() time.Time { return now })
	tcp, flow := tr.add("a", false), tr.add("b", true)
	tcp.wrote()
	flow.wrote()
	now = base.Add(stallAfter)
	if stalls := tr.stalls(); len(stalls) != 2 || stalls[0].again || stalls[1].again {
		t.Fatalf("first reports %+v", stalls)
	}
	now = base.Add(stallAfter + stallAgain - time.Second)
	flow.wrote() // still sending, still no answer
	tcp.wrote()
	if stalls := tr.stalls(); len(stalls) != 0 {
		t.Fatalf("reported again too soon: %+v", stalls)
	}
	now = base.Add(stallAfter + stallAgain)
	stalls := tr.stalls()
	if len(stalls) != 1 || stalls[0].Server != "b" || !stalls[0].UDP || !stalls[0].again || !stalls[0].Since.Equal(base) {
		t.Fatalf("the waiting UDP flow again: %+v", stalls)
	}
	// A flow that stopped sending is not reported again.
	now = base.Add(stallAfter + 2*stallAgain)
	if stalls := tr.stalls(); len(stalls) != 0 {
		t.Fatalf("a flow that sends nothing reported again: %+v", stalls)
	}
}

// A TCP-only stall eviction closes the evicted server's TCP connections without disturbing its healthy UDP flows,
// even when the replacement TCP server's UDP is broken.
func TestTCPStallEvictionLeavesHealthyUDPFlowsAlone(t *testing.T) {
	b := newTestBox(t, "a", "b")
	b.servers["b"].setUDP(false)
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
	b.start()
	ready(t, auto)
	eventually(t, "a's UDP checked", func() bool { return udpOf(auto, "a") == selector.UDPWorks })

	tcp := dial(t, auto)
	flow, err := auto.ListenPacket(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { flow.Close() })
	answers := flowReader(t, flow)
	answerFrom(t, flow, answers, "a")

	// Feed two full TCP stalls spaced 10s apart on a so TCP evicts a -> b (CloseConns{TCPOnly: true})
	// while b's UDP is broken.
	auto.runner.access.Lock()
	var shift time.Duration
	baseNow := auto.runner.now
	auto.runner.now = func() time.Time { return baseNow().Add(shift) }
	t1 := auto.runner.clock()
	auto.runner.access.Unlock()

	auto.runner.handle(selector.ConnStalled{Server: "a", Since: t1.Add(-6 * time.Second)})
	auto.runner.access.Lock()
	shift = 10 * time.Second
	t2 := auto.runner.clock()
	auto.runner.access.Unlock()
	auto.runner.handle(selector.ConnStalled{Server: "a", Since: t2.Add(-6 * time.Second)})

	eventually(t, "TCP switched to b", func() bool { return auto.Status().Selected == "b" })
	eventually(t, "b's UDP marked broken", func() bool { return udpOf(auto, "b") == selector.UDPBroken })

	// TCP connection on a must be closed; healthy UDP flow on a must remain open and keep answering through a.
	if _, err := tcp.Read(make([]byte, 1)); err == nil {
		t.Fatal("stalled TCP connection on a was not closed")
	}
	f := flow.(*udpFlow)
	f.access.Lock()
	server, closed := f.server, f.closed
	f.access.Unlock()
	if closed || server != "a" {
		t.Fatalf("healthy UDP flow disturbed on TCP-only stall: server=%s closed=%v", server, closed)
	}
	answerFrom(t, flow, answers, "a")
}
