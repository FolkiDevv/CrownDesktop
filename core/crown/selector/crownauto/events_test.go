package crownauto

import (
	"sync"
	"testing"
	"time"

	"github.com/sagernet/sing/common/json/badoption"
)

// recorder keeps the events a listener heard.
type recorder struct {
	access sync.Mutex
	list   []Event
}

func (r *recorder) hear(ev Event) {
	r.access.Lock()
	r.list = append(r.list, ev)
	r.access.Unlock()
}

func (r *recorder) events(kind EventKind) []Event {
	r.access.Lock()
	defer r.access.Unlock()
	var list []Event
	for _, ev := range r.list {
		if ev.Kind == kind {
			list = append(list, ev)
		}
	}
	return list
}

// «Авто» as the client builds it: the ordinary servers in its tier, the servers for whitelists unlisted, last.
func autoOptions() Options {
	return Options{
		Outbounds: []string{"o1", "o2", "w1"}, Strategy: "priority", Tiers: [][]string{{"o1", "o2"}},
		WatchInterval: badoption.Duration(100 * time.Millisecond),
	}
}

// The events go out in the order of the machine to every listener of the box, without a read of the status: the
// checks, the selection that moves with its tiers and the statistics of the server it left.
func TestEventsOfTheBox(t *testing.T) {
	b := newTestBox(t, "o1", "o2", "w1")
	auto := b.add("Авто", autoOptions())
	var heard recorder
	stop := Listen(b.ctx, heard.hear)
	defer stop()
	b.start()
	ready(t, auto)
	eventually(t, "the first check of the selection", func() bool {
		for _, ev := range heard.events(EventChecked) {
			if ev.Server == "o1" && ev.OK && ev.Selected && ev.Policy == "Авто" && ev.Tier == 0 {
				return true
			}
		}
		return false
	})
	b.servers["o1"].set(false, false)
	b.servers["o2"].set(false, false)
	eventually(t, "the selection moves to w1", func() bool { return len(heard.events(EventSelected)) > 0 })
	selected := heard.events(EventSelected)[0]
	if selected.Server != "w1" || selected.Tier != 1 || selected.FromTier != 0 || selected.Policy != "Авто" ||
		selected.Reason != "failover" || selected.FromFailures == 0 {
		t.Fatalf("selected %+v", selected)
	}
	for _, ev := range heard.events(EventChecked) {
		if ev.Server == "o1" && !ev.OK && ev.Error == "" {
			t.Fatalf("a failed check without its error: %+v", ev)
		}
	}
}

// The whitelist rules go on: the servers for whitelists go first in «Авто» itself, with no copy, and back last when the
// rules end; the ordinary servers that answer again while they wait say so with an event.
func TestPreferWhitelists(t *testing.T) {
	b := newTestBox(t, "o1", "o2", "w1")
	auto := b.add("Авто", autoOptions())
	// A failed server is checked again soon and recovers soon, and the best ordinary server is checked often, so its
	// answers come within the test.
	p := &auto.runner.params
	p.RetryPause, p.RetryPauseMax, p.RecoverInterval, p.Settle = 50*time.Millisecond, 100*time.Millisecond, 50*time.Millisecond, 200*time.Millisecond
	p.SpareInterval = 100 * time.Millisecond
	var heard recorder
	defer Listen(b.ctx, heard.hear)()
	b.start()
	ready(t, auto)
	if !auto.PreferWhitelists(true) {
		t.Fatal("«Авто» has servers for whitelists")
	}
	eventually(t, "w1 takes the selection", func() bool { return auto.Status().Selected == "w1" })
	if !b.logged("crown-auto-selector: tier 1 goes first") {
		t.Fatalf("no preference line in the log:\n%s", b.logs)
	}
	// The whitelists: the ordinary servers fail, then answer again.
	b.servers["o1"].set(false, false)
	b.servers["o2"].set(false, false)
	eventually(t, "the ordinary servers fail", func() bool { return stateOf(t, auto, "o1") == "dead" && stateOf(t, auto, "o2") == "dead" })
	if len(heard.events(EventTierAnswers)) != 0 {
		t.Fatalf("tier answers while they fail: %+v", heard.events(EventTierAnswers))
	}
	b.servers["o1"].set(true, true)
	eventually(t, "the ordinary tier answers again", func() bool {
		list := heard.events(EventTierAnswers)
		return len(list) == 1 && list[0].Tier == 0 && list[0].Policy == "Авто"
	})
	if auto.Status().Selected != "w1" {
		t.Fatalf("the selection left w1 for the answer alone: %s", auto.Status().Selected)
	}
	auto.PreferWhitelists(false)
	eventually(t, "back to an ordinary server", func() bool { return auto.Status().Selected == "o1" })
}

// A core that starts with the whitelist rules starts «Авто» with the servers for whitelists first; a selector without
// such servers takes no preference.
func TestPreferLastFromTheStart(t *testing.T) {
	b := newTestBox(t, "o1", "o2", "w1", "c1")
	options := autoOptions()
	options.PreferLast = true
	auto := b.add("Авто", options)
	country := b.add("country", Options{Outbounds: []string{"c1"}})
	b.start()
	ready(t, auto)
	if auto.Status().Selected != "w1" {
		t.Fatalf("selected %s", auto.Status().Selected)
	}
	if country.PreferWhitelists(true) {
		t.Fatal("a selector without servers for whitelists took the preference")
	}
}

// A listener that comes after the box started hears the state first: the selection, the ordinary servers that answer
// while the servers for whitelists go first, and nobody answering. The watcher and telemetry start listening only once
// the core is up, after the events that set that state.
func TestALateListenerHearsTheState(t *testing.T) {
	b := newTestBox(t, "o1", "o2", "w1")
	options := autoOptions()
	options.PreferLast = true
	auto := b.add("Авто", options)
	var early recorder
	defer Listen(b.ctx, early.hear)()
	b.start()
	ready(t, auto)
	eventually(t, "the ordinary servers answer", func() bool { return len(early.events(EventTierAnswers)) > 0 })

	var late recorder
	defer Listen(b.ctx, late.hear)()
	eventually(t, "the late listener hears the state", func() bool {
		selected, answers := late.events(EventSelected), late.events(EventTierAnswers)
		return len(selected) > 0 && selected[0].Server == "w1" && selected[0].Tier == 1 && selected[0].From == "" &&
			len(answers) > 0 && answers[0].Tier == 0
	})
	if n := len(early.events(EventTierAnswers)); n != 1 {
		t.Fatalf("the state went to the early listener too: %d TierAnswers", n)
	}

	for _, tag := range []string{"o1", "o2", "w1"} {
		b.servers[tag].set(false, false)
	}
	eventually(t, "nobody answers", func() bool { return len(early.events(EventNoAnswer)) > 0 })
	var last recorder
	defer Listen(b.ctx, last.hear)()
	eventually(t, "the last listener hears that nobody answers", func() bool { return len(last.events(EventNoAnswer)) == 1 })
}
