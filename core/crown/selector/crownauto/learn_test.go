package crownauto

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/selector"
	"ThroneCore/crown/selector/experience"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

func vless(tag, host, id, sni string, reality bool) option.Outbound {
	o := &option.VLESSOutboundOptions{UUID: id}
	o.Server, o.ServerPort = host, 443
	o.TLS = &option.OutboundTLSOptions{Enabled: true, ServerName: sni}
	if reality {
		o.TLS.Reality = &option.OutboundRealityOptions{Enabled: true, PublicKey: "public-" + host}
	}
	return option.Outbound{Type: "vless", Tag: tag, Options: o}
}

func hysteria(tag, host, password string) option.Outbound {
	o := &option.Hysteria2OutboundOptions{Password: password}
	o.Server, o.ServerPort = host, 8443
	return option.Outbound{Type: "hysteria2", Tag: tag, Options: o}
}

func TestIdentify(t *testing.T) {
	const secret = "11111111-2222-3333-4444-555555555555"
	socks := &option.SOCKSOutboundOptions{}
	socks.Server, socks.ServerPort = "127.0.0.1", 40001
	hidden := vless("behind", "203.0.113.9", secret, "a.example", false)
	hidden.Options.(*option.VLESSOutboundOptions).Detour = "hy"
	loop := vless("loop", "203.0.113.10", secret, "", false)
	loop.Options.(*option.VLESSOutboundOptions).Detour = "loop"
	options := &option.Options{Outbounds: []option.Outbound{
		vless("a", "203.0.113.1", secret, "a.example", true),
		vless("renamed", "203.0.113.1", "another", "a.example", true),
		vless("b", "203.0.113.2", secret, "a.example", true),
		hysteria("hy", "198.51.100.7", secret),
		{Type: "socks", Tag: "xray", Options: socks},
		hidden, loop,
	}}
	a, b, hy := identify(options, "a", nil), identify(options, "b", nil), identify(options, "hy", nil)
	if a.name == "" || a.name != identify(options, "renamed", nil).name {
		t.Error("the key changes with the name or the user of the server")
	}
	if a.name == b.name || a.name == hy.name {
		t.Error("two servers have one key")
	}
	for _, want := range []string{"protocol vless", "security reality", "carrier tcp", "block 203.0.0.0/16", "sni a.example"} {
		if !slices.Contains(a.traits, want) {
			t.Errorf("no %q in %v", want, a.traits)
		}
	}
	if !slices.Contains(hy.traits, "carrier udp") {
		t.Errorf("hysteria2: %v", hy.traits)
	}
	// The provider sees the first hop only.
	if s := identify(options, "behind", nil); s.name == "" || s.name == hy.name || !slices.Equal(s.traits, hy.traits) {
		t.Errorf("a server behind another: %+v", s)
	}
	for _, tag := range []string{"xray", "loop", "none"} {
		if s := identify(options, tag, nil); s.name != "" {
			t.Errorf("%s can be told again: %+v", tag, s)
		}
	}
	for _, s := range []identity{a, b, hy, identify(options, "behind", nil)} {
		if text := s.name + strings.Join(s.traits, " "); strings.Contains(text, secret) {
			t.Errorf("a secret in %q", text)
		}
	}
}

// Servers behind one address, as behind one CDN, are told apart by what routes to them.
func TestIdentifyBehindOneAddress(t *testing.T) {
	behind := func(tag string, transport option.V2RayTransportOptions) option.Outbound {
		o := vless(tag, "cdn.example", "id", "cdn.example", false)
		o.Options.(*option.VLESSOutboundOptions).Transport = &transport
		return o
	}
	ws := func(path string) option.V2RayTransportOptions {
		return option.V2RayTransportOptions{Type: "ws", WebsocketOptions: option.V2RayWebsocketOptions{Path: path}}
	}
	grpc := func(service string) option.V2RayTransportOptions {
		return option.V2RayTransportOptions{Type: "grpc", GRPCOptions: option.V2RayGRPCOptions{ServiceName: service}}
	}
	options := &option.Options{Outbounds: []option.Outbound{
		behind("de", ws("/de")), behind("jp", ws("/jp")), behind("grpc de", grpc("de")), behind("grpc jp", grpc("jp")), behind("again", ws("/de")),
	}}
	names := map[string]string{}
	for _, tag := range []string{"de", "jp", "grpc de", "grpc jp"} {
		name := identify(options, tag, nil).name
		if other, taken := names[name]; taken || name == "" {
			t.Errorf("%q and %q have one name %q", tag, other, name)
		}
		names[name] = tag
	}
	if identify(options, "again", nil).name != identify(options, "de", nil).name {
		t.Error("one server has two names")
	}
	var transport option.V2RayTransportOptions
	if err := json.Unmarshal([]byte(`{"type":"ws","path":"/de","headers":{"Authorization":"Bearer secret","Host":"de.example"}}`), &transport); err != nil {
		t.Fatal(err)
	}
	name := identify(&option.Options{Outbounds: []option.Outbound{behind("de", transport)}}, "de", nil).name
	if strings.Contains(name, "secret") || !strings.Contains(name, "de.example") {
		t.Errorf("the headers in %q", name)
	}
}

func TestLearnKeepsTheConfigClean(t *testing.T) {
	auto := &Options{Outbounds: []string{"a", "hy", "hy2"}}
	other := &Options{Outbounds: []string{"a"}}
	options := &option.Options{Outbounds: []option.Outbound{
		vless("a", "203.0.113.1", "id", "", false), hysteria("hy", "198.51.100.7", "p"), hysteria("hy2", "198.51.100.8", "p"),
		{Type: Type, Tag: "Авто", Options: auto}, {Type: Type, Tag: "other", Options: other},
	}}
	Learn(options, map[string]string{"Авто": "auto"}, experience.New())
	if auto.memory == nil || other.memory != nil {
		t.Error("the wrong selectors learn")
	}
	if s := auto.servers["a"]; slices.Contains(s.traits, "protocol vless") {
		t.Errorf("a trait nobody shares: %v", s.traits)
	}
	if s := auto.servers["hy"]; !slices.Contains(s.traits, "protocol hysteria2") {
		t.Errorf("a shared trait is lost: %v", s.traits)
	}
	if text, err := json.Marshal(auto); err != nil || strings.Contains(string(text), "traits") || strings.Contains(string(text), "servers") {
		t.Errorf("%s %v", text, err)
	}
}

type placedSource struct {
	*fakeSource
	access  sync.Mutex
	place   string
	network uint64
}

func (s *placedSource) Place() (string, uint64) {
	s.access.Lock()
	defer s.access.Unlock()
	return s.place, s.network
}

func (s *placedSource) move(place string, network uint64) {
	s.access.Lock()
	defer s.access.Unlock()
	s.place, s.network = place, network
}

// What a box learned in a network, kept and read by another process, makes the next one start with the server that
// worked there; in another network it knows nothing.
func TestLearnsOverRestart(t *testing.T) {
	names, servers := map[string]string{"a": "a", "b": "b"}, map[string]identity{"a": {name: "a"}, "b": {name: "b"}}
	learned := experience.New()
	view := learned.View(names, nil)
	view.Enter("home")
	view.Picked("Авто", "b", time.Now())
	kept, _ := learned.Export(time.Now())

	for place, want := range map[string]string{"home": "b", "cafe": "a", "": "a"} {
		memory := experience.New()
		if err := memory.Import(kept, time.Now()); err != nil {
			t.Fatal(err)
		}
		source := &placedSource{fakeSource: &fakeSource{available: true}, place: place, network: 1}
		useSource(t, source)
		box := newTestBox(t, "a", "b")
		auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: servers})
		box.start()
		ready(t, auto)
		if got := auto.Status().Selected; got != want {
			t.Errorf("in %q it starts with %s, want %s", place, got, want)
		}
		if place != "cafe" {
			continue
		}
		// The device comes home on the run.
		source.move("home", 2)
		source.send(NetworkChanged)
		eventually(t, "the server known at home", func() bool { return auto.Status().Selected == "b" })
		if status := auto.Status(); status.LastSwitchReason != "known" {
			t.Errorf("reason %q", status.LastSwitchReason)
		}
	}
}

// The selectors tell the memory where they work: after a failover, the server that took the traffic.
func TestTeachesTheMemory(t *testing.T) {
	names, servers := map[string]string{"a": "a", "b": "b"}, map[string]identity{"a": {name: "a"}, "b": {name: "b"}}
	memory := experience.New()
	useSource(t, &placedSource{fakeSource: &fakeSource{available: true}, place: "home", network: 1})
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: servers})
	box.start()
	ready(t, auto)
	box.servers["a"].set(false, false)
	auto.CheckOutbounds()
	eventually(t, "the failover", func() bool { return auto.Status().Selected == "b" })
	view := memory.View(names, nil)
	view.Enter("home")
	eventually(t, "the memory of it", func() bool { return slices.Equal(view.Pick("Авто", time.Now()), []string{"b"}) })
}

// The addresses of a new network come up one by one: the name it has at last is the one it is remembered by, and what
// is known of it still counts while nothing answered here.
func TestPlaceComesLate(t *testing.T) {
	names, servers := map[string]string{"a": "a", "b": "b"}, map[string]identity{"a": {name: "a"}, "b": {name: "b"}}
	memory := experience.New()
	view := memory.View(names, nil)
	view.Enter("home")
	view.Picked("Авто", "b", time.Now())
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: "work", network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: servers})
	box.start()
	ready(t, auto)
	// The next network: no server answers before its last address is up.
	for _, s := range box.servers {
		s.set(false, true)
	}
	source.move("half of home", 2)
	source.send(NetworkChanged)
	source.move("home", 2)
	eventually(t, "the server known at home", func() bool { return auto.Status().Selected == "b" })
	for _, s := range box.servers {
		s.set(true, false)
	}
	if status := auto.Status(); status.LastSwitchReason != "known" {
		t.Errorf("reason %q", status.LastSwitchReason)
	}
	// A name of another network waits for its event.
	source.move("elsewhere", 3)
	time.Sleep(50 * time.Millisecond)
	auto.runner.access.Lock()
	place := auto.runner.place
	auto.runner.access.Unlock()
	if place != "home" {
		t.Errorf("in %q before the network changed", place)
	}
}

// A Mac that joins a network has an IPv6 address first, loses it, and comes back with the IPv4 one that names the network.
// The servers answer at once then, before the next look at the name: what is known of the network counts all the same,
// and is not written over with the server the device came with.
func TestPlaceComesWithTheReturn(t *testing.T) {
	names, servers := map[string]string{"a": "a", "b": "b"}, map[string]identity{"a": {name: "a"}, "b": {name: "b"}}
	for _, c := range []struct{ lost, tick bool }{{true, false}, {true, true}, {false, false}} { // or the second address comes up beside the first
		lost := c.lost
		memory := experience.New()
		view := memory.View(names, nil)
		view.Enter("home")
		view.Picked("Авто", "b", time.Now())
		source := &placedSource{fakeSource: &fakeSource{available: true}, place: "work", network: 1}
		useSource(t, source)
		box := newTestBox(t, "a", "b")
		auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: servers})
		box.start()
		ready(t, auto)
		source.move("half of home", 2)
		source.send(NetworkChanged)
		if lost {
			source.move("", 0)
			source.send(NetworkLost)
			source.move("home", 2)
			if c.tick { // the timer sees the name before the event
				auto.runner.handle(selector.Tick{})
			}
			source.send(NetworkBack)
			if got := auto.Status().Selected; got != "b" {
				t.Errorf("back with the name of home it starts with %s", got)
			}
		} else {
			ready(t, auto)
			source.move("home", 2)
		}
		eventually(t, "the server known at home", func() bool { return auto.Status().Selected == "b" })
		ready(t, auto)
		if status := auto.Status(); status.Selected != "b" || status.LastSwitchReason != "known" {
			t.Errorf("lost %v: %s, %q", lost, status.Selected, status.LastSwitchReason)
		}
		if got := view.Pick("Авто", time.Now()); !slices.Equal(got, []string{"b"}) {
			t.Errorf("lost %v: home is remembered with %v", lost, got)
		}
	}
}

// The network returns with a better name: that is one arrival, and each server is checked once for it. While nobody answers
// the checks of a minute are few, and the servers may work a few seconds later.
func TestReturnWithANameIsOneArrival(t *testing.T) {
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: "half of home", network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b", "c")
	servers := map[string]identity{"a": {name: "a"}, "b": {name: "b"}, "c": {name: "c"}}
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b", "c"}, memory: experience.New(), servers: servers})
	var checks atomic.Int64
	auto.runner.probe = func(context.Context, string, adapter.Outbound) (time.Duration, error) {
		checks.Add(1)
		return 0, errors.New("no way yet")
	}
	box.start()
	settled := func() bool { return auto.Status().MembersCooldown == 3 && auto.Status().ProbesInFlight == 0 }
	eventually(t, "all have failed", settled)
	source.move("", 0)
	source.send(NetworkLost)
	before := checks.Load()
	source.move("home", 1)
	source.send(NetworkBack)
	eventually(t, "all have failed again", settled)
	if n := checks.Load() - before; n != 3 {
		t.Errorf("%d checks of 3 servers", n)
	}
}

// It is the same network still: the server that the name before brought is a guess, and the faster one it was taken
// instead of gets its place back.
func TestReturnWithANameKeepsTheGuess(t *testing.T) {
	memory := experience.New()
	view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("half of home")
	view.Picked("Авто", "b", time.Now())
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: "half of home", network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, Tolerance: 300, memory: memory, servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
	start := time.Now()
	var elapsed atomic.Int64
	auto.runner.now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	auto.runner.probe = func(_ context.Context, _ string, server adapter.Outbound) (time.Duration, error) {
		if server.Tag() == "b" {
			return 200 * time.Millisecond, nil
		}
		return 40 * time.Millisecond, nil
	}
	settled := func() bool { return auto.Status().MembersAlive == 2 && auto.Status().ProbesInFlight == 0 }
	box.start()
	eventually(t, "the first answers", settled)
	source.move("", 0)
	source.send(NetworkLost)
	source.move("home", 1)
	source.send(NetworkBack)
	eventually(t, "the answers after the return", settled)
	if got := auto.Status().Selected; got != "b" {
		t.Fatalf("back on %s", got)
	}
	for second := 1; second <= 120 && auto.Status().Selected == "b"; second++ {
		elapsed.Store(int64(time.Duration(second) * time.Second))
		auto.runner.handle(selector.Tick{})
		eventually(t, "the checks", settled)
	}
	if got := auto.Status().Selected; got != "a" {
		t.Errorf("a never got its place back from %s", got)
	}
}

// The device wakes in the network it fell asleep in, long after it came there: the name may come late again.
func TestPlaceComesLateAfterAWake(t *testing.T) {
	memory := experience.New()
	view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	view.Picked("Авто", "b", time.Now())
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: "half of home", network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
	box.start()
	ready(t, auto)
	r := auto.runner
	r.access.Lock()
	r.arrivedAt = r.arrivedAt.Add(-time.Hour)
	r.access.Unlock()
	source.send(NetworkWoke)
	ready(t, auto)
	source.move("home", 1)
	for start := time.Now(); auto.Status().Selected != "b"; time.Sleep(placeEvery / 20) {
		if time.Since(start) > 3*placeEvery {
			t.Fatal("the name was not looked at")
		}
	}
}

// A name may be followed by a better one: each is looked at for as long as the first.
func TestPlaceComesInSteps(t *testing.T) {
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: "a third of home", network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: experience.New(), servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
	box.start()
	ready(t, auto)
	source.move("half of home", 1)
	r := auto.runner
	r.access.Lock()
	defer r.access.Unlock()
	r.arrivedAt = r.arrivedAt.Add(-placeSettles)
	r.placedLocked()
	if now := r.clock(); r.place != "half of home" || r.nextAt.IsZero() || r.nextAt.After(now.Add(placeEvery)) {
		t.Errorf("in %q, the next look in %v", r.place, r.nextAt.Sub(now))
	}
}

// The network returns with a better name each time, and the servers start over: so does the count of their good checks.
func TestStreakStartsOverWithTheName(t *testing.T) {
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: "a third of home", network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: experience.New(), servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
	box.start()
	ready(t, auto)
	for _, name := range []string{"half of home", "home"} {
		source.move("", 0)
		source.send(NetworkLost)
		source.move(name, 1)
		source.send(NetworkBack)
		eventually(t, "both answer", func() bool { return auto.Status().MembersAlive == 2 })
		if got := auto.Status().Members[0].Streak; got != 1 {
			t.Errorf("%s: %d good checks in a row, after one", name, got)
		}
	}
}

// The answers of many servers do not put off the look at the name.
func TestPlaceIsLookedAtBetweenTheAnswers(t *testing.T) {
	memory := experience.New()
	view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	view.Picked("Авто", "b", time.Now())
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: "work", network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
	box.start()
	ready(t, auto)
	source.move("half of home", 2)
	source.send(NetworkChanged)
	source.move("home", 2)
	for start := time.Now(); auto.Status().Selected != "b"; time.Sleep(placeEvery / 20) {
		if time.Since(start) > 3*placeEvery {
			t.Fatal("the name was not looked at")
		}
		auto.runner.handle(selector.ConnAnswered{Server: "a"})
	}
}

// The last look comes while the name still counts, and there is none after it.
func TestTheLastLookAtThePlaceIsInTime(t *testing.T) {
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: "home", network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: experience.New(), servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
	box.start()
	ready(t, auto)
	r := auto.runner
	r.access.Lock()
	defer r.access.Unlock()
	now := r.clock()
	next, _ := r.machine.Next()
	for ago := placeEvery; ago > 0; ago -= placeEvery / 20 { // the last looks fell anywhere in the second before
		r.arrivedAt, r.lookedAt = now.Add(ago-placeSettles), now
		r.scheduleLocked(now)
		if left := r.arrivedAt.Add(placeSettles).Sub(r.nextAt); left <= 0 && r.nextAt != next {
			t.Errorf("a look %v before the end is followed by one %v after it", ago, -left)
		} else if ago > placeEvery/2 && r.nextAt == next {
			t.Errorf("a look %v before the end is the last", ago)
		}
	}
}

// The name that comes late is of a network with nothing to know: the reason of the first switch goes with the first name.
func TestTheReasonLeavesWithThePlace(t *testing.T) {
	memory := experience.New()
	view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	view.Picked("Авто", "b", time.Now())
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: "home", network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
	box.start()
	ready(t, auto)
	if reason := auto.Status().LastSwitchReason; reason != "known" {
		t.Fatalf("at home the reason is %q", reason)
	}
	source.move("cafe", 1)
	auto.runner.handle(selector.Tick{})
	if reason := auto.Status().LastSwitchReason; reason == "known" {
		t.Error("the cafe is known")
	}
}

// The device moves between the look at the network and the subscription to its changes: it learns where it is.
type movingSource struct {
	*placedSource
	moved func(f func(NetworkEvent))
}

func (s movingSource) Subscribe(f func(NetworkEvent)) func() {
	defer s.moved(f)
	return s.placedSource.Subscribe(f)
}

func TestMovesWhileStarting(t *testing.T) {
	memory := experience.New()
	view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("work")
	view.Picked("Авто", "b", time.Now())
	var checks atomic.Int64
	start := func(moved func(*placedSource, func(NetworkEvent))) (*placedSource, *Outbound) {
		source := &placedSource{fakeSource: &fakeSource{available: true}, place: "home", network: 1}
		useSource(t, movingSource{source, func(f func(NetworkEvent)) { moved(source, f) }})
		box := newTestBox(t, "a", "b")
		auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
		checks.Store(0)
		probe := auto.runner.probe
		auto.runner.probe = func(ctx context.Context, link string, server adapter.Outbound) (time.Duration, error) {
			checks.Add(1)
			return probe(ctx, link, server)
		}
		box.start()
		return source, auto
	}
	place := func(auto *Outbound) string {
		auto.runner.access.Lock()
		defer auto.runner.access.Unlock()
		return auto.runner.place
	}

	source, auto := start(func(s *placedSource, _ func(NetworkEvent)) { s.move("work", 2) })
	ready(t, auto)
	if at := place(auto); at != "work" {
		t.Errorf("learns in %q", at)
	}
	if n := checks.Load(); n != 2 {
		t.Errorf("%d checks of 2 servers: it starts twice", n)
	}
	source.send(NetworkChanged) // the event of the same move, on its way since
	ready(t, auto)
	if status := auto.Status(); status.Selected != "b" || status.LastSwitchReason != "known" {
		t.Errorf("after its event: %s, %q", status.Selected, status.LastSwitchReason)
	}

	// The address that names the network comes in that moment: it starts there, with the server known in it.
	_, auto = start(func(s *placedSource, _ func(NetworkEvent)) { s.move("work", 1) })
	if at, got := place(auto), auto.Status().Selected; at != "work" || got != "b" {
		t.Errorf("with the name of work it starts in %q on %s", at, got)
	}
	ready(t, auto)
	if n := checks.Load(); n != 2 {
		t.Errorf("%d checks of 2 servers with the name of work", n)
	}

	// The network goes in that moment, and comes back.
	set := func(s *placedSource, available bool) {
		s.fakeSource.access.Lock()
		defer s.fakeSource.access.Unlock()
		s.available = available
	}
	source, auto = start(func(s *placedSource, f func(NetworkEvent)) {
		s.move("", 0)
		set(s, false)
		f(NetworkLost)
	})
	if !auto.Status().Suspended {
		t.Fatal("it does not wait for a network")
	}
	source.move("home", 1)
	set(source, true)
	source.send(NetworkBack)
	ready(t, auto)
	if at := place(auto); at != "home" {
		t.Errorf("back at home it learns in %q", at)
	}

	// The network changes, goes and comes back, and only the end of it is heard.
	source, auto = start(func(s *placedSource, f func(NetworkEvent)) {
		s.move("", 0)
		set(s, false)
		f(NetworkLost)
	})
	source.move("work", 2)
	set(source, true)
	source.send(NetworkBack)
	ready(t, auto)
	if at := place(auto); at != "work" || auto.Status().Selected != "b" {
		t.Errorf("at work it learns in %q, on %s", at, auto.Status().Selected)
	}
}

// The machine acts for a moment longer on what it read of the name before: a switch it makes then says nothing of this one.
func TestARecordOfTheNameBeforeExplainsNothing(t *testing.T) {
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("half")
	view.Stalled("a", time.Now().Add(-time.Hour))
	r, o := &runner{view: view, now: time.Now}, &Outbound{}
	for place, want := range map[string]string{"half": "steadier", "home": ""} {
		view.Enter(place)
		o.switched(time.Now(), selector.Select{Policy: "Авто", From: "a", Server: "b", Reason: selector.ReasonSteadier}, true)
		if got := r.whyLocked(o); got != want {
			t.Errorf("%s: %q, want %q", place, got, want)
		}
	}
}

// The network comes back with a better name, or only gets one. The switch off a failed server stays explained, and so does
// the one the memory made when it says the same of the new name. In another network nothing does.
func TestTheReasonStaysWithTheNetwork(t *testing.T) {
	for name, c := range map[string]struct {
		known  []string // where b is
		fails  bool     // a, at the start
		froze  string   // where a froze
		reason string
		after  string
	}{
		"a failure":             {nil, true, "", "failover", "failover"},
		"known under both":      {[]string{"half", "home"}, false, "", "known", "known"},
		"known under the first": {[]string{"half"}, false, "", "known", ""},
		"froze under both":      {nil, false, "half home", "steadier", "steadier"},
		"froze under the first": {nil, false, "half", "steadier", ""},
	} {
		for _, how := range []string{"named", "named twice", "back", "another"} {
			memory := experience.New()
			view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
			for _, place := range c.known {
				view.Enter(place)
				view.Picked("Авто", "b", time.Now())
			}
			for _, place := range strings.Fields(c.froze) {
				view.Enter(place)
				for i := range 3 {
					view.Stalled("a", time.Now().Add(time.Duration(i-3)*time.Hour))
				}
			}
			source := &placedSource{fakeSource: &fakeSource{available: true}, place: "half", network: 1}
			useSource(t, source)
			box := newTestBox(t, "a", "b")
			if c.fails {
				box.servers["a"].set(false, false)
			}
			options := Options{Outbounds: []string{"a", "b"}, Tolerance: 300, memory: memory, servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}}
			if c.froze != "" {
				options.Warm = []option.AutoSelectorWarmEntry{{Tag: "a", RTT: 40, Age: 2}, {Tag: "b", RTT: 80, Age: 2}}
			}
			auto := box.add("Авто", options)
			box.start()
			eventually(t, name, func() bool { return auto.Status().Selected == "b" && auto.Status().ProbesInFlight == 0 })
			before := auto.Status()
			if before.LastSwitchReason != c.reason {
				t.Fatalf("%s: the reason is %q at first", name, before.LastSwitchReason)
			}
			want := c.after
			switch how {
			case "named", "named twice": // the name in between is not known
				if how == "named twice" {
					source.move("home?", 1)
					auto.runner.handle(selector.Tick{})
				}
				source.move("home", 1)
				auto.runner.handle(selector.Tick{})
			case "back":
				source.move("", 0)
				source.send(NetworkLost)
				source.move("home", 1)
				source.send(NetworkBack)
			case "another":
				want = ""
				source.move("home", 2)
				source.send(NetworkChanged)
			}
			ready(t, auto)
			if after := auto.Status(); after.LastSwitchReason != want || !after.LastSwitchAt.Equal(before.LastSwitchAt) {
				t.Errorf("%s, %s: the reason is %q, want %q", name, how, after.LastSwitchReason, want)
			}
		}
	}
}

// People send the log to support: it says that a network is known, not which one.
func TestLogDoesNotNameTheNetwork(t *testing.T) {
	const home, work = "4fb899fde42a61827b3e", "77d1c0a2b9e8f3541c6a"
	memory := experience.New()
	view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter(home)
	view.Picked("Авто", "b", time.Now())
	source := &placedSource{fakeSource: &fakeSource{available: true}, place: home, network: 1}
	useSource(t, source)
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory,
		servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
	box.start()
	ready(t, auto)
	source.move(work, 2)
	source.send(NetworkChanged)
	ready(t, auto)
	if reason := auto.Status().LastSwitchReason; reason != "" {
		t.Errorf("at work the reason is %q, of home", reason)
	}
	log := box.logs.String()
	for _, name := range []string{home, work} {
		if strings.Contains(log, name) {
			t.Errorf("the log names the network: %s", log)
		}
	}
	for _, line := range []string{"learning in a network it was in before", "learning in a new network"} {
		if !strings.Contains(log, line) {
			t.Errorf("the log has no %q: %s", line, log)
		}
	}
}

type selectionCache struct {
	adapter.CacheFile
	access   sync.Mutex
	selected string
}

func (c *selectionCache) StoreSelected(_, selected string) error {
	c.access.Lock()
	defer c.access.Unlock()
	c.selected = selected
	return nil
}

func (c *selectionCache) LoadSelected(string) string {
	c.access.Lock()
	defer c.access.Unlock()
	return c.selected
}

// What the memory gave becomes the last selection, the one a run without the memory starts with, once it has answered.
func TestGuessIsStoredWhenItAnswers(t *testing.T) {
	memory := experience.New()
	view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	view.Picked("Авто", "b", time.Now())
	useSource(t, &placedSource{fakeSource: &fakeSource{available: true}, place: "home", network: 1})
	box := newTestBox(t, "a", "b")
	cache := &selectionCache{selected: "a"}
	service.MustRegister[adapter.CacheFile](box.ctx, cache)
	box.servers["b"].access.Lock() // its check waits
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory,
		servers: map[string]identity{"a": {name: "a"}, "b": {name: "b"}}})
	box.start()
	eventually(t, "the server known at home", func() bool { return auto.Status().Selected == "b" })
	stored := cache.LoadSelected("")
	box.servers["b"].access.Unlock()
	if stored != "a" {
		t.Errorf("%s is stored before it answered", stored)
	}
	eventually(t, "the store of it", func() bool { return cache.LoadSelected("") == "b" })
}

// So does what the last run measured: a selection that froze here, or failed, gives way at once, and the cache waits.
func TestStartsAwayFromWhatFailed(t *testing.T) {
	names, servers := map[string]string{"a": "a", "b": "b"}, map[string]identity{"a": {name: "a"}, "b": {name: "b"}}
	for name, c := range map[string]struct {
		stalls int
		rtt    uint16
	}{"froze": {2, 40}, "failed": {0, 0}} {
		memory := experience.New()
		view := memory.View(names, nil)
		view.Enter("home")
		view.Picked("Авто", "a", time.Now().Add(-time.Hour))
		for i := range c.stalls {
			view.Stalled("a", time.Now().Add(time.Duration(i-5)*time.Minute))
		}
		useSource(t, &placedSource{fakeSource: &fakeSource{available: true}, place: "home", network: 1})
		box := newTestBox(t, "a", "b")
		cache := &selectionCache{selected: "a"}
		service.MustRegister[adapter.CacheFile](box.ctx, cache)
		box.servers["b"].access.Lock() // its check waits
		auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: servers,
			Warm: []option.AutoSelectorWarmEntry{{Tag: "a", RTT: c.rtt, Age: 2}, {Tag: "b", RTT: 80, Age: 2}}})
		box.start()
		selected, stored := auto.Status().Selected, cache.LoadSelected("")
		box.servers["b"].access.Unlock()
		if selected != "b" || stored != "a" {
			t.Errorf("%s: starts with %s, %s is stored", name, selected, stored)
		}
		eventually(t, "the store of it", func() bool { return cache.LoadSelected("") == "b" })
	}
}

// A server the user holds is the user's choice, not what works here.
func TestAPinTeachesNothing(t *testing.T) {
	names, servers := map[string]string{"a": "a", "b": "b"}, map[string]identity{"a": {name: "a"}, "b": {name: "b"}}
	memory := experience.New()
	view := memory.View(names, nil)
	view.Enter("home")
	view.Picked("Авто", "a", time.Now())
	useSource(t, &placedSource{fakeSource: &fakeSource{available: true}, place: "home", network: 1})
	box := newTestBox(t, "a", "b")
	auto := box.add("Авто", Options{Outbounds: []string{"a", "b"}, memory: memory, servers: servers})
	box.start()
	ready(t, auto)
	auto.SelectOutbound("a")
	box.servers["a"].set(false, false)
	auto.CheckOutbounds()
	eventually(t, "the failover behind the pin", func() bool {
		auto.runner.access.Lock()
		defer auto.runner.access.Unlock()
		return auto.runner.machine.Selected("Авто") == "b"
	})
	if pick := view.Pick("Авто", time.Now()); !slices.Equal(pick, []string{"a"}) {
		t.Errorf("remembered %v", pick)
	}
}

// A search that found a stopgap first and then a better server tells why the server before them was left, where the client
// says why.
func TestTheCauseOfADoubleSwitch(t *testing.T) {
	now := time.Now()
	for _, learns := range []bool{false, true} {
		for cause, want := range map[selector.Reason]selector.Reason{"": selector.ReasonUp, selector.ReasonStalls: selector.ReasonStalls} {
			if !learns {
				want = selector.ReasonUp
			}
			o := &Outbound{unexplained: true}
			o.switched(now, selector.Select{Policy: "Авто", From: "w", Server: "b", Reason: selector.ReasonUp, Cause: cause}, learns)
			if got := new(runner).whyLocked(o); got != string(want) || !o.lastSwitchAt.Equal(now) {
				t.Errorf("cause %q, learns %v: %q, want %q", cause, learns, got, want)
			}
		}
	}
}
