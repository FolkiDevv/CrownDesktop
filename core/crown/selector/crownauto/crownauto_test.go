package crownauto

import (
	"context"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/common/json/badoption"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

var destination = M.ParseSocksaddr("example.org:443")

func dial(t *testing.T, o *Outbound) net.Conn {
	t.Helper()
	conn, err := o.DialContext(context.Background(), N.NetworkTCP, destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func ready(t *testing.T, o *Outbound) {
	t.Helper()
	eventually(t, o.Tag()+" ready", func() bool { return o.Status().Phase == phaseReady })
}

func TestConvertMovesOnlyTheNamedAutoSelectors(t *testing.T) {
	options := &option.Options{Outbounds: []option.Outbound{
		{Type: C.TypeDirect, Tag: "a", Options: &option.DirectOutboundOptions{}},
		{Type: C.TypeAutoSelector, Tag: "Авто", Options: &option.AutoSelectorOutboundOptions{
			Outbounds: []string{"a", "b"}, URL: "http://check/", Strategy: group.StrategyPriority, Tiers: [][]string{{"a"}},
			Timeout: badoption.Duration(time.Second), Tolerance: 50, Pinned: "b", DialRetries: 4,
			Warm: []option.AutoSelectorWarmEntry{{Tag: "a", RTT: 120, Age: 3}},
		}},
		{Type: C.TypeAutoSelector, Tag: "mine", Options: &option.AutoSelectorOutboundOptions{Outbounds: []string{"a"}}},
		{Type: C.TypeAutoSelector, Tag: "balanced", Options: &option.AutoSelectorOutboundOptions{Outbounds: []string{"a"}, Balance: true}},
	}}
	moved := Convert(options, []string{"Авто", "balanced", "a", "absent"})
	if !reflect.DeepEqual(moved, []string{"Авто"}) {
		t.Fatalf("moved %v", moved)
	}
	if options.Outbounds[0].Type != C.TypeDirect || options.Outbounds[2].Type != C.TypeAutoSelector ||
		options.Outbounds[3].Type != C.TypeAutoSelector {
		t.Fatalf("moved what it must not: %+v", options.Outbounds)
	}
	got := options.Outbounds[1]
	want := &Options{
		Outbounds: []string{"a", "b"}, URL: "http://check/", Strategy: group.StrategyPriority, Tiers: [][]string{{"a"}},
		Tolerance: 50, Pinned: "b", DialRetries: 4,
		Warm: []option.AutoSelectorWarmEntry{{Tag: "a", RTT: 120, Age: 3}},
	}
	if got.Type != Type || !reflect.DeepEqual(got.Options, want) {
		t.Fatalf("got %s %+v, want %+v", got.Type, got.Options, want)
	}
}

// The tiers keep the priorities of auto-selector: the «Авто» watcher reads the tier of the selection as its priority.
func TestTiersAreNumberedAsAutoSelectorPriorities(t *testing.T) {
	for name, c := range map[string]struct {
		options Options
		want    [][]string
	}{
		"latency":            {Options{Outbounds: []string{"a", "b"}}, [][]string{{"a", "b"}}},
		"priority, no tiers": {Options{Outbounds: []string{"a", "b"}, Strategy: "priority"}, [][]string{{"a"}, {"b"}}},
		"unlisted last":      {Options{Outbounds: []string{"a", "b", "c"}, Strategy: "priority", Tiers: [][]string{{"b"}}}, [][]string{{"b"}, {"a", "c"}}},
		"empty tier kept":    {Options{Outbounds: []string{"a", "b"}, Strategy: "priority", Tiers: [][]string{{}, {"a"}}}, [][]string{{}, {"a"}, {"b"}}},
		"listed twice":       {Options{Outbounds: []string{"a", "b"}, Strategy: "priority", Tiers: [][]string{{"a"}, {"a", "b"}}}, [][]string{{"a"}, {"b"}}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := c.options.tiers()
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %v %v, want %v", got, err, c.want)
			}
		})
	}
	if _, err := (&Options{Outbounds: []string{"a"}, Strategy: "priority", Tiers: [][]string{{"x"}}}).tiers(); err == nil {
		t.Fatal("a tier of an unknown server is taken")
	}
}

func TestStatusAsAutoSelector(t *testing.T) {
	b := newTestBox(t, "a", "b", "wl")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b", "wl"}, Strategy: "priority", Tiers: [][]string{{"a", "b"}}})
	b.start()
	ready(t, auto)
	status := auto.Status()
	if status.Tag != "Авто" || status.Selected != "a" || status.SelectedUDP != "a" || status.Strategy != "priority" ||
		status.Suspended || status.RoundsCompleted < 1 || status.MembersTotal != 3 || status.Pinned != "" {
		t.Fatalf("status %+v", status)
	}
	eventually(t, "every server checked", func() bool { return auto.Status().MembersAlive == 3 })
	priority := map[string]int{}
	for _, m := range auto.Status().Members {
		priority[m.Tag] = m.Priority
		if m.State != "ok" || m.AverageMs != 50 || m.Probes == 0 || m.LastOK.IsZero() {
			t.Fatalf("member %+v", m)
		}
		if m.Selected != (m.Tag == "a") {
			t.Fatalf("selected flag of %+v", m)
		}
	}
	if !reflect.DeepEqual(priority, map[string]int{"a": 0, "b": 0, "wl": 1}) {
		t.Fatalf("priorities %v", priority)
	}
}

// Scenario 6 of #203: one failed dial is no command. The dial goes through the backup, the selection and every
// connection stay.
func TestOneFailedDialMovesNothing(t *testing.T) {
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
	b.start()
	ready(t, auto)
	onA := dial(t, auto)

	b.servers["a"].set(true, false)
	onB := dial(t, auto)
	b.servers["a"].set(true, true)
	if n := len(b.servers["b"].conns); n != 1 {
		t.Fatalf("the failed dial was not retried through b: %d connections there", n)
	}
	// The check again of a finds it working.
	eventually(t, "a checked again", func() bool { return stateOf(t, auto, "a") == "ok" && b.servers["a"].checked() >= 2 })
	if selected := auto.Status().Selected; selected != "a" {
		t.Fatalf("one failed dial moved the selection to %s", selected)
	}
	if closed(onA) || closed(onB) {
		t.Fatal("a connection closed")
	}
}

// Scenario 5 of #203: the selected server fails. Only its connections close, once the backup answered after the
// failure (here at its next watch); those through the backup stay.
func TestFailoverClosesOnlyTheFailedServersConnections(t *testing.T) {
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority", WatchInterval: badoption.Duration(300 * time.Millisecond)})
	b.start()
	ready(t, auto)
	onA := dial(t, auto)
	b.servers["a"].set(true, false)
	onB := dial(t, auto)

	// Let the successful check after the first refusal reach the selector before
	// failing a. Otherwise it can arrive after failover and start recovery.
	eventually(t, "a answered after the first refusal", func() bool {
		return b.servers["a"].checked() >= 2 && stateOf(t, auto, "a") == "ok"
	})
	b.servers["a"].set(false, false)
	dial(t, auto) // fails on a, goes through b: a is checked again at once
	eventually(t, "the selection moves to b", func() bool { return auto.Status().Selected == "b" })
	eventually(t, "the connection through a closes", func() bool { return closed(onA) })
	// The line the measurements of the stand (#203) read, as upstream auto-selector writes it.
	if line := "crown-auto-selector[Авто]: auto-selector: tcp a -> b ("; !b.logged(line) {
		t.Fatalf("no %q in the log:\n%s", line, b.logs)
	}
	if closed(onB) {
		t.Fatal("the connection through the working b closed")
	}
	if state := stateOf(t, auto, "a"); state != "dead" {
		t.Fatalf("a is %s", state)
	}
}

// «Авто» and «Авто · белые списки», with the tiers the other way round, share one health: a server is checked once for
// both, while each keeps its own selection.
func TestSelectorsOfOneBoxShareTheHealth(t *testing.T) {
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority", Tiers: [][]string{{"a"}, {"b"}}})
	copied := b.add("Авто · белые списки", Options{Outbounds: []string{"b", "a"}, Strategy: "priority", Tiers: [][]string{{"b"}, {"a"}}})
	other := b.add("country", Options{Outbounds: []string{"a"}, URL: "http://other/"})
	if auto.runner != copied.runner || auto.runner == other.runner {
		t.Fatal("runners are not shared by the check settings")
	}
	b.start()
	ready(t, auto)
	ready(t, copied)
	if auto.Status().Selected != "a" || copied.Status().Selected != "b" {
		t.Fatalf("selections %s, %s", auto.Status().Selected, copied.Status().Selected)
	}
	// The country checks a with its own URL; the shared runner checks a and b once each.
	eventually(t, "the start checks", func() bool { return b.servers["b"].checked() == 1 && b.servers["a"].checked() >= 2 })
	if n := b.servers["a"].checked(); n != 2 {
		t.Fatalf("a checked %d times: once for the shared runner, once for the country", n)
	}
}

func TestPinnedServerTakesNewConnections(t *testing.T) {
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
	b.start()
	ready(t, auto)
	if auto.SelectOutbound("x") {
		t.Fatal("pinned a server outside the group")
	}
	if !auto.SelectOutbound("b") || auto.Selected(N.NetworkTCP).Tag() != "b" || auto.Status().Pinned != "b" {
		t.Fatal("the pin does not take the connections")
	}
	auto.SelectOutbound("")
	if auto.Selected(N.NetworkTCP).Tag() != "a" {
		t.Fatal("the released pin still takes the connections")
	}
}

// The router dials a plain server through the group: Selected hands out a handle with the server's identity.
func TestSelectedIsAHandleOfThePlainServer(t *testing.T) {
	b := newTestBox(t, "a")
	auto := b.add("Авто", Options{Outbounds: []string{"a"}})
	b.start()
	selected := auto.Selected(N.NetworkTCP)
	if _, isHandle := selected.(*memberHandle); !isHandle || selected.Tag() != "a" {
		t.Fatalf("selected %T %s", selected, selected.Tag())
	}
	if references, _ := auto.References(); !reflect.DeepEqual(references, []string{"a"}) {
		t.Fatalf("references %v", references)
	}
}

type fakeSource struct {
	access    sync.Mutex
	available bool
	f         func(NetworkEvent)
}

func (s *fakeSource) Available() bool {
	s.access.Lock()
	defer s.access.Unlock()
	return s.available
}

func (s *fakeSource) Subscribe(f func(NetworkEvent)) func() {
	s.access.Lock()
	s.f = f
	s.access.Unlock()
	return func() {
		s.access.Lock()
		s.f = nil
		s.access.Unlock()
	}
}

func (s *fakeSource) send(e NetworkEvent) {
	s.access.Lock()
	f := s.f
	s.access.Unlock()
	f(e)
}

func useSource(t *testing.T, source NetworkSource) {
	SetNetworkSource(source)
	t.Cleanup(func() { SetNetworkSource(nil) })
}

func TestNetworkFromTheSource(t *testing.T) {
	source := &fakeSource{available: false}
	useSource(t, source)
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}})
	b.start()
	status := auto.Status()
	if !status.Suspended || status.Phase != phaseSuspended || status.SuspendedSince.IsZero() {
		t.Fatalf("started without a network: %+v", status)
	}
	source.send(NetworkChanged)
	ready(t, auto)
	source.send(NetworkLost)
	if !auto.Status().Suspended {
		t.Fatal("the loss is not seen")
	}
	// The source speaks for the network: sing-box's word on the interfaces is ignored.
	auto.InterfaceUpdated(context.Background())
	if !auto.Status().Suspended {
		t.Fatal("an interface update took the network back")
	}
	source.send(NetworkBack)
	if status := auto.Status(); status.Suspended || status.Phase == phaseSuspended {
		t.Fatalf("back: %+v", status)
	}
	auto.Close()
	source.access.Lock()
	subscribed := source.f != nil
	source.access.Unlock()
	if subscribed {
		t.Fatal("the closed selector is still subscribed")
	}
}

// Without a source a change of the interfaces is a change of network: every server is checked again.
func TestInterfaceUpdateWithoutASourceChecksAgain(t *testing.T) {
	b := newTestBox(t, "a")
	auto := b.add("Авто", Options{Outbounds: []string{"a"}})
	b.start()
	ready(t, auto)
	before := b.servers["a"].checked()
	auto.InterfaceUpdated(context.Background())
	eventually(t, "a checked again", func() bool { return b.servers["a"].checked() > before })
}

func TestCloseStopsTheChecks(t *testing.T) {
	b := newTestBox(t, "a")
	auto := b.add("Авто", Options{Outbounds: []string{"a"}})
	b.start()
	ready(t, auto)
	auto.Close()
	before := b.servers["a"].checked()
	auto.CheckOutbounds()
	time.Sleep(50 * time.Millisecond)
	if after := b.servers["a"].checked(); after != before {
		t.Fatalf("checked %d times after close", after-before)
	}
}

// UDP never goes to a server without UDP, selected or pinned: the router would reject the flow.
func TestUDPNeverGoesToAServerWithoutUDP(t *testing.T) {
	b := newTestBox(t, "a", "b")
	b.servers["a"].tcpOnly = true
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
	b.start()
	ready(t, auto)
	if tcp, udp := auto.Selected(N.NetworkTCP).Tag(), auto.Selected(N.NetworkUDP).Tag(); tcp != "a" || udp != "b" {
		t.Fatalf("tcp %s, udp %s", tcp, udp)
	}
	auto.SelectOutbound("a")
	if status := auto.Status(); status.Selected != "a" || status.SelectedUDP != "b" {
		t.Fatalf("pinned a: selected %s, udp %s", status.Selected, status.SelectedUDP)
	}
}

// «Recheck» without a network leaves the selector offline: the checks would fail for want of the network.
func TestRecheckWithoutANetworkStaysOffline(t *testing.T) {
	source := &fakeSource{available: true}
	useSource(t, source)
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}})
	b.start()
	ready(t, auto)
	source.send(NetworkLost)
	auto.CheckOutbounds()
	if status := auto.Status(); !status.Suspended {
		t.Fatalf("recheck took the network back: %+v", status)
	}
}

// A check counts when its result comes back, and the streak is the good results in a row, as the client's
// telemetry reads them.
func TestProbesCountResults(t *testing.T) {
	b := newTestBox(t, "a")
	auto := b.add("Авто", Options{Outbounds: []string{"a"}})
	b.start()
	ready(t, auto)
	member := auto.Status().Members[0]
	if member.Probes != member.Samples || member.Probes == 0 || member.Streak != member.Probes {
		t.Fatalf("probes %d, samples %d, streak %d", member.Probes, member.Samples, member.Streak)
	}
}

// Each check runs within the deadline the model gives it: the whole timeout at first, the server's own deadline once
// its checks answered (#206).
func TestChecksRunWithinTheirOwnDeadline(t *testing.T) {
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority", WatchInterval: badoption.Duration(200 * time.Millisecond)})
	var (
		access sync.Mutex
		budget []time.Duration
	)
	auto.runner.probe = func(ctx context.Context, link string, detour adapter.Outbound) (time.Duration, error) {
		if deadline, ok := ctx.Deadline(); ok && detour.Tag() == "a" {
			access.Lock()
			budget = append(budget, time.Until(deadline))
			access.Unlock()
		}
		return probe(ctx, link, detour)
	}
	b.start()
	ready(t, auto)
	params := selector.DefaultParams()
	eventually(t, "a checked a few times", func() bool {
		access.Lock()
		defer access.Unlock()
		return len(budget) >= 3
	})
	access.Lock()
	defer access.Unlock()
	if first := budget[0]; first <= params.ProbeTimeoutMin || first > params.ProbeTimeout {
		t.Fatalf("the first check had %v, want the whole %v", first, params.ProbeTimeout)
	}
	if last := budget[len(budget)-1]; last > params.ProbeTimeoutMin {
		t.Fatalf("a check of a measured server had %v, want %v at most", last, params.ProbeTimeoutMin)
	}
}
