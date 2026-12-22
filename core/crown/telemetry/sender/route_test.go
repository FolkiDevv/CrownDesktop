package sender

import (
	"reflect"
	"testing"
)

// The plan of paths: Crown's VPN on — through the core, then past the tunnel unless another VPN holds the device
// (FolkiDevv/Crown#75); off — the ordinary way, never bound.
func TestThePlan(t *testing.T) {
	core, direct := (&dialTo{}).dial, (&dialTo{}).dial
	for _, c := range []struct {
		name   string
		routes Routes
		want   []Path
	}{
		{"vpn off", Routes{Direct: direct}, []Path{PathDefault}},
		{"vpn off, another vpn", Routes{Direct: direct, ForeignVPN: true}, []Path{PathDefault}},
		{"vpn on", Routes{Core: core, Direct: direct}, []Path{PathCore, PathDirect}},
		{"vpn on, another vpn", Routes{Core: core, Direct: direct, ForeignVPN: true}, []Path{PathCore}},
		{"vpn on, no network", Routes{Core: core, NoNetwork: true}, []Path{PathCore}},
	} {
		if got := plan(c.routes); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if PathCore.Wire() != "core" || PathDirect.Wire() != "direct" || PathDefault.Wire() != "direct" {
		t.Fatal("wire")
	}
}

// The route of an attempt: through the core while it answers, with route core in every request; past the tunnel when
// the core fails, with route direct; the path that answered /v1/sync carries the rest of the attempt.
func TestTheRouteOfAnAttempt(t *testing.T) {
	e := newEnv(t)
	core, direct := &dialTo{addr: e.b.addr()}, &dialTo{addr: e.b.addr()}
	e.s.SetRoutes(func() Routes { return Routes{Core: core.dial, Direct: direct.dial} })
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	if r := e.attempt(t); r.path != "core" || r.outcome != OutcomeDelivered || core.count() == 0 || direct.count() != 0 {
		t.Fatal(r, core.count(), direct.count())
	}
	for _, req := range e.b.took() {
		if route := req.json(t)["route"]; route != "core" {
			t.Errorf("%s: route %v", req.path, route)
		}
	}

	e.b.reset()
	core.fail = true
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	if r := e.attempt(t); r.path != "direct" || r.outcome != OutcomeDelivered || direct.count() == 0 {
		t.Fatal(r, direct.count())
	}
	for _, req := range e.b.took() {
		if route := req.json(t)["route"]; route != "direct" {
			t.Errorf("%s: route %v", req.path, route)
		}
	}

	// Another VPN: nothing goes around it, the attempt fails on the core alone.
	e.b.reset()
	directBefore := direct.count()
	e.s.SetRoutes(func() Routes { return Routes{Core: core.dial, Direct: direct.dial, ForeignVPN: true} })
	e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	if r := e.attempt(t); r.outcome != OutcomeUnreachable || direct.count() != directBefore || e.b.paths() != "" {
		t.Fatal(r, direct.count())
	}
}

// Once another VPN comes up during an attempt on direct, no more packets go around it: the rest waits for the next one.
func TestAnAttemptKeepsItsRoute(t *testing.T) {
	e := newEnv(t)
	core, direct := &dialTo{addr: e.b.addr(), fail: true}, &dialTo{addr: e.b.addr()}
	foreign := false
	for i := 0; i < MaxPacketEvents; i++ {
		e.tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	}
	drainKicks(e.s)
	// Another VPN appears once the attempt is on direct: the first packet still goes, the second does not.
	e.s.SetRoutes(func() Routes {
		routes := Routes{Core: core.dial, Direct: direct.dial, ForeignVPN: foreign}
		if direct.count() > 0 {
			foreign = true
		}
		return routes
	})
	r := e.attempt(t)
	if r.path != "direct" || r.packets != 1 || r.next != retry {
		t.Fatal(r, e.b.paths())
	}
	if left := len(e.tm.Pending(1000, 1<<30)); r.events == 0 || left != MaxPacketEvents-r.events {
		t.Fatal(left, r)
	}
}
