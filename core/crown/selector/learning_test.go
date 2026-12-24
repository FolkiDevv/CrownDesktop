package selector_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/selector"
	"ThroneCore/crown/selector/experience"
	"ThroneCore/crown/selector/sim"
)

// The tests of what «Авто» learns (ADR 0014) run one world twice, without the experience and the traits («old») and
// with them («new»), and compare what a user in it feels: the seconds with no answer and the latency.

// world is a set of servers, how each answers the checks and whether it carries the traffic at a moment, and the
// networks the device goes through.
type world struct {
	tags   []string
	tiers  [][]string // tags when empty
	traits map[string][]string
	check  map[string]sim.Behavior
	// stalls: the server answers its checks, and the traffic gets no answer.
	stalls func(server string, at time.Duration) bool
	// moves are the changes of the network after the first, "home".
	moves []move
	// latencies are the ones the machine starts with, memory what it knows already.
	latencies map[string]time.Duration
	memory    *experience.Memory
	also      func(s *sim.Sim)
	until     time.Duration
	step      time.Duration
	tolerance time.Duration // desktopTolerance when zero
}

// desktopTolerance is Params.Tolerance as the client sets it (kDefaultToleranceMs, autoselector.h).
const desktopTolerance = 300 * time.Millisecond

// move: the device is in place from at on. With asleep it slept since then, otherwise the network just changed.
type move struct {
	at     time.Duration
	place  string
	asleep time.Duration
}

type felt struct {
	lost    time.Duration // no answer
	latency time.Duration // of the servers while they answered, the mean
	journal *sim.Sim
	view    *experience.View
}

func (w world) run(t testing.TB, learns bool) felt {
	t.Helper()
	tiers := w.tiers
	if tiers == nil {
		tiers = [][]string{w.tags}
	}
	if w.tolerance == 0 {
		w.tolerance = desktopTolerance
	}
	cfg := selector.Config{Params: selector.Params{Tolerance: w.tolerance}, Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: tiers}}, Latencies: w.latencies}
	var view *experience.View
	if learns {
		servers := map[string]string{}
		for _, tag := range w.tags {
			servers[tag] = tag
		}
		if w.memory == nil {
			w.memory = experience.New()
		}
		view = w.memory.View(servers, nil)
		view.Enter("home")
		cfg.Experience, cfg.Traits = view, w.traits
	}
	s, err := sim.New(cfg, w.check)
	if err != nil {
		t.Fatal(err)
	}
	if w.also != nil {
		w.also(s)
	}
	for _, m := range w.moves {
		if m.asleep > 0 {
			s.At(m.asleep, selector.NetworkLost{})
		}
		s.Do(m.at, func() {
			if view != nil {
				view.Enter(m.place)
			}
		})
		if m.asleep > 0 {
			s.At(m.at, selector.Woke{})
		} else {
			s.At(m.at, selector.NetworkChanged{})
		}
	}
	if w.step == 0 {
		w.step = time.Second
	}
	var (
		out     felt
		sum     time.Duration
		good    int
		silent  = map[string]time.Duration{}
		stalled = map[string]time.Duration{}
	)
	asleep := func(at time.Duration) bool {
		return slices.ContainsFunc(w.moves, func(m move) bool { return m.asleep > 0 && at >= m.asleep && at < m.at })
	}
	// The user asks for something every step while the device is awake. A server that hangs or stalls gives no answer:
	// the driver reports the silence after five seconds of it, and again every five (crownauto's traffic).
	var ask func()
	at := time.Duration(0)
	ask = func() {
		if asleep(at) {
			clear(silent)
		} else {
			tag := s.M.Selected("auto")
			r := w.check[tag](at)
			if r.OK && (w.stalls == nil || !w.stalls(tag, at)) {
				delete(silent, tag)
				sum += r.Latency
				good++
				s.At(at, selector.ConnAnswered{Server: tag, Sent: s.Time(at), At: s.Time(at)})
			} else {
				out.lost += w.step
				since, waits := silent[tag]
				if !waits {
					silent[tag], since = at, at
				}
				if last, told := stalled[tag]; at-since >= 5*sec && (!told || at-last >= 5*sec) {
					stalled[tag] = at
					s.At(at, selector.ConnStalled{Server: tag, Since: s.Time(since)})
					delete(silent, tag) // the application gives up and asks again
				}
			}
		}
		if at += w.step; at < w.until {
			s.Do(at, ask)
		}
	}
	s.Do(0, ask)
	for hour := time.Hour; hour < w.until; hour += time.Hour { // Run counts its steps
		s.Run(hour)
	}
	s.Run(w.until)
	if good > 0 {
		out.latency = sum / time.Duration(good)
	}
	out.journal, out.view = s, view
	return out
}

func family(name string, i int) []string {
	return []string{"protocol " + name, "host " + fmt.Sprint(name, i)}
}

// blocked is a world where a provider blocks the protocols of some families at a moment, the fastest server's among them.
func blocked(r *rand.Rand) world {
	w := world{traits: map[string][]string{}, check: map[string]sim.Behavior{}, until: 3 * time.Minute, step: 250 * ms}
	families := 2 + r.IntN(4)
	kinds := map[string]int{}
	latency := map[string]time.Duration{}
	base := make([]int, families)
	for i := range base {
		base[i] = 40 + r.IntN(120) // servers of a kind are often alike in latency too
	}
	for i := range 10 + r.IntN(50) {
		kind := r.IntN(families)
		tag := fmt.Sprintf("s%d", i)
		w.tags = append(w.tags, tag)
		w.traits[tag] = family(fmt.Sprint(kind), i)
		kinds[tag] = kind
		latency[tag] = time.Duration(base[kind]+r.IntN(60)) * ms
	}
	fastest := slices.MinFunc(w.tags, func(a, b string) int { return int(latency[a] - latency[b]) })
	dead := map[int]bool{kinds[fastest]: true}
	for kind := range families {
		if len(dead) < families-1 && r.IntN(3) == 0 {
			dead[kind] = true
		}
	}
	if !slices.ContainsFunc(w.tags, func(tag string) bool { return !dead[kinds[tag]] }) {
		w.tags = append(w.tags, "last")
		w.traits["last"], kinds["last"], latency["last"] = family("last", 0), families, 150*ms
	}
	for _, tag := range w.tags {
		w.check[tag] = sim.Answers(latency[tag])
		if dead[kinds[tag]] {
			w.check[tag] = sim.Phases(w.check[tag], sim.Phase{From: 90 * sec, Then: sim.Hangs()})
		}
	}
	return w
}

func TestLearnsBlockedProtocol(t *testing.T) {
	t.Parallel()
	var old, new []time.Duration
	spared := 0
	for seed := range uint64(300) {
		w := blocked(rand.New(rand.NewPCG(seed, 7)))
		a, b := w.run(t, false), w.run(t, true)
		if b.lost > a.lost {
			t.Errorf("world %d: %v without an answer, %v without the traits", seed, b.lost, a.lost)
		}
		if a.lost == 0 {
			spared++ // the server in use is of another kind
			continue
		}
		old, new = append(old, a.lost), append(new, b.lost)
	}
	t.Logf("%d worlds hit, %d spared", len(old), spared)
	report(t, "blocked protocol", old, new)
	if mean(new) > mean(old)*4/5 {
		t.Error("the traits do not help")
	}
}

// crowded is a search through many tiers of slow servers, one of which survives at 91 s: the ranking goes through one kind
// that is refused at once, and others that hang.
func crowded(r *rand.Rand) world {
	w := world{traits: map[string][]string{}, check: map[string]sim.Behavior{}, tiers: make([][]string, 1+r.IntN(4)),
		until: 3 * time.Minute, step: 250 * ms}
	n := 40 + r.IntN(80)
	survivor := r.IntN(n)
	slow := time.Duration(r.IntN(1200)) * ms // the check of a slow server holds its slot for longer
	for i := range n {
		tag := fmt.Sprintf("s%d", i)
		w.tags = append(w.tags, tag)
		w.tiers[i%len(w.tiers)] = append(w.tiers[i%len(w.tiers)], tag)
		w.traits[tag] = family("same", i)
		w.check[tag] = sim.Answers(slow + time.Duration(40+i)*ms)
		dead := sim.Refuses()
		if i == survivor || r.IntN(3) == 0 {
			w.traits[tag], dead = family(fmt.Sprint(i), i), sim.Hangs()
		}
		if i != survivor {
			w.check[tag] = sim.Phases(w.check[tag], sim.Phase{From: 91 * sec, Then: dead})
		}
	}
	return w
}

// The extra checks of a search do not hold its waves up: not when they hang while the wave is refused at once, and not
// when there are more checks to make than slots for them (selector.Params.MaxInFlight). While the slots are enough the
// search is wave by wave never behind (experience/Estimate.lean), but a deeper wave may meet a server that hangs where the plain one was refused, and
// wait for it: now and then the answer comes up to two WaveGaps later.
func TestExtraChecksGiveWay(t *testing.T) {
	t.Parallel()
	var old, new []time.Duration
	worse := 0
	for seed := range uint64(120) {
		w := crowded(rand.New(rand.NewPCG(seed, 12)))
		a, b := w.run(t, false), w.run(t, true)
		old, new = append(old, a.lost), append(new, b.lost)
		if b.lost > a.lost {
			worse++
		}
		if b.lost > a.lost+2*selector.DefaultParams().WaveGap {
			t.Errorf("world %d: %v without an answer, %v without the traits", seed, b.lost, a.lost)
		}
	}
	report(t, "crowded", old, new)
	t.Logf("worse in %d of %d", worse, len(old))
	if mean(new) > mean(old)*9/10 || quantile(new, 0.95) > quantile(old, 0.95) || worse > len(old)/20 {
		t.Error("the extra checks slow the search")
	}
}

// Traits that say nothing true, or the wrong thing, make no search longer.
func TestWrongTraitsCostNothing(t *testing.T) {
	t.Parallel()
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 8))
		w := blocked(r)
		for _, tag := range w.tags { // shuffled
			w.traits[tag] = w.traits[w.tags[r.IntN(len(w.tags))]]
		}
		if a, b := w.run(t, false), w.run(t, true); b.lost > a.lost {
			t.Errorf("world %d: %v without an answer, %v without the traits", seed, b.lost, a.lost)
		}
	}
	// The three fastest are alike, and only the third one survives.
	for _, n := range []int{24, 100, 300} {
		w := world{traits: map[string][]string{}, check: map[string]sim.Behavior{}, until: 4 * time.Minute, step: 250 * ms}
		for i := range n {
			tag := fmt.Sprintf("s%d", i)
			w.tags = append(w.tags, tag)
			w.traits[tag] = family(fmt.Sprint(i), i)
			if i < 3 {
				w.traits[tag] = family("same", i)
			}
			w.check[tag] = sim.Answers(time.Duration(40+i) * ms)
			if i != 2 {
				w.check[tag] = sim.Phases(w.check[tag], sim.Phase{From: 91 * sec, Then: sim.Hangs()})
			}
		}
		if a, b := w.run(t, false), w.run(t, true); b.lost > a.lost {
			t.Errorf("%d servers: %v without an answer, %v without the traits", n, b.lost, a.lost)
		}
	}
}

// The traits add a few checks to a wave, however many events it lives through, and a background check that wants the same
// server does not make the wave wait for it: with hundreds of servers that hang, the search keeps its pace.
func TestExtraChecksAreFew(t *testing.T) {
	t.Parallel()
	for _, n := range []int{30, 120, 300, 480} {
		w := world{traits: map[string][]string{}, check: map[string]sim.Behavior{}, latencies: map[string]time.Duration{}, until: 150 * sec, step: 250 * ms}
		for i := range n {
			tag := fmt.Sprintf("s%d", i)
			w.tags = append(w.tags, tag)
			if i < n*2/3 { // the slow ones hang, and are unlike the fast ones, which refuse
				w.traits[tag], w.check[tag], w.latencies[tag] = []string{"udp"}, sim.Hangs(), time.Duration(550+i)*ms
			} else {
				w.traits[tag], w.check[tag], w.latencies[tag] = []string{"tcp"}, sim.Refuses(), time.Duration(40+i-n*2/3)*ms
			}
		}
		w.check[w.tags[n-1]] = sim.Answers(80 * ms)
		a, b := w.run(t, false), w.run(t, true)
		if b.lost > a.lost+sec {
			t.Errorf("%d servers: %v without an answer, %v without the experience", n, b.lost, a.lost)
		}
	}

	// An extra server that worked before is checked again when it refuses. Neither is that the wave's to wait for.
	for _, n := range []int{12, 60, 300} {
		var lost [2]time.Duration
		for i, learns := range []bool{false, true} {
			cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{names("s", n)}}}, Traits: map[string][]string{}}
			if learns {
				cfg.Experience = experience.New().View(nil, nil)
			}
			check, alive := map[string]sim.Behavior{}, ""
			for k, tag := range cfg.Policies[0].Tiers[0] {
				then := sim.Refuses()
				cfg.Traits[tag] = []string{"tcp"}
				switch {
				case k >= n*2/3:
					cfg.Traits[tag], then = []string{"udp"}, sim.Sequence(sim.Hangs(), sim.Reply{})
				case k == n*2/3-1:
					alive, then = tag, sim.Answers(80*ms)
				}
				check[tag] = sim.Phases(sim.Answers(time.Duration(40+k)*ms), sim.Phase{From: 91 * sec, Then: then})
			}
			s := newSim(t, cfg, check)
			s.At(91*sec, selector.DialFailed{Server: s.M.Selected("auto")})
			s.Run(200 * sec)
			at, _, _ := selectionAt(s, "auto", alive, 91*sec)
			lost[i] = at - 91*sec
		}
		if lost[1] > lost[0]+50*ms || lost[1] < 0 {
			t.Errorf("%d servers: %v to the one that works, %v without the traits", n, lost[1], lost[0])
		}
	}

	// The first wave waits for its checks from before the episode, while the others answer nothing at once.
	started := map[bool]int{}
	for _, learns := range []bool{false, true} {
		cfg := auto(names("s", 300), nil)
		cfg.Traits = map[string][]string{}
		check := map[string]sim.Behavior{}
		for i, tag := range cfg.Policies[0].Tiers[0] {
			cfg.Traits[tag], check[tag] = []string{"tcp"}, sim.Refuses()
			if i >= 1 && i < 8 {
				check[tag] = sim.Hangs()
			}
		}
		if learns {
			cfg.Experience = experience.New().View(nil, nil)
		}
		s := newSim(t, cfg, check)
		s.Run(500 * ms)
		for _, e := range s.Journal {
			if _, probe := e.Action.(selector.Probe); probe {
				started[learns]++
			}
		}
	}
	if started[true] > started[false]+2 {
		t.Errorf("%d checks before the first wave, %d without the traits", started[true], started[false])
	}
}

// At work the provider blocks the servers that are fastest at home; the device goes there and back every day. The servers
// that work everywhere are slower at home by about slower.
func commute(slower time.Duration) world {
	w := world{traits: map[string][]string{}, check: map[string]sim.Behavior{}, until: 5 * 24 * time.Hour}
	atWork := func(at time.Duration) bool { return at%(24*time.Hour) >= 20*time.Hour } // from 8 to 12
	for i := range 12 {
		tag := fmt.Sprintf("s%d", i)
		w.tags = append(w.tags, tag)
		w.traits[tag] = family(fmt.Sprint(i/4), i)
		home, work := sim.Answers(time.Duration(40+5*i)*ms), sim.Hangs()
		if i >= 8 {
			home, work = sim.Answers(slower+time.Duration(5*i)*ms), sim.Answers(time.Duration(60+5*i)*ms)
		}
		w.check[tag] = func(at time.Duration) sim.Reply {
			if atWork(at) {
				return work(at)
			}
			return home(at)
		}
	}
	for day := range 5 {
		d := time.Duration(day) * 24 * time.Hour
		w.moves = append(w.moves, move{at: d + 20*time.Hour, place: "work", asleep: d + 2*time.Hour},
			move{at: d + 24*time.Hour, place: "home"})
	}
	return w
}

func TestLearnsKnownNetwork(t *testing.T) {
	t.Parallel()
	// Without the experience a difference within the tolerance keeps the slow server at home, and a greater one brings
	// the failover back every morning.
	for _, slower := range []time.Duration{200 * ms, 400 * ms} {
		w := commute(slower)
		a, b := w.run(t, false), w.run(t, true)
		t.Logf("commute, 5 days, %v: old %v without an answer, %v; new %v, %v", slower, a.lost, a.latency.Round(ms), b.lost, b.latency.Round(ms))
		if b.lost > a.lost || b.latency > a.latency+5*ms || (b.lost*2 > a.lost && b.latency*3 > a.latency*2) {
			t.Errorf("%v: a known network is met as a new one", slower)
		}
		at, why, ok := selectionAt(b.journal, "auto", "s8", 44*time.Hour)
		if !ok || why != selector.ReasonKnown || at != 44*time.Hour {
			t.Errorf("%v: the second day at work starts with s8 at %v (%s, %v)", slower, at, why, ok)
		}
	}
}

// The server the memory gives is a guess: when the one it was taken instead of works here too and is faster, the
// selection goes back to it soon, though not by as much as the tolerance asks.
func TestGuessGivesWay(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		slow   time.Duration
		stalls bool
		want   string
	}{{330 * ms, false, "a"}, {90 * ms, false, "a"}, {80 * ms, false, "b"}, {330 * ms, true, "b"}} {
		slow, want := c.slow, c.want
		memory := experience.New()
		view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
		view.Enter("work")
		if c.stalls { // why b was taken: one stall costs nothing yet, but a is no better guess
			view.Stalled("a", sim.Start.Add(-2*time.Hour))
		}
		view.Picked("auto", "b", sim.Start.Add(-time.Hour)) // a did not work there then
		// c is a better backup than a, and not fast enough to take the traffic of either.
		w := world{tags: []string{"a", "b", "c"}, until: time.Hour, memory: memory, moves: []move{{at: time.Minute, place: "work"}},
			check: map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(slow), "c": sim.Answers(35 * ms)}}
		got := w.run(t, true)
		if _, why, ok := selectionAt(got.journal, "auto", "b", time.Minute); !ok || why != selector.ReasonKnown {
			t.Fatalf("b at %v is not taken from the memory", slow)
		}
		if selected := got.journal.M.Selected("auto"); selected != want || (want == "a" && got.latency > 80*ms) {
			t.Errorf("b at %v: an hour later on %s, %v on average", slow, selected, got.latency)
		}
	}
}

// Stalls of the server the memory gave make no slower one faster.
func TestGuessGivesWayToFasterOnly(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	view.Picked("auto", "b", sim.Start.Add(-time.Hour))
	view.Stalled("b", sim.Start.Add(-10*time.Minute))
	view.Stalled("b", sim.Start.Add(-5*time.Minute))
	cfg := selector.Config{Params: selector.Params{Tolerance: desktopTolerance}, Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}}}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(70 * ms), "b": sim.Answers(40 * ms)})
	s.Run(5 * time.Minute)
	if s.M.Selected("auto") != "b" {
		t.Errorf("%v", s.Selections("auto"))
	}
}

// A guess goes on where the memory gives the same server again: after a sleep, in the next network, or when the network
// comes back with a better name. The faster server it was taken instead of still gets its place back.
func TestGuessGoesOnWhereTheMemoryRepeatsIt(t *testing.T) {
	t.Parallel()
	for _, place := range []string{"work", "home"} {
		memory := experience.New()
		view := memory.View(map[string]string{"a": "a", "b": "b"}, nil)
		for _, known := range []string{"work", "home"} {
			view.Enter(known)
			view.Picked("auto", "b", sim.Start.Add(-time.Hour))
		}
		w := world{tags: []string{"a", "b"}, until: 30 * time.Minute, memory: memory,
			moves: []move{{at: time.Minute, place: "work"}, {at: time.Minute + 20*sec, place: place}},
			check: map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(240 * ms)}}
		if got := w.run(t, true); got.journal.M.Selected("auto") != "a" {
			t.Errorf("%s: %v", place, got.journal.Selections("auto"))
		}
	}
}

// The device comes to another network whose first name the memory does not know, and the final name confirms the guess of
// the network before: it goes on, whether something has answered here by then or not.
func TestGuessConfirmedByALateName(t *testing.T) {
	t.Parallel()
	for _, late := range []time.Duration{20 * ms, sec} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
		for _, place := range []string{"work", "home"} {
			view.Enter(place)
			view.Picked("auto", "b", sim.Start.Add(-time.Hour))
		}
		view.Enter("work")
		cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view,
			Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}}}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(200 * ms)})
		s.Do(20*sec, func() { view.Enter("half of home") })
		s.At(20*sec, selector.NetworkChanged{})
		named(s, view, 20*sec+late)
		s.Run(21 * sec)
		require(t, s, s.M.Selected("auto") == "b", "name after %v: on %s", late, s.M.Selected("auto"))
		s.Run(12 * time.Minute)
		require(t, s, s.M.Selected("auto") == "a", "name after %v: a never gets its place back", late)
	}
}

// In the next network, too, the server that made way for the guess gets its place back once it proves itself, whether the
// memory knows the network or not. One that froze there does not, and makes way again when only the final name tells of it.
func TestGuessGivesWayInAnUnknownNetwork(t *testing.T) {
	t.Parallel()
	const arrival = 20 * sec
	for name, c := range map[string]struct {
		named time.Duration // after the arrival, at home; a proves itself 4 s after it
		froze bool          // a, at home
		want  []string
	}{
		"never named":              {0, false, []string{"b", "a"}},
		"named after a returned":   {4001 * ms, false, []string{"b", "a"}},
		"a froze there":            {3 * sec, true, []string{"b"}},
		"a froze there, told late": {4001 * ms, true, []string{"b", "a", "b"}},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
		for _, place := range []string{"work", "home"} {
			view.Enter(place)
			view.Picked("auto", "b", sim.Start.Add(-time.Hour))
		}
		if c.froze {
			view.Stalled("a", sim.Start.Add(-time.Hour))
		}
		view.Enter("work")
		cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view,
			Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}}}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(200 * ms)})
		s.Do(arrival, func() { view.Enter("half of home") })
		s.At(arrival, selector.NetworkChanged{})
		for _, at := range []time.Duration{arrival + 2*sec, arrival + 4*sec} { // what was left on a
			s.At(at, selector.ConnAnswered{Server: "a", Sent: s.Time(at - 250*ms), At: s.Time(at - 100*ms)})
		}
		if c.named > 0 {
			named(s, view, arrival+c.named)
		}
		s.Run(arrival + 12*time.Minute)
		if got := selections(s, "auto"); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// Each server that made way has its own ten minutes, whatever guess follows, and one turn: a comes back 60 s after the
// next network came, or not at all.
func TestEachFormerServerHasItsTime(t *testing.T) {
	t.Parallel()
	for at, want := range map[time.Duration][]string{
		500 * sec: {"b", "c", "a"},
		570 * sec: {"b", "c"},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		for place, tag := range map[string]string{"home": "c", "work": "b"} {
			view.Enter(place)
			view.Picked("auto", tag, sim.Start.Add(-time.Hour))
		}
		view.Enter("work")
		cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view,
			Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}, Selected: "a"}}}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Phases(sim.Refuses(), sim.Phase{From: at, Then: sim.Answers(40 * ms)}),
			"b": sim.Answers(220 * ms), "c": sim.Answers(120 * ms)})
		s.Do(at, func() { view.Enter("home") })
		s.At(at, selector.NetworkChanged{})
		s.Run(at + 12*time.Minute)
		if got := selections(s, "auto"); !slices.Equal(got, want) {
			t.Errorf("home after %v: %v, want %v", at, got, want)
		}
	}
}

// In the next network another server is known. The one the device came with gets its place back there, or the one that had
// made way for it in the network before: the better of them, also when the first name of the network has brought a back
// meanwhile. One whose traffic froze there does not. Long after that, a is a server like any other.
func TestGuessInTheNextNetwork(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		at    time.Duration
		a, b  time.Duration // in the next network; c answers in 160 ms
		froze bool          // a, twice
		want  string
	}{
		{20 * sec, 300 * ms, 80 * ms, false, "b"},
		{20 * sec, 80 * ms, 300 * ms, false, "a"},
		{20 * sec, 40 * ms, 80 * ms, true, "b"},
		{15 * time.Minute, 80 * ms, 300 * ms, false, "c"},
	} {
		for first, late := range map[string]time.Duration{"home": 0, "half of home": sec, "half of home, a": sec} {
			view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
			for place, tag := range map[string]string{"work": "b", "home": "c", "half of home, a": "a"} {
				view.Enter(place)
				view.Picked("auto", tag, sim.Start.Add(-time.Hour))
			}
			view.Enter("work")
			cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view,
				Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}, Selected: "a"}}}
			next := func(d time.Duration) sim.Behavior { // the same for all at work
				return sim.Phases(sim.Answers(100*ms), sim.Phase{From: c.at, Then: sim.Answers(d)})
			}
			s := newSim(t, cfg, map[string]sim.Behavior{"a": next(c.a), "b": next(c.b), "c": next(160 * ms)})
			want := c.want
			if late > 0 {
				named(s, view, c.at+late)
				if first == "half of home, a" && c.at > 10*time.Minute {
					want = "a" // it has just made way again
				}
			}
			s.Do(c.at, func() { view.Enter(first) })
			s.At(c.at, selector.NetworkChanged{})
			s.Run(c.at + 2*sec)
			require(t, s, s.M.Selected("auto") == "c", "%v, %s: on %s in the next network", c, first, s.M.Selected("auto"))
			if c.froze {
				for i := range 3 {
					at := c.at + time.Duration(3+2*i)*sec
					s.At(at, selector.ConnStalled{Server: "a", Since: s.Time(at - 1500*ms)})
				}
			}
			s.Run(c.at + 12*time.Minute)
			require(t, s, s.M.Selected("auto") == want, "%v, %s: %v", c, first, s.Selections("auto"))
		}
	}
}

// Two servers made way for guesses. The better one of them that cannot take the selection back does not stand in the way of
// the other: neither when it is down, in the tier that goes first now, nor when it answers every other time. One that has not
// proven itself yet does not hide that the selection has, which then does not move to the server the name brings. The one
// that proves itself first gives way to the better one, and does not come back when that one gets slower.
func TestGuessGivesWayToAnyOfTwo(t *testing.T) {
	t.Parallel()
	slower := sim.Phases(sim.Answers(20*ms), sim.Phase{From: 3 * time.Minute, Then: sim.Answers(200 * ms)})
	for name, c := range map[string]struct {
		selected, half string // the one the device came with, and the one the first name brings; c is known at home
		tiers          [][]string
		a              sim.Behavior  // b answers in 80 ms, c in 260 ms
		prefer         bool          // the user puts the tier of a first
		proven         time.Duration // when the traffic proves b; the name comes after 3 s
		froze          string        // at home, so many times
		stalls         int
		want           []string
	}{
		"down":                                 {"a", "b", [][]string{{"b", "c"}, {"a"}}, sim.Refuses(), true, 0, "", 0, []string{"b", "c", "b"}},
		"flaps":                                {"b", "a", [][]string{{"b", "a", "c"}}, sim.Flaps(40 * ms), false, 0, "", 0, []string{"a", "c", "b"}},
		"flaps, and another is the best spare": {"a", "b", [][]string{{"a", "b", "c", "d"}}, sim.Flaps(40 * ms), false, 0, "", 0, []string{"b", "c", "b"}},
		"unproven":                             {"a", "b", [][]string{{"a", "b", "c"}}, sim.Answers(40 * ms), false, 2 * sec, "", 0, []string{"b"}},
		"in turn":                              {"a", "b", [][]string{{"a", "b", "c"}}, slower, false, 5 * sec, "", 0, []string{"b", "c", "b", "a"}},
		"in turn, and c froze at home":         {"a", "b", [][]string{{"a", "b", "c"}}, slower, false, 5 * sec, "c", 4, []string{"b", "c", "b", "a"}},
		"the first name's froze at home":       {"b", "a", [][]string{{"b", "a", "c"}}, sim.Answers(60 * ms), false, 2 * sec, "a", 1, []string{"a", "c", "b"}},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		for place, tag := range map[string]string{"home": "c", "half of home": c.half} {
			view.Enter(place)
			view.Picked("auto", tag, sim.Start.Add(-time.Hour))
		}
		view.Enter("home")
		for i := range c.stalls {
			view.Stalled(c.froze, sim.Start.Add(-time.Duration(i+1)*time.Hour))
		}
		view.Enter("half of home")
		cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view,
			Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: c.tiers, Selected: c.selected}}}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": c.a, "b": sim.Answers(80 * ms), "c": sim.Answers(260 * ms), "d": sim.Answers(10 * ms)})
		if c.prefer {
			s.At(1200*ms, selector.PreferTier{Policy: "auto", Tier: 1})
		}
		if c.proven > 0 {
			for _, at := range []time.Duration{c.proven - sec, c.proven} {
				s.At(at, selector.ConnAnswered{Server: "b", Sent: s.Time(at - 200*ms), At: s.Time(at - 50*ms)})
			}
		}
		named(s, view, 3*sec)
		s.Run(9 * time.Minute)
		if got := selections(s, "auto"); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// The server the memory gave fails: the guess is over. Against the one the checks choose then, the servers that made way
// need the whole tolerance again, also when it is one of them.
func TestAFailureEndsTheGuess(t *testing.T) {
	t.Parallel()
	const fails = 30 * sec
	for name, c := range map[string]struct {
		half string // what the first name brings; b is known at home
		c    time.Duration
		want []string
	}{
		"another":     {"", 200 * ms, []string{"b", "c"}},
		"one of them": {"c", 100 * ms, []string{"c", "b", "c"}},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		for place, tag := range map[string]string{"home": "b", "half of home": c.half} {
			view.Enter(place)
			view.Picked("auto", tag, sim.Start.Add(-time.Hour))
		}
		view.Enter("home")
		if c.half != "" {
			view.Enter("half of home")
		}
		cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view,
			Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}, Selected: "a"}}}
		s := newSim(t, cfg, map[string]sim.Behavior{"b": sim.Phases(sim.Answers(80*ms), sim.Phase{From: fails, Then: sim.Refuses()}),
			"a": sim.Phases(sim.Refuses(), sim.Phase{From: fails + sec, Then: sim.Answers(40 * ms)}), "c": sim.Answers(c.c)})
		if c.half != "" {
			named(s, view, 3*sec)
		}
		s.At(fails, selector.DialFailed{Server: "b", Started: s.Time(fails - ms)})
		s.Run(9 * time.Minute)
		if got := selections(s, "auto"); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// The names of one network bring one server after another, or a record that the final name does not have: what the checks
// chose before all of them still gets its place back.
func TestNamesInTurnKeepWhatTheChecksChose(t *testing.T) {
	t.Parallel()
	known := func(half, home string) func(*experience.View) {
		return func(v *experience.View) {
			for place, tag := range map[string]string{"half of home": half, "home": home} {
				v.Enter(place)
				v.Picked("auto", tag, sim.Start.Add(-time.Hour))
			}
		}
	}
	froze := func(place, tag string) func(*experience.View) {
		return func(v *experience.View) {
			v.Enter(place)
			for i := range 3 {
				v.Stalled(tag, sim.Start.Add(-time.Duration(i+1)*time.Hour))
			}
		}
	}
	for name, c := range map[string]struct {
		learned   []func(*experience.View)
		latencies map[string]time.Duration // measured just before the start
		want      string
	}{
		"two known servers":             {[]func(*experience.View){known("c", "b")}, nil, "a"},
		"and back":                      {[]func(*experience.View){known("c", "a")}, nil, "a"},
		"a record under the first name": {[]func(*experience.View){froze("half of home", "a")}, map[string]time.Duration{"a": 60 * ms, "b": 330 * ms, "c": 240 * ms}, "a"},
	} {
		for _, late := range []time.Duration{10 * ms, sec} {
			view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
			for _, learn := range c.learned {
				learn(view)
			}
			view.Enter("half of home")
			cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view, Latencies: c.latencies,
				Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}, Selected: "a"}}}
			s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(60 * ms), "b": sim.Answers(330 * ms), "c": sim.Answers(240 * ms)})
			named(s, view, late)
			require(t, s, s.M.Selected("auto") == "c", "%s: starts on %s", name, s.M.Selected("auto"))
			s.Run(12 * time.Minute)
			require(t, s, s.M.Selected("auto") == c.want, "%s, the name after %v: ends on %s, %v", name, late, s.M.Selected("auto"), s.Selections("auto"))
		}
	}
}

// The network was lost for a second, and a name with other records comes just after. What only the records speak for has to
// answer here again first: the backup hangs since the return, and its answers from before the loss prove nothing.
func TestRecordsNeedAnAnswerSinceTheReturn(t *testing.T) {
	t.Parallel()
	const back = 68 * sec
	for name, c := range map[string]struct {
		selected string
		place    string // where froze did, so many times
		froze    string
		times    int
		a, b     sim.Behavior
	}{
		"a record of the selection": {"b", "home", "b", 5, sim.Answers(80 * ms), sim.Answers(40 * ms)},
		"no record of the rival":    {"a", "half of home", "a", 1, sim.Phases(sim.Refuses(), sim.Phase{From: sec, Then: sim.Answers(90 * ms)}), sim.Answers(205 * ms)},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
		for _, place := range []string{"home", "half of home"} {
			view.Enter(place)
			if c.selected == "a" {
				view.Picked("auto", "b", sim.Start.Add(-time.Hour))
			}
			for i := range c.times {
				if place == c.place {
					view.Stalled(c.froze, sim.Start.Add(-time.Duration(i+1)*time.Hour))
				}
			}
		}
		cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view,
			Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: c.selected}}}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Phases(c.a, sim.Phase{From: back - sec, Then: sim.Hangs()}), "b": c.b})
		s.At(back-sec, selector.NetworkLost{})
		s.At(back, selector.NetworkBack{})
		named(s, view, back+sec)
		s.At(back+sec+ms, selector.Tick{}) // the records are read at the end of the step with the name
		s.Run(back)
		require(t, s, s.M.Selected("auto") == "b" && s.M.State("a") == selector.Working, "%s: not the moment the test is about", name)
		before := len(s.Selections("auto"))
		s.Run(back + 20*sec)
		require(t, s, len(s.Selections("auto")) == before, "%s: %v", name, s.Selections("auto"))
	}
}

// The network comes back with a name the memory does not know yet: it is one arrival, and what the name before brought is
// still a guess.
func TestReturnWithANameKeepsTheGuess(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("half of home")
	view.Picked("auto", "b", sim.Start.Add(-time.Hour))
	cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view,
		Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}}}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(200 * ms)})
	s.At(400*ms, selector.NetworkLost{})
	s.Do(500*ms, func() { view.Enter("home") })
	s.At(500*ms, selector.Returned{})
	s.Run(sec)
	require(t, s, s.M.Selected("auto") == "b" && s.M.State("a") == selector.Working, "not the moment the test is about")
	s.Run(12 * time.Minute)
	require(t, s, s.M.Selected("auto") == "a", "a never gets its place back")
}

// The name of a network that comes after the first answers in it still brings the server known there, but not one that
// failed here meanwhile, not one of a tier behind, and not long after the arrival.
func TestNameAfterTheAnswers(t *testing.T) {
	t.Parallel()
	const fast = 40 * ms
	for _, c := range []struct {
		name  string
		late  time.Duration // after the arrival, or after the network came back
		a     time.Duration // how fast a answers
		b     sim.Behavior
		tiers [][]string
		want  string
	}{
		{"soon", 2 * sec, fast, sim.Answers(80 * ms), [][]string{{"a", "b"}}, "b"},
		{"soon after a long loss", 2 * sec, fast, sim.Answers(80 * ms), [][]string{{"a", "b"}}, "b"},
		{"at the last moment", 10 * sec, fast, sim.Answers(80 * ms), [][]string{{"a", "b"}}, "b"},
		{"late", 11 * sec, fast, sim.Answers(80 * ms), [][]string{{"a", "b"}}, "a"},
		{"b failed here", 2 * sec, fast, sim.Refuses(), [][]string{{"a", "b"}}, "a"},
		{"b hung here, and the user checked again", 5 * sec, fast, sim.Hangs(), [][]string{{"a", "b"}}, "a"},
		{"the same, and nobody answered the check yet", 5 * sec, 1500 * ms, sim.Hangs(), [][]string{{"a", "b"}}, "a"},
		{"b works, and the user checked again", 5 * sec, fast, sim.Answers(80 * ms), [][]string{{"a", "b"}}, "b"},
		{"b is of a tier behind", 2 * sec, fast, sim.Answers(80 * ms), [][]string{{"a"}, {"b"}}, "a"},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
		view.Enter("home")
		view.Picked("auto", "b", sim.Start.Add(-time.Hour))
		view.Enter("half of home")
		cfg := selector.Config{Params: selector.Params{Tolerance: desktopTolerance}, Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: c.tiers, Selected: "a"}}, Experience: view}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(c.a), "b": c.b})
		arrival := time.Minute
		s.At(arrival, selector.NetworkChanged{})
		if c.name == "soon after a long loss" {
			s.At(arrival+20*sec, selector.NetworkLost{})
			arrival += 5 * time.Minute
			s.At(arrival, selector.NetworkBack{})
		}
		if c.late == 5*sec {
			s.At(arrival+4*sec, selector.Recheck{})
		}
		if c.want == "a" && c.late == 2*sec { // b is checked before the name comes
			s.At(arrival+sec, selector.DialFailed{Server: "b", Started: s.Time(arrival + sec/2)})
		}
		s.Do(arrival+c.late, func() { view.Enter("home") })
		s.At(arrival+c.late, selector.Placed{})
		s.Run(arrival + c.late)
		if got := s.M.Selected("auto"); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		if c.want != "b" {
			if list := s.Selections("auto"); len(list) > 0 { // not even for a moment
				t.Errorf("%s: %v", c.name, list)
			}
			continue
		}
		if at, why, ok := selectionAt(s, "auto", "b", arrival); !ok || why != selector.ReasonKnown || at != arrival+c.late {
			t.Errorf("%s: b at %v (%s)", c.name, at, why)
		}
		s.Run(20 * time.Minute)
		if s.M.Selected("auto") != "b" || len(s.Selections("auto")) != 1 {
			t.Errorf("%s: %v", c.name, s.Selections("auto"))
		}
	}
}

// lateName is a machine in a network whose name comes later: a is selected unless told, b is the server known there.
func lateName(t *testing.T, tiers [][]string, selected string, servers map[string]sim.Behavior) (*sim.Sim, *experience.View) {
	t.Helper()
	view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
	view.Enter("home")
	view.Picked("auto", "b", sim.Start.Add(-time.Hour))
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: tiers, Selected: selected}}, Experience: view}
	return newSim(t, cfg, servers), view
}

func named(s *sim.Sim, view *experience.View, at time.Duration) {
	s.Do(at, func() { view.Enter("home") })
	s.At(at, selector.Placed{})
}

// The traffic of a freezes for the second time just after the name has moved the selection to b, which answered here a
// while ago and is being checked now. What was left on a hangs: it closes once b answers, after a missed check too. When
// a takes the selection back, or the network was at fault, nothing closes for it.
func TestFrozenAgainRightAfterTheMove(t *testing.T) {
	t.Parallel()
	const arrival, frozen = 600 * ms, 11010 * ms
	quick := sim.Answers(80 * ms)
	for name, c := range map[string]struct {
		then   []sim.Phase // b, from its check that is in flight at the second freeze
		events map[time.Duration]selector.Event
		by     time.Duration // closed by then; 0: it stays
	}{
		"b answers":        {[]sim.Phase{{From: arrival + 9*sec, Then: sim.Answers(650 * ms)}}, nil, frozen + sec},
		"b misses a check": {[]sim.Phase{{From: arrival + 9*sec, Then: sim.Hangs()}, {From: frozen + 200*ms, Then: quick}}, nil, frozen + 10*sec},
		"b hangs":          {[]sim.Phase{{From: arrival + 9*sec, Then: sim.Hangs()}}, nil, 0},
		"the network was lost": {[]sim.Phase{{From: arrival + 9*sec, Then: sim.Answers(650 * ms)}, {From: frozen + 500*ms, Then: quick}},
			map[time.Duration]selector.Event{frozen + 100*ms: selector.NetworkLost{}, frozen + sec: selector.NetworkBack{}}, 0},
		"the user checks the servers again": {[]sim.Phase{{From: arrival + 9*sec, Then: sim.Answers(650 * ms)}, {From: frozen + 50*ms, Then: quick}},
			map[time.Duration]selector.Event{frozen + 100*ms: selector.Recheck{}}, frozen + sec},
		"another network": {[]sim.Phase{{From: arrival + 9*sec, Then: sim.Answers(650 * ms)}, {From: frozen + 50*ms, Then: quick}},
			map[time.Duration]selector.Event{frozen + 100*ms: selector.NetworkChanged{}}, 0},
	} {
		s, view := lateName(t, [][]string{{"a", "b"}}, "a", map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Phases(quick, c.then...)})
		s.At(arrival, selector.NetworkChanged{})
		named(s, view, arrival+9*sec)
		s.At(arrival+5400*ms, selector.ConnStalled{Server: "a", Since: s.Time(arrival + 250*ms)})
		s.Run(arrival + 5200*ms)
		conn := s.Open("auto")
		s.At(frozen, selector.ConnStalled{Server: "a", Since: s.Time(arrival + 5250*ms)})
		s.Run(frozen + 50*ms)
		require(t, s, conn.Server == "a" && s.M.Selected("auto") == "b" && !conn.Closed, "%s: not the moment the test is about", name)
		for at, ev := range c.events {
			s.At(at, ev)
		}
		s.Run(40 * sec)
		require(t, s, conn.Closed == (c.by > 0) && conn.ClosedAt <= c.by, "%s: closed %v at %v", name, conn.Closed, conn.ClosedAt)
	}
}

// The device comes back to a network it knows, and an application opened a connection a moment before the core heard of it:
// on w, the server of the network before. Where w is blocked, no search follows, and nothing but the checks proves its
// failure: the connection closes as soon as without the memory, under traffic and with w at the end of a long list too.
// Where w works, the connection stays, also when the whole path stalls for a while.
func TestConnectionLeftInAKnownNetwork(t *testing.T) {
	t.Parallel()
	const work, home = 2 * time.Minute, 5 * time.Minute
	left := func(others int, blocked, learns bool) (*sim.Sim, *sim.Conn) {
		w := world{tags: append(names("h", others), "w"), check: map[string]sim.Behavior{}, until: home + 2*time.Minute,
			moves: []move{{at: work, place: "work"}, {at: home, place: "home"}}}
		for i, tag := range w.tags {
			w.check[tag] = func(at time.Duration) sim.Reply {
				atHome := at < work || at >= home
				stalled := !blocked && at >= home+20*sec && at < home+29*sec
				switch {
				case stalled, tag == "w" && atHome && blocked, tag != "w" && !atHome:
					return sim.Reply{Hang: true}
				case tag == "w":
					return sim.Reply{OK: true, Latency: 600 * ms}
				}
				return sim.Reply{OK: true, Latency: time.Duration(60+5*i) * ms}
			}
		}
		var conn *sim.Conn
		w.also = func(s *sim.Sim) {
			s.Do(home-800*ms, func() { conn = s.Open("auto") })
			silent := home - 800*ms
			if !blocked {
				silent = home + 20*sec
			}
			s.At(silent+5*sec, selector.ConnStalled{Server: "w", Since: s.Time(silent)})
		}
		s := w.run(t, learns).journal
		require(t, s, conn.Server == "w", "the connection opened on %s", conn.Server)
		return s, conn
	}
	for _, others := range []int{3, 40} {
		_, before := left(others, true, false)
		s, conn := left(others, true, true)
		require(t, s, s.M.Selected("auto") == "h1", "%d others: on %s", others, s.M.Selected("auto"))
		require(t, s, before.Closed && conn.Closed && conn.ClosedAt <= before.ClosedAt,
			"%d others: closed %v at %v, without the memory %v at %v", others, conn.Closed, conn.ClosedAt, before.Closed, before.ClosedAt)
		s, conn = left(others, false, true)
		require(t, s, !conn.Closed, "%d others: closed at %v on a server that works", others, conn.ClosedAt)
	}
}

// The silence on w is reported while a check of it runs already. An answer to a check sent later proves nothing about that
// one, so none is sent, whatever the traffic of the selected server does meanwhile.
func TestNoProofIsSoughtForACheckInFlight(t *testing.T) {
	t.Parallel()
	const home = 2 * time.Minute
	tags := append(names("h", 8), "w")
	servers, check := map[string]string{}, map[string]sim.Behavior{}
	for _, tag := range tags {
		servers[tag] = tag
		// The first retry of w starts 8.5 s after the arrival. From then on no check answers.
		check[tag] = sim.Phases(sim.Answers(80*ms), sim.Phase{From: home + 8*sec, Then: sim.Hangs()})
	}
	check["w"] = sim.Phases(sim.Answers(80*ms), sim.Phase{From: home, Then: sim.Hangs()})
	view := experience.New().View(servers, nil)
	view.Enter("home")
	view.Picked("auto", "h1", sim.Start)
	view.Enter("work")
	s := newSim(t, selector.Config{Experience: view, Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{tags}, Selected: "w"}}}, check)
	s.Do(home, func() { view.Enter("home") })
	s.At(home, selector.NetworkChanged{})
	for at := home + sec; at < home+12*sec; at += 250 * ms {
		s.At(at, selector.ConnAnswered{Server: "h1", Sent: s.Time(at - 50*ms), At: s.Time(at)})
	}
	s.At(home+8600*ms, selector.ConnStalled{Server: "w", Since: s.Time(home + 3400*ms)})
	s.Run(home + 11900*ms)
	checks := probesOf(s, "w")
	require(t, s, s.M.Selected("auto") == "h1" && checks[len(checks)-1] == home+8500*ms, "on %s, w checked at %v", s.M.Selected("auto"), checks)
	require(t, s, s.Probes(home+8501*ms, home+11900*ms) == 0, "%d checks while the one of w runs", s.Probes(home+8501*ms, home+11900*ms))
}

// The network changes, or gets its name, between the start and the first checks: it is one arrival. Taken for two, it
// starts with one server and moves on to another at once.
func TestNetworkChangesBeforeTheFirstCheck(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		ev        selector.Event
		froze     string // twice in the network it comes to, where known is
		latencies map[string]time.Duration
		known     string
		stays     bool // on a: it was measured just before the start
	}{
		{selector.NetworkChanged{}, "a", map[string]time.Duration{"a": 40 * ms, "b": 80 * ms, "c": 90 * ms}, "c", false},
		{selector.Woke{}, "a", map[string]time.Duration{"a": 40 * ms, "b": 80 * ms, "c": 90 * ms}, "c", false},
		{selector.Placed{}, "b", map[string]time.Duration{"b": 80 * ms, "c": 100 * ms}, "b", false},
		{selector.Placed{}, "b", map[string]time.Duration{"a": 40 * ms, "b": 80 * ms, "c": 100 * ms}, "c", true},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		view.Enter("work")
		view.Picked("auto", c.known, sim.Start.Add(-time.Hour))
		for i := range 2 {
			view.Stalled(c.froze, sim.Start.Add(time.Duration(i-5)*time.Minute))
		}
		m, err := selector.New(selector.Config{Experience: view, Latencies: c.latencies,
			Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}, Selected: "a"}}})
		if err != nil {
			t.Fatal(err)
		}
		var moves, want []selector.Action
		if !c.stays {
			want = append(want, selector.Select{Policy: "auto", Server: c.known, From: "a", Reason: selector.ReasonKnown})
		}
		for _, a := range m.Handle(sim.Start, c.ev) {
			if s, ok := a.(selector.Select); ok {
				moves = append(moves, s)
			}
		}
		if !slices.Equal(moves, want) {
			t.Errorf("%T: %v, want %v", c.ev, moves, want)
		}
	}
}

// A better name of the network comes before anything answered in it, at once or a moment later, and the same server is
// known under both: it is still a guess, and the faster one it was taken instead of gets its place back.
func TestNameBeforeAnAnswerKeepsTheGuess(t *testing.T) {
	t.Parallel()
	for _, at := range []time.Duration{0, 20 * ms} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
		for _, place := range []string{"home", "half of home"} {
			view.Enter(place)
			view.Picked("auto", "b", sim.Start.Add(-time.Hour))
		}
		cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view,
			Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}}}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(200 * ms)})
		named(s, view, at)
		s.Run(at + 10*ms)
		require(t, s, s.M.Selected("auto") == "b", "name at %v: starts on %s", at, s.M.Selected("auto"))
		s.Run(12 * time.Minute)
		require(t, s, s.M.Selected("auto") == "a", "name at %v: a never gets its place back", at)
	}
}

// The server known here failed after the arrival and has just answered once again, and the user may have checked the
// servers again since: the name does not bring it before it has recovered, and it hangs again.
func TestNameAfterOneAnswerOfAFailedServer(t *testing.T) {
	t.Parallel()
	const arrival = time.Minute
	for _, recheck := range []bool{false, true} {
		for _, tiers := range [][][]string{{{"a", "b"}}, {{"b"}, {"a"}}} {
			s, view := lateName(t, tiers, "a", map[string]sim.Behavior{
				"a": sim.Answers(40 * ms),
				"b": sim.Phases(sim.Refuses(), sim.Phase{From: arrival + 4*sec, Then: sim.Answers(80 * ms)}, sim.Phase{From: arrival + 5400*ms, Then: sim.Hangs()}),
			})
			s.At(arrival, selector.NetworkChanged{})
			s.Run(arrival + 5300*ms)
			if st := s.M.State("b"); st != selector.Recovering {
				t.Fatalf("%v: b is %v before the name", tiers, st)
			}
			if recheck {
				s.At(arrival+5500*ms, selector.Recheck{})
			}
			named(s, view, arrival+6*sec)
			s.Run(arrival + 40*sec)
			if list := s.Selections("auto"); len(list) > 0 {
				t.Errorf("%v, recheck %v: %v", tiers, recheck, list)
			}
		}
	}
}

// The traffic through a freezes, and the name comes around the search for a server instead of it: the search closes the
// frozen connections as it does without the name, and b, which takes the selection in the end, is not blamed for a.
func TestNameDuringASearchForStalls(t *testing.T) {
	t.Parallel()
	const arrival = time.Minute
	for _, c := range []time.Duration{0, 170 * ms, 900 * ms} { // how fast a third server answers; 0: there is none
		for _, b := range []time.Duration{200 * ms, 1250 * ms} {
			run := func(name time.Duration) (closed time.Duration, moves []selector.Select, blamed bool) {
				tiers, servers := [][]string{{"a", "b"}}, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(b)}
				if c > 0 {
					tiers, servers["c"] = [][]string{{"a", "c", "b"}}, sim.Answers(c)
				}
				s, view := lateName(t, tiers, "a", servers)
				s.At(arrival, selector.NetworkChanged{})
				s.Run(arrival + 100*ms)
				conn := s.Open("auto")
				for i := range 3 {
					at := arrival + time.Duration(2+2*i)*sec
					s.At(at, selector.ConnStalled{Server: "a", Since: s.Time(at - 1500*ms)})
				}
				if name > 0 {
					named(s, view, name)
				}
				s.Run(arrival + 40*sec)
				return conn.ClosedAt, s.Selections("auto"), view.Stalls("b", s.Time(arrival+40*sec))
			}
			closed, moves, _ := run(0)
			for _, name := range []time.Duration{6050 * ms, 6150 * ms, 6500 * ms} {
				closed2, moves2, blamed := run(arrival + name)
				if closed == 0 || closed2 != closed || moves2[0] != moves[0] || blamed || (b == 200*ms && moves2[len(moves2)-1].Server != "b") {
					t.Errorf("c %v, b %v, the name at %v: closed at %v, b blamed %v: %v\nwithout it %v: %v", c, b, name, closed2, blamed, moves2, closed, moves)
				}
			}
		}
	}
}

// The preferred server failed, a took over, and the name comes while the other preferred server h is still checked: h
// takes the selection as soon as it answers, as it does without the name, and b known here does not come before it.
func TestNameDuringASearchForThePreferred(t *testing.T) {
	t.Parallel()
	const arrival, fails = time.Minute, time.Minute + sec
	var without []selector.Select
	for _, late := range []bool{false, true} {
		s, view := lateName(t, [][]string{{"c", "h"}, {"a", "b"}}, "c", map[string]sim.Behavior{
			"c": sim.Phases(sim.Answers(40*ms), sim.Phase{From: fails, Then: sim.Refuses()}),
			"h": sim.Phases(sim.Answers(60*ms), sim.Phase{From: fails, Then: sim.Answers(900 * ms)}),
			"a": sim.Answers(40 * ms), "b": sim.Answers(80 * ms),
		})
		s.At(arrival, selector.NetworkChanged{})
		s.At(fails, selector.DialFailed{Server: "c", Started: s.Time(fails - 50*ms)})
		if late {
			named(s, view, fails+500*ms)
		}
		s.Run(fails + 20*sec)
		if at, why, ok := selectionAt(s, "auto", "h", arrival); !ok || at > fails+sec || why != selector.ReasonUp {
			t.Errorf("late %v: h at %v (%s): %v", late, at, why, s.Selections("auto"))
		}
		if !late {
			without = s.Selections("auto")
		} else if list := s.Selections("auto"); !slices.Equal(list, without) {
			t.Errorf("%v, without the name %v", list, without)
		}
	}
}

// The selection c fails, and the name comes while a server is searched instead of it: the preferred h takes the selection,
// and the connections through c close, no later than without the name.
func TestNameLeavesASearchAlone(t *testing.T) {
	t.Parallel()
	const arrival, fails = time.Minute, time.Minute + 900*ms
	hang := sim.Phases(sim.Answers(100*ms), sim.Phase{From: fails, Then: sim.Hangs()})
	firstTier := []string{"d", "e", "f", "g", "i", "h"}
	for _, c := range []struct {
		name  string
		tiers [][]string
		b, h  sim.Behavior
	}{
		{"h is slower than b", [][]string{{"h"}, {"c", "b"}}, sim.Answers(220 * ms), sim.Answers(700 * ms)},
		{"the first check of h is on its way", [][]string{{"h"}, {"c", "b"}}, sim.Answers(1050 * ms), sim.Answers(1200 * ms)},
		{"b is slower still", [][]string{{"h"}, {"c", "b"}}, sim.Answers(3300 * ms), sim.Answers(1200 * ms)},
		{"h misses once", [][]string{{"h"}, {"c", "b"}}, sim.Answers(350 * ms),
			sim.Phases(sim.Answers(150*ms), sim.Phase{From: fails, Then: sim.Refuses()}, sim.Phase{From: fails + ms, Then: sim.Answers(150 * ms)})},
		{"h is not in the first wave", [][]string{firstTier, {"c", "b"}}, sim.Answers(1250 * ms), sim.Answers(180 * ms)},
	} {
		for _, down := range []sim.Behavior{sim.Refuses(), sim.Hangs()} {
			search := func(name time.Duration) (h, closed time.Duration, moves []selector.Select) {
				servers := map[string]sim.Behavior{"b": c.b, "h": c.h, "c": sim.Phases(sim.Answers(40*ms), sim.Phase{From: fails, Then: down})}
				for _, tag := range firstTier {
					if servers[tag] == nil {
						servers[tag] = hang
					}
				}
				s, view := lateName(t, c.tiers, "c", servers)
				s.At(arrival, selector.NetworkChanged{})
				s.Run(arrival + 500*ms)
				conn := s.Open("auto")
				s.At(fails, selector.DialFailed{Server: "c", Started: s.Time(fails - 50*ms)})
				if name > 0 {
					named(s, view, name)
				}
				s.Run(fails + 80*sec)
				h, _, _ = selectionAt(s, "auto", "h", arrival)
				return h, conn.ClosedAt, s.Selections("auto")
			}
			h, closed, moves := search(0)
			for after := 50 * ms; after < 3*sec; after += 150 * ms {
				if h2, closed2, moves2 := search(fails + after); h2 == 0 || h2 > h || closed2 == 0 || closed2 > closed {
					t.Errorf("%s, the name %v after the failure: h at %v, c closed at %v: %v\nwithout it %v, %v: %v", c.name, after, h2, closed2, moves2, h, closed, moves)
				}
			}
		}
	}
}

// After the search the server known here takes the selection, once it has answered since the failure. When it failed
// together with c, it does not.
func TestNameAfterASearch(t *testing.T) {
	t.Parallel()
	const arrival, fails = time.Minute, time.Minute + 900*ms
	for _, alive := range []bool{true, false} {
		b := sim.Answers(220 * ms)
		if !alive {
			b = sim.Phases(b, sim.Phase{From: fails, Then: sim.Hangs()})
		}
		s, view := lateName(t, [][]string{{"c", "a", "d", "e", "b"}}, "c", map[string]sim.Behavior{
			"c": sim.Phases(sim.Answers(40*ms), sim.Phase{From: fails, Then: sim.Refuses()}),
			"a": sim.Answers(120 * ms), "d": sim.Answers(140 * ms), "e": sim.Answers(160 * ms), "b": b,
		})
		s.At(arrival, selector.NetworkChanged{})
		s.At(fails, selector.DialFailed{Server: "c", Started: s.Time(fails - 50*ms)})
		named(s, view, fails+100*ms)
		s.Run(fails + 20*sec)
		if at, why, ok := selectionAt(s, "auto", "b", arrival); ok != alive || alive && (at > fails+sec || why != selector.ReasonKnown) {
			t.Errorf("b alive %v: %v", alive, s.Selections("auto"))
		}
	}
}

// The selection fails together with the faster a, whose good checks are all from before: the name brings b, and a does not
// take the selection for what it was.
func TestNameDoesNotTrustOldAnswers(t *testing.T) {
	t.Parallel()
	const arrival, fails = time.Minute, time.Minute + 4*sec
	s, view := lateName(t, [][]string{{"c", "a", "b"}}, "c", map[string]sim.Behavior{
		"c": sim.Phases(sim.Answers(60*ms), sim.Phase{From: fails, Then: sim.Hangs()}),
		"a": sim.Phases(sim.Answers(40*ms), sim.Phase{From: fails, Then: sim.Hangs()}),
		"b": sim.Answers(500 * ms),
	})
	s.At(arrival, selector.NetworkChanged{})
	for i := range 3 { // the traffic of another policy goes through a
		at := arrival + time.Duration(1+i)*sec
		s.At(at, selector.ConnAnswered{Server: "a", Sent: s.Time(at - 40*ms), At: s.Time(at)})
	}
	s.At(fails, selector.DialFailed{Server: "c", Started: s.Time(fails - 50*ms)})
	named(s, view, fails+100*ms)
	s.Run(fails + 20*sec)
	if _, _, ok := selectionAt(s, "auto", "a", fails); ok || s.M.Selected("auto") != "b" {
		t.Errorf("%v", s.Selections("auto"))
	}
}

// The start: a has frozen here before and its check just failed, b did not answer before the start. The name that comes
// then does not bring b instead of a.
func TestLateNameSkipsWhatFailedBeforeTheStart(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	for i := range 3 {
		view.Stalled("a", sim.Start.Add(-time.Duration(1+i)*time.Hour))
	}
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}},
		Latencies: map[string]time.Duration{"a": 40 * ms}, Failed: []string{"b"}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(1200 * ms), "b": sim.Hangs()})
	s.At(1300*ms, selector.DialFailed{Server: "a", Started: s.Time(1250 * ms)})
	s.Run(1400 * ms)
	if st := s.M.State("a"); st != selector.Doubtful {
		t.Fatalf("a is %v before the name", st)
	}
	named(s, view, 1500*ms)
	s.Run(20 * sec)
	if list := s.Selections("auto"); len(list) > 0 {
		t.Errorf("%v", list)
	}
}

// The server known here is the selection, its traffic froze and moved to a: the name does not bring it back, not even
// after the user checked the servers again.
func TestNameAfterItsServerFroze(t *testing.T) {
	t.Parallel()
	const arrival = time.Minute
	for _, recheck := range []bool{false, true} {
		s, view := lateName(t, [][]string{{"a", "b"}}, "b", map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(80 * ms)})
		s.At(arrival, selector.NetworkChanged{})
		for i := range 3 {
			at := arrival + time.Duration(2+2*i)*sec
			s.At(at, selector.ConnStalled{Server: "b", Since: s.Time(at - 1500*ms)})
		}
		if recheck {
			s.At(arrival+6500*ms, selector.Recheck{})
		}
		named(s, view, arrival+7*sec)
		s.Run(arrival + 30*sec)
		if list := s.Selections("auto"); len(list) != 1 || list[0].Server != "a" || list[0].Reason != selector.ReasonStalls {
			t.Errorf("recheck %v: %v", recheck, list)
		}
	}
}

// Every server refused before the address came that names the network: the name starts the search again at once.
func TestNameAfterEverythingFailed(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	view.Picked("auto", "b", sim.Start.Add(-time.Hour))
	view.Enter("half of home")
	const arrival, named = time.Minute, time.Minute + 3*sec
	back := func(l time.Duration) sim.Behavior {
		return sim.Phases(sim.Answers(l), sim.Phase{From: arrival, Then: sim.Refuses()}, sim.Phase{From: named, Then: sim.Answers(l)})
	}
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": back(40 * ms), "b": back(80 * ms)})
	s.At(arrival, selector.NetworkChanged{})
	s.Do(named, func() { view.Enter("home") })
	s.At(named, selector.Placed{})
	s.Run(named + sec)
	if at, why, ok := selectionAt(s, "auto", "b", arrival); !ok || at != named || why != selector.ReasonKnown || stateNow(s, "auto").State != selector.Running {
		t.Errorf("%v", s.Selections("auto"))
	}
}

// The same at the start of the connection: the selection it starts with has frozen here, which only the name tells.
func TestNameAfterTheFirstAnswers(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	for i := range 3 {
		view.Stalled("a", sim.Start.Add(-time.Duration(1+i)*time.Hour))
	}
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}},
		Latencies: map[string]time.Duration{"a": 40 * ms, "b": 80 * ms}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(80 * ms)})
	s.Do(2*sec, func() { view.Enter("home") })
	s.At(2*sec, selector.Placed{})
	s.Run(3 * sec)
	if at, why, ok := selectionAt(s, "auto", "b", 0); !ok || at != 2*sec || why != selector.ReasonSteadier {
		t.Errorf("%v", s.Selections("auto"))
	}
}

// The start without a latency from before: the name that comes after the selection answered brings the server known here,
// as it does when it comes first. The answer is no reason to stay, as after a change of network (TestNameAfterTheAnswers).
func TestLateNameAtAColdStart(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		start  map[string]time.Duration
		failed []string
		lost   bool // the network goes and comes back with the name
		want   string
	}{
		{"nothing measured", nil, nil, false, "b"},
		{"the selection failed before the start and answers now", nil, []string{"a"}, false, "b"},
		{"the selection measured", map[string]time.Duration{"a": 40 * ms}, nil, false, "a"},
		{"the selection measured before the network came back", map[string]time.Duration{"a": 40 * ms}, nil, true, "b"},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		view.Enter("home")
		view.Picked("auto", "b", sim.Start.Add(-time.Hour))
		view.Enter("half of home")
		cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"c", "a", "b"}}, Selected: "a"}},
			Latencies: c.start, Failed: c.failed, Experience: view}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(80 * ms), "c": sim.Answers(60 * ms)})
		at := 2 * sec
		if c.lost {
			s.At(time.Minute, selector.NetworkLost{})
			s.At(time.Minute+sec, selector.NetworkBack{})
			at = time.Minute + 3*sec
		}
		named(s, view, at)
		s.Run(at + 5*sec)
		if got := s.M.Selected("auto"); got != c.want {
			t.Errorf("%s: %s, want %s: %v", c.name, got, c.want, s.Selections("auto"))
		}
	}
}

// The network went and came back with the name that tells it, and the user, or the client by itself, had the servers
// checked again meanwhile. The return is an arrival all the same.
func TestNameAfterACheckWithoutANetwork(t *testing.T) {
	t.Parallel()
	const lost, back = time.Minute, 2 * time.Minute
	answers := func(d time.Duration) sim.Behavior {
		return sim.Phases(sim.Answers(d), sim.Phase{From: lost, Then: sim.Refuses()}, sim.Phase{From: back, Then: sim.Answers(d)})
	}
	for _, late := range []time.Duration{0, 500 * ms, 3 * sec} {
		s, view := lateName(t, [][]string{{"a", "b"}}, "a", map[string]sim.Behavior{"a": answers(40 * ms), "b": answers(60 * ms)})
		s.At(lost, selector.NetworkLost{})
		s.At(lost+22*sec, selector.Recheck{})
		s.At(back, selector.NetworkBack{})
		named(s, view, back+late)
		s.Run(back + late + sec)
		if at, why, ok := selectionAt(s, "auto", "b", back); !ok || at != back+late || why != selector.ReasonKnown {
			t.Errorf("late %v: %v", late, s.Selections("auto"))
		}
	}
}

// The server known here takes the selection from the one the search has found, not from the failed one: when that one is
// faster, it gets its place back, after its usual proof or at once when it has proven it already.
func TestNameAfterASearchGivesWay(t *testing.T) {
	t.Parallel()
	const back = 2 * time.Minute
	for _, c := range []struct {
		b     time.Duration
		proof bool // a has worked here for long
		moves []string
	}{{200 * ms, false, []string{"a", "b", "a"}}, {550 * ms, true, []string{"a"}}} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		view.Enter("home")
		view.Picked("auto", "b", sim.Start.Add(-time.Hour))
		view.Enter("half of home")
		cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"c", "a", "b"}}, Selected: "c"}},
			Params: selector.Params{Tolerance: desktopTolerance}, Experience: view}
		s := newSim(t, cfg, map[string]sim.Behavior{
			"c": sim.Phases(sim.Answers(60*ms), sim.Phase{From: back + sec, Then: sim.Hangs()}), "a": sim.Answers(50 * ms), "b": sim.Answers(c.b)})
		if c.proof {
			s.At(back-sec, selector.NetworkLost{})
			s.At(back, selector.NetworkBack{})
		} else {
			s.At(back, selector.NetworkChanged{})
		}
		s.At(back+sec, selector.DialFailed{Server: "c", Started: s.Time(back + 950*ms)})
		named(s, view, back+1500*ms)
		s.Run(back + 5*time.Minute)
		var moves []string
		for _, move := range s.Selections("auto") {
			moves = append(moves, move.Server)
		}
		if !slices.Equal(moves, c.moves) {
			t.Errorf("b %v: %v", c.b, s.Selections("auto"))
		}
	}
}

// The network came back and the selection has long proven faster here than the server the name tells of: it stays, instead
// of going there and back at once. One that keeps freezing here has proven nothing.
func TestNameOfASlowerServer(t *testing.T) {
	t.Parallel()
	for _, stalls := range []int{0, 1, 3} { // one is forgiven
		s, view := lateName(t, [][]string{{"a", "b"}}, "a", map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(300 * ms)})
		s.At(2*time.Minute, selector.NetworkLost{})
		s.At(2*time.Minute+sec, selector.NetworkBack{})
		s.Do(0, func() {
			view.Enter("home")
			for i := range stalls {
				view.Stalled("a", sim.Start.Add(-time.Duration(1+i)*time.Hour))
			}
			view.Enter("half of home")
		})
		named(s, view, 2*time.Minute+4*sec)
		s.Run(2*time.Minute + 30*sec)
		if moves := s.Selections("auto"); len(moves) != stalls/3 || stalls == 3 && moves[0].Server != "b" {
			t.Errorf("%d stalls: %v", stalls, moves)
		}
	}
}

// The network goes for a moment while the server the name brought is still checked, and comes back with the same name: there
// is no other word on it, and the server takes the selection.
func TestNameBeforeAShortLoss(t *testing.T) {
	t.Parallel()
	s, view := lateName(t, [][]string{{"a", "b"}}, "a", map[string]sim.Behavior{"a": sim.Answers(80 * ms), "b": sim.Answers(1200 * ms)})
	s.At(time.Minute, selector.NetworkChanged{})
	named(s, view, time.Minute+sec)
	s.At(time.Minute+1100*ms, selector.NetworkLost{})
	s.At(time.Minute+2*sec, selector.NetworkBack{})
	s.Run(time.Minute + 20*sec)
	if at, why, ok := selectionAt(s, "auto", "b", 0); !ok || at > time.Minute+4*sec || why != selector.ReasonKnown {
		t.Errorf("%v", s.Selections("auto"))
	}
	if got := view.Pick("auto", s.Time(time.Minute+20*sec)); !slices.Equal(got, []string{"b"}) {
		t.Errorf("home is remembered with %v", got)
	}
}

// While a server is searched, the name turns out to be another one, too late to count: nor does the first one any more.
func TestNameReplacedTooLate(t *testing.T) {
	t.Parallel()
	const fails = 900 * ms
	tier := slices.Concat([]string{"c"}, names("d", 45), []string{"a"}, names("k", 10), []string{"b"})
	servers := map[string]sim.Behavior{}
	for _, tag := range tier {
		servers[tag] = sim.Hangs()
	}
	servers["c"] = sim.Phases(sim.Answers(40*ms), sim.Phase{From: fails, Then: sim.Hangs()})
	servers["a"], servers["b"] = sim.Answers(60*ms), sim.Answers(80*ms)
	for _, replaced := range []bool{false, true} {
		s, view := lateName(t, [][]string{tier}, "c", servers)
		s.At(fails, selector.DialFailed{Server: "c", Started: s.Time(fails - 50*ms)})
		named(s, view, fails+100*ms)
		if replaced {
			s.Do(fails+11*sec, func() { view.Enter("another home") })
			s.At(fails+11*sec, selector.Placed{})
		}
		s.Run(2 * time.Minute)
		at, why, ok := selectionAt(s, "auto", "a", 0)
		if !ok || at < fails+11*sec || why != selector.ReasonFailover {
			t.Errorf("replaced %v: the search ended with a at %v (%s): %v", replaced, at, why, s.Selections("auto"))
		}
		if _, why, _ := selectionAt(s, "auto", "b", 0); (why == selector.ReasonKnown) == replaced {
			t.Errorf("replaced %v: %v", replaced, s.Selections("auto"))
		}
	}
}

// The connections left on b froze and were closed: a better name does not bring b back, not even when a check of the servers
// has made them forget their stalls.
func TestNameAfterAnAbandonedServerFroze(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	for place, server := range map[string]string{"home": "b", "half of home": "a"} {
		view.Enter(place)
		view.Picked("auto", server, sim.Start.Add(-time.Hour))
	}
	view.Enter("a third of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "b"}}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(60 * ms), "b": sim.Answers(80 * ms)})
	s.Run(200 * ms)
	conn := s.Open("auto")
	s.Do(4*sec, func() { view.Enter("half of home") })
	s.At(4*sec, selector.Placed{})
	for _, at := range []time.Duration{6 * sec, 12 * sec} {
		s.At(at, selector.ConnStalled{Server: "b", Since: s.Time(at - 5*sec)})
	}
	s.At(12200*ms, selector.Recheck{})
	named(s, view, 13*sec)
	s.Run(40 * sec)
	if list := s.Selections("auto"); !conn.Closed || len(list) != 1 || list[0].Server != "a" {
		t.Errorf("closed %v: %v", conn.Closed, list)
	}
}

// The memory of a network speaks of its servers' stalls too: while a server is sought the name does not put h6, which
// stalled here before, behind the others. It is the only preferred server that answers.
func TestNameLeavesTheWavesAlone(t *testing.T) {
	t.Parallel()
	const fails = 900 * ms
	tier := names("h", 12)
	ids, servers := map[string]string{}, map[string]sim.Behavior{
		"c": sim.Phases(sim.Answers(30*ms), sim.Phase{From: fails, Then: sim.Refuses()}),
		"d": sim.Phases(sim.Answers(80*ms), sim.Phase{From: fails, Then: sim.Answers(1300 * ms)}),
	}
	for i, tag := range tier {
		dead := sim.Hangs()
		if tag == "h6" {
			dead = sim.Answers(60 * ms)
		}
		ids[tag], servers[tag] = tag, sim.Phases(sim.Answers(time.Duration(41+i)*ms), sim.Phase{From: fails, Then: dead})
	}
	view := experience.New().View(ids, nil)
	view.Enter("home")
	for i := range 2 {
		view.Stalled("h6", sim.Start.Add(-time.Duration(2-i)*time.Hour))
	}
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{tier, {"c", "d"}}, Selected: "c"}}, Experience: view}
	s := newSim(t, cfg, servers)
	s.At(fails, selector.DialFailed{Server: "c", Started: s.Time(fails - 10*ms)})
	named(s, view, fails+101*ms)
	s.Run(10 * sec)
	if list := s.Selections("auto"); len(list) == 0 || list[0].Server != "h6" {
		t.Errorf("%v", list)
	}
}

// The search for a server instead of a, whose traffic froze, finds none: b, which failed here and waits for its next
// check, is not checked for the name before that.
func TestNameKeepsThePauseOfAFailedServer(t *testing.T) {
	t.Parallel()
	const recovers = 14 * sec
	for _, late := range []bool{false, true} {
		s, view := lateName(t, [][]string{{"a", "b", "c"}}, "a", map[string]sim.Behavior{
			"a": sim.Phases(sim.Answers(40*ms), sim.Phase{From: recovers, Then: sim.Refuses()}),
			"b": sim.Phases(sim.Refuses(), sim.Phase{From: recovers, Then: sim.Answers(80 * ms)}),
			"c": sim.Phases(sim.Answers(40*ms), sim.Phase{From: 12 * sec, Then: sim.Hangs()}),
		})
		s.Run(200 * ms)
		conn := s.Open("auto")
		s.Do(4*sec, func() { view.Enter("nearly home") })
		s.At(4*sec, selector.Placed{})
		for _, at := range []time.Duration{6 * sec, 12 * sec} {
			s.At(at, selector.ConnStalled{Server: "a", Since: s.Time(at - 5*sec)})
		}
		if late {
			named(s, view, 13*sec)
		}
		s.At(recovers, selector.DialFailed{Server: "a", Started: s.Time(recovers - 10*ms)})
		s.Run(time.Minute)
		if !conn.Closed || conn.ClosedAt > recovers+2*sec {
			t.Errorf("late %v: closed %v at %v: %v", late, conn.Closed, conn.ClosedAt, s.Selections("auto"))
		}
	}
}

// The user checks the servers again, and b, which had failed here, answers once and hangs again: it has not recovered.
func TestNameAfterACheckOfAFailedServer(t *testing.T) {
	t.Parallel()
	s, view := lateName(t, [][]string{{"a", "b"}}, "a", map[string]sim.Behavior{
		"a": sim.Answers(40 * ms),
		"b": sim.Phases(sim.Refuses(), sim.Phase{From: 4900 * ms, Then: sim.Answers(80 * ms)}, sim.Phase{From: 5500 * ms, Then: sim.Hangs()}),
	})
	s.At(5*sec, selector.Recheck{})
	named(s, view, 6*sec)
	s.Run(20 * sec)
	if list := s.Selections("auto"); len(list) > 0 {
		t.Errorf("%v", list)
	}
}

// Another tier goes first now, and the name comes while its servers are checked: the first to answer takes the selection,
// as without the name, and b, known here, does not keep it from the faster h.
func TestNameDuringAChangeOfTheTier(t *testing.T) {
	t.Parallel()
	const changed = 900 * ms
	for _, hangs := range []bool{false, true} {
		b := sim.Answers(250 * ms)
		if hangs {
			b = sim.Phases(b, sim.Phase{From: changed, Then: sim.Hangs()})
		}
		s, view := lateName(t, [][]string{{"a"}, {"h", "b"}}, "a", map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": b, "h": sim.Answers(120 * ms)})
		s.At(changed, selector.PreferTier{Policy: "auto", Tier: 1})
		named(s, view, changed+101*ms)
		s.Run(5 * time.Minute)
		if list := s.Selections("auto"); len(list) == 0 || list[0].Server != "h" || s.M.Selected("auto") != "h" {
			t.Errorf("hangs %v: %v", hangs, list)
		}
	}
}

// b is too far down that tier to be checked then, and hangs since: its answer from before the change does not bring it.
func TestNameAfterAChangeOfTheTier(t *testing.T) {
	t.Parallel()
	const changed = 900 * ms
	tier, servers := append(names("h", 10), "b"), map[string]sim.Behavior{"a": sim.Answers(40 * ms),
		"b": sim.Phases(sim.Answers(250*ms), sim.Phase{From: changed, Then: sim.Hangs()})}
	for _, tag := range tier[:10] {
		servers[tag] = sim.Answers(120 * ms)
	}
	s, view := lateName(t, [][]string{{"a"}, tier}, "a", servers)
	s.Run(500 * ms)
	s.At(500*ms, selector.ConnAnswered{Server: "b", Sent: s.Time(400 * ms), At: s.Time(500 * ms)})
	s.At(changed, selector.PreferTier{Policy: "auto", Tier: 1})
	named(s, view, changed+101*ms)
	s.Run(30 * sec)
	if _, _, ok := selectionAt(s, "auto", "b", 0); ok || len(s.Selections("auto")) == 0 {
		t.Errorf("%v", s.Selections("auto"))
	}
}

// Nothing answers the second selector, and may not for hours: the name does not wait for it.
func TestNameBesideASilentSelector(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"b": "b"}, nil)
	view.Enter("home")
	view.Picked("auto", "b", sim.Start.Add(-time.Hour))
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"},
		{Tag: "second", Tiers: [][]string{{"x", "y"}}, Selected: "x"}}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(80 * ms), "x": sim.Refuses(), "y": sim.Refuses()})
	named(s, view, 9*sec)
	s.Run(10 * sec)
	if _, why, ok := selectionAt(s, "auto", "b", 0); !ok || why != selector.ReasonKnown {
		t.Errorf("%v", s.Selections("auto"))
	}
}

// Both servers were measured before the start, and b has the worse record. The name comes while one failed dial makes a
// doubtful: a works, and there is no reason to leave it for its record.
func TestNameDuringADoubt(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	for server, stalls := range map[string]int{"a": 2, "b": 3} {
		for i := range stalls {
			view.Stalled(server, sim.Start.Add(-time.Duration(stalls-i)*time.Hour))
		}
	}
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}},
		Latencies: map[string]time.Duration{"a": 40 * ms, "b": 140 * ms}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Phases(sim.Answers(40*ms), sim.Phase{From: 900 * ms, Then: sim.Answers(220 * ms)}, sim.Phase{From: 1500 * ms, Then: sim.Answers(40 * ms)}), "b": sim.Answers(140 * ms)})
	s.At(900*ms, selector.DialFailed{Server: "a", Started: s.Time(850 * ms)})
	named(s, view, 1001*ms)
	s.Run(5 * time.Minute)
	if list := s.Selections("auto"); len(list) > 0 {
		t.Errorf("%v", list)
	}
}

// The name brought b, and the connections left on a froze and were closed: that a answers its checks sooner does not bring
// it back, not even when a check of the servers has made them forget their stalls.
func TestNoReturnToAFrozenServer(t *testing.T) {
	t.Parallel()
	s, view := lateName(t, [][]string{{"a", "b"}}, "a", map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(140 * ms)})
	s.Run(200 * ms)
	conn := s.Open("auto")
	named(s, view, 4*sec)
	for _, at := range []time.Duration{6 * sec, 12 * sec} {
		s.At(at, selector.ConnStalled{Server: "a", Since: s.Time(at - 5*sec)})
	}
	s.At(12200*ms, selector.Recheck{})
	s.Run(5 * time.Minute)
	if list := s.Selections("auto"); !conn.Closed || len(list) != 1 || list[0].Server != "b" {
		t.Errorf("closed %v: %v", conn.Closed, list)
	}
}

// Two selectors share the servers. The name brings a server to the second one while the first seeks its own: a check of it
// then would end that search with a server of the other tier.
func TestNameDuringTheSearchOfAnother(t *testing.T) {
	t.Parallel()
	const fails = 10900 * ms
	top, low, servers, ids := names("h", 6), names("l", 5), map[string]sim.Behavior{}, map[string]string{"d": "d"}
	for i, tag := range slices.Concat(top, low) {
		dead := sim.Hangs()
		if tag == "h6" {
			dead = sim.Answers(60 * ms)
		}
		servers[tag] = sim.Phases(sim.Answers(time.Duration(41+i)*ms), sim.Phase{From: fails, Then: dead})
	}
	servers["c"] = sim.Phases(sim.Answers(40*ms), sim.Phase{From: fails, Then: sim.Refuses()})
	servers["w"], servers["d"] = sim.Answers(120*ms), sim.Answers(90*ms)
	top, low = append(top, "c"), append(low, "w", "d")
	view := experience.New().View(ids, nil)
	view.Enter("home")
	view.Picked("second", "d", sim.Start.Add(-time.Hour))
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{top, low}, Selected: "c"},
		{Tag: "second", Tiers: [][]string{low, top}, Selected: "w"}}, Experience: view}
	s := newSim(t, cfg, servers)
	s.At(9*sec, selector.NetworkLost{})
	s.At(10*sec, selector.NetworkBack{})
	s.At(fails, selector.DialFailed{Server: "c", Started: s.Time(fails - 10*ms)})
	named(s, view, fails+101*ms)
	s.Run(30 * sec)
	if list := s.Selections("auto"); len(list) == 0 || list[0].Server != "h6" {
		t.Errorf("%v", list)
	}
	if _, why, ok := selectionAt(s, "second", "d", 0); !ok || why != selector.ReasonKnown {
		t.Errorf("the second: %v", s.Selections("second"))
	}
}

// Before the start a and b were measured, and a has a record of stalls in this network. What the name brings is judged by
// what is known when it would take the selection, not when the name comes.
func TestNameJudgedAtTheMove(t *testing.T) {
	t.Parallel()
	const fails = 1200 * ms
	for _, c := range []struct {
		name             string
		selected, picked string
		before           map[string]time.Duration
		stalls           map[string]int
		servers          map[string]sim.Behavior
		wants            string
	}{
		{"b answered first, and is worse", "a", "", map[string]time.Duration{"a": 40 * ms, "b": 140 * ms}, map[string]int{"a": 2, "b": 3},
			map[string]sim.Behavior{"a": sim.Answers(1100 * ms), "b": sim.Answers(140 * ms), "c": sim.Answers(1500 * ms)}, "a"},
		{"b turns out to be slow", "a", "", map[string]time.Duration{"a": 40 * ms, "b": 50 * ms}, map[string]int{"a": 2},
			map[string]sim.Behavior{"a": sim.Answers(1300 * ms), "b": sim.Answers(1100 * ms), "c": sim.Answers(300 * ms)}, "a"},
		{"a, measured before the start, took over from c", "c", "b", map[string]time.Duration{"a": 40 * ms}, nil,
			map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(1600 * ms),
				"c": sim.Phases(sim.Answers(35*ms), sim.Phase{From: fails, Then: sim.Refuses()})}, "a"},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		view.Enter("home")
		if c.picked != "" {
			view.Picked("auto", c.picked, sim.Start.Add(-time.Hour))
		}
		for server, stalls := range c.stalls {
			for i := range stalls {
				view.Stalled(server, sim.Start.Add(-time.Duration(stalls-i)*time.Hour))
			}
		}
		view.Enter("half of home")
		cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}, Selected: c.selected}},
			Latencies: c.before, Experience: view}
		s := newSim(t, cfg, c.servers)
		if c.selected == "c" {
			s.At(fails, selector.DialFailed{Server: "c", Started: s.Time(fails - 10*ms)})
		}
		named(s, view, 1001*ms)
		s.Run(4 * sec)
		if _, _, ok := selectionAt(s, "auto", "b", 0); ok || s.M.Selected("auto") != c.wants {
			t.Errorf("%s: %v", c.name, s.Selections("auto"))
		}
	}
}

// a and b were measured before the start, and the network is taken for one where a stalls: it starts with b. The name says
// that b stalls here, and a does not: a takes the selection though b answers first.
func TestNameThatTurnsTheRecordsAround(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b", "w": "w"}, nil)
	for place, server := range map[string]string{"half of home": "a", "home": "b"} {
		view.Enter(place)
		for i := range 4 {
			view.Stalled(server, sim.Start.Add(-time.Duration(4-i)*time.Hour))
		}
	}
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}, {"w"}}, Selected: "a"}},
		Latencies: map[string]time.Duration{"a": 40 * ms, "b": 120 * ms}, Params: selector.Params{Tolerance: 300 * ms}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(180 * ms), "b": sim.Answers(140 * ms), "w": sim.Answers(50 * ms)})
	named(s, view, 101*ms)
	s.Run(time.Minute)
	if list := s.Selections("auto"); len(list) != 2 || list[0].Server != "b" || list[1].Server != "a" || list[1].Reason != selector.ReasonSteadier {
		t.Errorf("%v", list)
	}
}

// a, measured before the start, stalls in this network, and answered before the name came. A server without such a record is
// taken once it has answered: b when it is still to be checked, and c when b, the better of the two, fails.
func TestNameOfANetworkWhereTheSelectionStalls(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		b     sim.Behavior
		wants string
	}{{sim.Answers(160 * ms), "b"}, {sim.Hangs(), "c"}} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		view.Enter("home")
		for i := range 6 {
			view.Stalled("a", sim.Start.Add(-time.Duration(6-i)*time.Hour))
		}
		view.Enter("half of home")
		cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}, Selected: "a"}},
			Latencies: map[string]time.Duration{"a": 40 * ms, "b": 60 * ms, "c": 90 * ms}, Experience: view}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": c.b, "c": sim.Answers(200 * ms)})
		named(s, view, 101*ms)
		s.Run(8 * sec)
		if list := s.Selections("auto"); len(list) != 1 || list[0].Server != c.wants || list[0].Reason != selector.ReasonSteadier {
			t.Errorf("%s: %v", c.wants, list)
		}
	}
}

// b was taken instead of r, which has stalled in half of home. The name of the network, where it has not, comes while
// another tier is checked: r does not take the selection in between.
func TestNameDoesNotBringTheRivalIntoASearch(t *testing.T) {
	t.Parallel()
	const arrival = 10 * sec
	view := experience.New().View(map[string]string{"r": "r", "b": "b"}, nil)
	view.Enter("half of home")
	view.Picked("auto", "b", sim.Start.Add(-time.Hour))
	view.Stalled("r", sim.Start.Add(-time.Hour))
	view.Enter("work")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"r", "b"}, {"h"}}, Selected: "r"}}, Params: selector.Params{Tolerance: 300 * ms}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"r": sim.Answers(40 * ms), "b": sim.Answers(190 * ms), "h": sim.Answers(950 * ms)})
	s.Do(arrival, func() { view.Enter("half of home") })
	s.At(arrival, selector.NetworkChanged{})
	for _, at := range []time.Duration{arrival + 2*sec, arrival + 4*sec} {
		s.At(at, selector.ConnAnswered{Server: "r", Sent: s.Time(at - 250*ms), At: s.Time(at - 100*ms)})
	}
	s.At(arrival+3500*ms, selector.PreferTier{Policy: "auto", Tier: 1})
	named(s, view, arrival+4001*ms)
	s.Run(arrival + 10*sec)
	if list := s.Selections("auto"); len(list) != 2 || list[0].Server != "b" || list[1].Server != "h" {
		t.Errorf("%v", list)
	}
}

// The traffic left b, which froze here. That a, which took it, stalled here often before is no reason to go back to b, not
// even when a check of the servers has made b forget its stalls.
func TestNoReturnForTheRecordOfAnother(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	for i := range 6 {
		view.Stalled("a", sim.Start.Add(-time.Duration(6-i)*time.Hour))
	}
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "b"}}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(120 * ms)})
	s.Do(4*sec, func() { view.Enter("nearly home") })
	s.At(4*sec, selector.Placed{})
	for _, at := range []time.Duration{6 * sec, 12 * sec} {
		s.At(at, selector.ConnStalled{Server: "b", Since: s.Time(at - 5*sec)})
	}
	s.At(12200*ms, selector.Recheck{})
	named(s, view, 13*sec)
	s.Run(5 * time.Minute)
	if list := s.Selections("auto"); len(list) != 1 || list[0].Server != "a" {
		t.Errorf("%v", list)
	}
}

// a failed, and the traffic went to b, which stalled here often before. After a check of the servers a answers a few times
// and hangs again: it has not recovered, so it does not take the selection back for the record of b.
func TestNoReturnToAFailedServerForARecord(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	for i := range 6 {
		view.Stalled("b", sim.Start.Add(-time.Duration(6-i)*time.Hour))
	}
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}}, Params: selector.Params{Tolerance: 300 * ms}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"b": sim.Answers(40 * ms),
		"a": sim.Phases(sim.Answers(110*ms), sim.Phase{From: 4700 * ms, Then: sim.Hangs()}, sim.Phase{From: 8 * sec, Then: sim.Answers(110 * ms)}, sim.Phase{From: 10800 * ms, Then: sim.Hangs()})})
	s.At(8200*ms, selector.Recheck{})
	for _, at := range []time.Duration{9 * sec, 10 * sec} {
		s.At(at, selector.ConnAnswered{Server: "a", Sent: s.Time(at - 250*ms), At: s.Time(at - 100*ms)})
	}
	s.Run(40 * sec)
	if list := s.Selections("auto"); len(list) != 1 || list[0].Server != "b" {
		t.Errorf("%v", list)
	}
}

// The name brought b instead of a, and a failed since. After a check of the servers it answers a few times and hangs again:
// it has not recovered, so it does not take the selection back for its latency.
func TestNoReturnToAFailedRival(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	view.Picked("auto", "b", sim.Start.Add(-time.Hour))
	view.Enter("half of home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}, Selected: "a"}, {Tag: "country", Tiers: [][]string{{"a"}}}}, Params: selector.Params{Tolerance: 300 * ms}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"b": sim.Answers(200 * ms),
		"a": sim.Phases(sim.Answers(40*ms), sim.Phase{From: 2 * sec, Then: sim.Refuses()}, sim.Phase{From: 4 * sec, Then: sim.Answers(40 * ms)}, sim.Phase{From: 7800 * ms, Then: sim.Hangs()})})
	named(s, view, 1001*ms)
	s.At(3*sec, selector.DialFailed{Server: "a", Started: s.Time(2600 * ms)})
	s.At(4400*ms, selector.Recheck{})
	for _, at := range []time.Duration{6 * sec, 7 * sec} {
		s.At(at, selector.ConnAnswered{Server: "a", Sent: s.Time(at - 250*ms), At: s.Time(at - 100*ms)})
	}
	s.Run(40 * sec)
	if list := s.Selections("auto"); len(list) != 1 || list[0].Server != "b" {
		t.Errorf("%v", list)
	}
}

// The name comes in steps: each counts for as long as the first.
func TestNameInSteps(t *testing.T) {
	t.Parallel()
	s, view := lateName(t, [][]string{{"a", "b"}}, "a", map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(80 * ms)})
	s.At(time.Minute, selector.NetworkChanged{})
	s.Do(time.Minute+8*sec, func() { view.Enter("most of home") })
	s.At(time.Minute+8*sec, selector.Placed{})
	named(s, view, time.Minute+15*sec)
	s.Run(time.Minute + 16*sec)
	if at, why, ok := selectionAt(s, "auto", "b", 0); !ok || at != time.Minute+15*sec || why != selector.ReasonKnown {
		t.Errorf("%v", s.Selections("auto"))
	}
}

// The memory does not start with a server that has just failed.
func TestStartSkipsWhatFailed(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	view.Picked("auto", "b", sim.Start.Add(-time.Hour))
	for _, failed := range [][]string{nil, {"b"}} {
		cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}}}, Failed: failed, Experience: view}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Hangs()})
		s.Run(sec)
		if took := len(s.Selections("auto")) > 0; took != (failed == nil) {
			t.Errorf("failed %v: %v", failed, s.Selections("auto"))
		}
	}
	// The last selection failed too, and another server has just answered: it goes before what the memory says.
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}, Selected: "c"}},
		Latencies: map[string]time.Duration{"a": 40 * ms}, Failed: []string{"c"}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Hangs(), "c": sim.Hangs()})
	s.Run(10 * sec)
	if at, _, ok := selectionAt(s, "auto", "a", 0); !ok || at != 0 {
		t.Errorf("%v", s.Selections("auto"))
	}
}

// A wake keeps the server that works: neither one that worked for longer and is gone, nor one of a tier that does not
// answer, takes the selection back.
func TestWakeKeepsWhatWorks(t *testing.T) {
	t.Parallel()
	dies := sim.Phases(sim.Answers(40*ms), sim.Phase{From: 16 * time.Minute, Then: sim.Hangs()})
	for name, w := range map[string]world{
		"a dead favourite": {check: map[string]sim.Behavior{"A": dies, "B": sim.Answers(180 * ms)}},
		"a dead favourite, asleep at once": {check: map[string]sim.Behavior{"A": dies, "B": sim.Answers(180 * ms)},
			moves: []move{{at: 17 * time.Minute, place: "home", asleep: 16*time.Minute + 9*sec}}},
		"a blocked tier": {tiers: [][]string{{"A"}, {"B"}}, check: map[string]sim.Behavior{"A": dies, "B": sim.Answers(80 * ms)}},
	} {
		w.tags, w.until = []string{"A", "B"}, 40*time.Minute
		for i := range 8 {
			at := 20*time.Minute + time.Duration(2*i)*time.Minute
			w.moves = append(w.moves, move{at: at, place: "home", asleep: at - time.Minute})
		}
		a, b := w.run(t, false), w.run(t, true)
		if b.lost > a.lost || b.journal.M.Selected("auto") != "B" {
			t.Errorf("%s: %v without an answer, %v without the experience: %v", name, b.lost, a.lost, b.journal.Selections("auto"))
		}
	}
}

// Failures are what the checks see: whatever fails and comes back, the selection goes where it did without the
// experience.
func TestFailuresAreNotRemembered(t *testing.T) {
	t.Parallel()
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 9))
		w := world{check: map[string]sim.Behavior{}, until: 3 * time.Hour}
		for i := range 2 + r.IntN(8) {
			tag := fmt.Sprintf("s%d", i)
			w.tags = append(w.tags, tag)
			answers, hangs := sim.Answers(time.Duration(40+r.IntN(300))*ms), sim.Hangs()
			period, out := time.Duration(5+r.IntN(60))*time.Minute, time.Duration(5+r.IntN(120))*sec
			shift := time.Duration(r.IntN(3600)) * sec
			w.check[tag] = func(at time.Duration) sim.Reply {
				if (at+shift)%period < out {
					return hangs(at)
				}
				return answers(at)
			}
		}
		a, b := w.run(t, false), w.run(t, true)
		if old, new := fmt.Sprint(a.journal.Selections("auto")), fmt.Sprint(b.journal.Selections("auto")); old != new {
			t.Fatalf("world %d:\n%s\n%s", seed, old, new)
		}
	}
}

// freezes is a week of a laptop that sleeps between uses, with a fastest server that answers its checks and freezes the
// traffic, always or only in the evening. The others are slower by gap.
func freezes(gap time.Duration, evening bool) world {
	w := world{check: map[string]sim.Behavior{}, until: 7 * 24 * time.Hour}
	for i := range 6 {
		tag := fmt.Sprintf("s%d", i)
		w.tags = append(w.tags, tag)
		w.check[tag] = sim.Answers(40 * ms)
		if i > 0 {
			w.check[tag] = sim.Answers(40*ms + gap + time.Duration(10*i)*ms)
		}
	}
	w.stalls = func(server string, at time.Duration) bool {
		return server == "s0" && (!evening || sim.Start.Add(at).Hour() >= 18)
	}
	for day := range 7 {
		start := time.Duration(day) * 24 // noon
		for _, sleep := range [][2]time.Duration{{1, 2}, {3, 5}, {6, 7}, {11, 21}, {22, 23}} {
			w.moves = append(w.moves, move{at: (start + sleep[1]) * time.Hour, place: "home", asleep: (start + sleep[0]) * time.Hour})
		}
	}
	return w
}

func TestLearnsFreezes(t *testing.T) {
	t.Parallel()
	for _, evening := range []bool{false, true} {
		for _, gap := range []time.Duration{50 * ms, 110 * ms, 150 * ms, 300 * ms} {
			t.Run(fmt.Sprintf("evening=%t/%v", evening, gap), func(t *testing.T) {
				t.Parallel()
				w := freezes(gap, evening)
				a, b := w.run(t, false), w.run(t, true)
				t.Logf("old %v without an answer, %v; new %v, %v", a.lost, a.latency.Round(ms), b.lost, b.latency.Round(ms))
				if b.lost > a.lost {
					t.Error("worse with the experience")
				}
			})
		}
	}
}

// Each connection is a new start, in the order of the list: without the experience a first server that freezes the traffic, or
// is blocked here, is met anew every time.
func TestLearnsOverStarts(t *testing.T) {
	t.Parallel()
	const starts = 14
	for name, first := range map[string]sim.Behavior{"freezes": sim.Answers(40 * ms), "blocked": sim.Hangs()} {
		w := world{check: map[string]sim.Behavior{}, until: time.Hour, memory: experience.New()}
		for i := range 6 {
			tag := fmt.Sprintf("s%d", i)
			w.tags = append(w.tags, tag)
			w.check[tag] = sim.Answers(time.Duration(90+10*i) * ms)
		}
		w.check["s0"] = first
		w.stalls = func(server string, _ time.Duration) bool { return name == "freezes" && server == "s0" }
		var lost, latency [2]time.Duration
		for range starts {
			for i, learns := range []bool{false, true} {
				got := w.run(t, learns)
				lost[i] += got.lost
				latency[i] += got.latency / starts
			}
		}
		t.Logf("%s, %d starts: old %v without an answer, %v; new %v, %v", name, starts, lost[0], latency[0].Round(ms), lost[1], latency[1].Round(ms))
		if lost[1]*4 > lost[0] {
			t.Errorf("%s: every start is the first one", name)
		}
	}
}

// A server whose checks fail soon after its traffic stalled is one the checks tell: it is not blamed for the stalls.
func TestFailedServerIsNotBlamed(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b"}, nil)
	view.Enter("home")
	view.Stalled("a", sim.Start.Add(-time.Hour))
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}}}}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{
		"a": sim.Phases(sim.Answers(40*ms), sim.Phase{From: 20 * sec, Then: sim.Hangs()}), "b": sim.Answers(60 * ms)})
	s.At(8*sec, selector.ConnStalled{Server: "a", Since: s.Time(2 * sec)})
	s.At(18*sec, selector.ConnStalled{Server: "a", Since: s.Time(12 * sec)})
	for at := 19 * sec; at < 3*time.Minute; at += sec {
		s.At(at, selector.ConnAnswered{Server: "b", Sent: s.Time(at - 100*ms), At: s.Time(at)})
	}
	s.Run(3 * time.Minute)
	if _, why, ok := selectionAt(s, "auto", "b", 0); !ok || why != selector.ReasonStalls {
		t.Fatalf("the traffic did not leave a for its stalls: %v", s.Selections("auto"))
	}
	if penalty := view.Penalty("a", s.Time(3*time.Minute)); penalty > 0 {
		t.Errorf("blamed: %v", penalty)
	}
}

// The blame needs the server that took the traffic to carry it for a minute. Another one that came after it proves nothing;
// neither does an old dial of the one that was left, which its health does not count, acquit it.
func TestWhoProvesAStall(t *testing.T) {
	t.Parallel()
	works, dies := sim.Answers(60*ms), sim.Phases(sim.Answers(60*ms), sim.Phase{From: 30 * sec, Then: sim.Refuses()})
	// An old connection of b still gets an answer when the traffic has long been elsewhere.
	late := func(s *sim.Sim) {
		s.At(80*sec, selector.ConnAnswered{Server: "b", Sent: s.Time(79 * sec), At: s.Time(80 * sec)})
	}
	for name, c := range map[string]struct {
		b      sim.Behavior
		also   func(s *sim.Sim)
		c      bool // the traffic goes on through c
		blamed bool
	}{
		"the next one works":              {works, func(*sim.Sim) {}, true, true},
		"the next one dies":               {dies, late, true, false},
		"it dies and the traffic is over": {dies, late, false, false},
		"an old dial fails too": {works, func(s *sim.Sim) {
			s.At(20*sec, selector.DialFailed{Server: "a", Started: s.Time(10 * ms), TimedOut: true})
		}, true, true},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		view.Enter("home")
		cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}}}, Experience: view}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": c.b, "c": sim.Answers(90 * ms)})
		s.At(8*sec, selector.ConnStalled{Server: "a", Since: s.Time(2 * sec)})
		s.At(18*sec, selector.ConnStalled{Server: "a", Since: s.Time(12 * sec)})
		c.also(s)
		for at := 19 * sec; at < 3*time.Minute; at += sec {
			s.Do(at, func() {
				tag := s.M.Selected("auto")
				if (tag == "b" && (at < 30*sec || c.blamed)) || (tag == "c" && c.c) {
					s.At(at, selector.ConnAnswered{Server: tag, Sent: s.Time(at - 100*ms), At: s.Time(at)})
				}
			})
		}
		s.Run(3 * time.Minute)
		if _, why, ok := selectionAt(s, "auto", "b", 0); !ok || why != selector.ReasonStalls {
			t.Fatalf("%s: the traffic did not go to b: %v", name, s.Selections("auto"))
		}
		if view.Stalls("a", s.Time(3*time.Minute)) != c.blamed {
			t.Errorf("%s: blamed %v", name, !c.blamed)
		}
	}
}

// A server for whitelists is often the first to answer when the traffic leaves a frozen one, and gives way at once: the
// ordinary server that takes over from it proves the stalls as well.
func TestAStopgapDoesNotHideAStall(t *testing.T) {
	t.Parallel()
	view := experience.New().View(map[string]string{"a": "a", "b": "b", "w": "w"}, nil)
	view.Enter("home")
	cfg := selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b"}, {"w"}}}}, Experience: view}
	s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Answers(40 * ms), "b": sim.Answers(400 * ms), "w": sim.Answers(20 * ms)})
	s.At(8*sec, selector.ConnStalled{Server: "a", Since: s.Time(2 * sec)})
	s.At(18*sec, selector.ConnStalled{Server: "a", Since: s.Time(12 * sec)})
	for at := 18 * sec; at < 2*time.Minute; at += 50 * ms {
		s.Do(at, func() {
			if tag := s.M.Selected("auto"); tag != "a" {
				s.At(at, selector.ConnAnswered{Server: tag, Sent: s.Time(at), At: s.Time(at)})
			}
		})
	}
	s.Run(2 * time.Minute)
	stopgap, why, first := selectionAt(s, "auto", "w", 0)
	taken, _, then := selectionAt(s, "auto", "b", 0)
	if !first || !then || why != selector.ReasonStalls || taken-stopgap < 50*ms || taken-stopgap > 3*sec {
		t.Fatalf("no stopgap: %v", s.Selections("auto"))
	}
	if !view.Stalls("a", s.Time(2*time.Minute)) {
		t.Errorf("the stalls of a are not remembered: %v", s.Selections("auto"))
	}
}

// The network itself freezes the traffic of whatever server is in use, a bad Wi-Fi or a dead address: no server is blamed,
// and the fastest one stays.
func TestNetworkFreezesAreNoStalls(t *testing.T) {
	t.Parallel()
	for _, perDay := range []int{1, 2, 4} {
		for _, long := range []time.Duration{15 * sec, 25 * sec, 40 * sec, 5 * time.Minute} {
			for _, gap := range []time.Duration{30 * ms, 110 * ms, 200 * ms} {
				t.Run(fmt.Sprintf("%d a day/%v/%v", perDay, long, gap), func(t *testing.T) {
					t.Parallel()
					w := freezes(gap, false)
					w.stalls = func(_ string, at time.Duration) bool {
						for i := range perDay {
							from := time.Duration(i)*2*time.Hour + 30*time.Minute
							if day := at % (24 * time.Hour); day >= from && day < from+long {
								return true
							}
						}
						return false
					}
					a, b := w.run(t, false), w.run(t, true)
					t.Logf("old %v without an answer, %v; new %v, %v", a.lost, a.latency.Round(ms), b.lost, b.latency.Round(ms))
					if b.lost > a.lost+5*sec || b.latency > a.latency+5*ms {
						t.Error("the servers are blamed for the network")
					}
				})
			}
		}
	}
}

// A stall the Crown core explains with a lost network is not the server's, unless another server carried the traffic for
// a while before that.
func TestLateLossIsNoStall(t *testing.T) {
	t.Parallel()
	for _, late := range []time.Duration{0, sec, 10 * sec, 50 * sec, 70 * sec} {
		w := freezes(50*ms, false)
		w.moves, w.until = nil, 4*time.Minute
		w.memory = experience.New()
		before := w.memory.View(map[string]string{"s0": "s0"}, nil)
		before.Enter("home")
		before.Stalled("s0", sim.Start.Add(-10*time.Hour)) // forgiven, the next one costs
		if late > 0 {
			at, why, ok := selectionAt(w.run(t, false).journal, "auto", "s1", 0)
			if !ok || why != selector.ReasonStalls {
				t.Fatalf("no stall: %v %s", at, why)
			}
			w.also = func(s *sim.Sim) { s.At(at+late, selector.NetworkLost{}) }
		}
		b := w.run(t, true)
		if cost, told := b.view.Penalty("s0", sim.Start.Add(4*time.Minute)), late == 0 || late > time.Minute; (cost > 0) != told {
			t.Errorf("the network lost %v after the stall: %v", late, cost)
		}
	}
}

// Two servers the memory cannot tell apart (behind one address): the one that works stays through every change of the
// network, whichever it is.
func TestTwinsStay(t *testing.T) {
	t.Parallel()
	for _, dead := range []string{"one", "two"} {
		s, err := func() (*sim.Sim, error) {
			view := experience.New().View(map[string]string{"one": "twin", "two": "twin", "other": "other"}, nil)
			view.Enter("home")
			check := map[string]sim.Behavior{"one": sim.Answers(60 * ms), "two": sim.Answers(60 * ms), "other": sim.Answers(300 * ms)}
			check[dead] = sim.Phases(sim.Answers(40*ms), sim.Phase{From: 2 * time.Minute, Then: sim.Hangs()})
			return sim.New(selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"one", "two", "other"}}}},
				Experience: view}, check)
		}()
		if err != nil {
			t.Fatal(err)
		}
		for i := range 10 {
			s.At(time.Duration(i+1)*10*time.Minute, selector.NetworkChanged{})
		}
		s.Run(2 * time.Hour)
		for _, e := range s.Journal {
			if a, ok := e.Action.(selector.Select); ok && e.At > 5*time.Minute {
				t.Errorf("%s dead: %v %s to %s (%s)", dead, e.At, a.From, a.Server, a.Reason)
			}
		}
	}
}

// The next connection: the client's order puts the fastest server first, and what is known of it decides whether it
// stays. A latency measured in this network goes before the memory of where the last connection was left.
func TestStartsWithWhatIsKnown(t *testing.T) {
	t.Parallel()
	answers := map[string]sim.Behavior{"fast": sim.Answers(40 * ms), "other": sim.Answers(80 * ms)}
	for _, c := range []struct {
		name     string
		measured bool
		stalls   int
		pick     string
		want     string
	}{
		{"nothing known", true, 0, "", "fast"},
		{"left on the slower one, both measured now", true, 0, "other", "fast"},
		{"left on the slower one, nothing measured", false, 0, "other", "other"},
		{"stalled once", true, 1, "other", "fast"},
		{"stalls", true, 3, "other", "other"},
	} {
		w := world{tags: []string{"fast", "other"}, check: answers, until: 10 * sec, memory: experience.New()}
		if c.measured {
			w.latencies = map[string]time.Duration{"fast": 40 * ms, "other": 80 * ms}
		}
		before := w.memory.View(map[string]string{"fast": "fast", "other": "other"}, nil)
		before.Enter("home")
		for i := range c.stalls {
			before.Stalled("fast", sim.Start.Add(time.Duration(i-10)*time.Hour))
		}
		if c.pick != "" {
			before.Picked("auto", c.pick, sim.Start.Add(-time.Hour))
		}
		b := w.run(t, true)
		if got := b.journal.M.Selected("auto"); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		// It says why: "known" is for a server that worked here.
		_, why, ok := selectionAt(b.journal, "auto", "other", 0)
		if want := map[bool]selector.Reason{true: selector.ReasonSteadier, false: selector.ReasonKnown}[c.measured]; ok && why != want {
			t.Errorf("%s: %s, want %s", c.name, why, want)
		}
	}
}

// Whatever happens, in any order: the machine never breaks its own limits, what is remembered never moves the selection
// to a tier behind it, and once a server answers for good the selection answers.
func TestLearnsInAnyWeather(t *testing.T) {
	t.Parallel()
	for seed := range uint64(150) {
		r := rand.New(rand.NewPCG(seed, 11))
		w := world{traits: map[string][]string{}, check: map[string]sim.Behavior{}, tiers: make([][]string, 1+r.IntN(3)),
			until: 40 * time.Minute, step: 2 * sec, memory: experience.New()}
		frozen := map[string]int{}
		for i := range len(w.tiers) + r.IntN(60) {
			tag := fmt.Sprintf("s%d", i)
			w.tags = append(w.tags, tag)
			w.tiers[i%len(w.tiers)] = append(w.tiers[i%len(w.tiers)], tag)
			w.traits[tag] = family(fmt.Sprint(r.IntN(4)), i/3)
			answers, hangs, sound := sim.Answers(time.Duration(30+r.IntN(500))*ms), sim.Hangs(), r.IntN(3) == 0
			bad := r.IntN(100)
			frozen[tag] = r.IntN(4)
			w.check[tag] = func(at time.Duration) sim.Reply {
				if at >= 30*time.Minute {
					if sound || i == 0 {
						return answers(at)
					}
					return hangs(at)
				}
				if (int(at/(20*sec))*7919+i*104729)%100 < bad {
					return hangs(at)
				}
				return answers(at)
			}
		}
		w.stalls = func(server string, at time.Duration) bool { return at < 30*time.Minute && frozen[server] == 0 }
		for at := time.Minute; at < 30*time.Minute; at += time.Duration(30+r.IntN(400)) * sec {
			m := move{at: at, place: []string{"home", "work", ""}[r.IntN(3)]}
			if r.IntN(2) == 0 {
				m.asleep = at - 10*sec
			}
			w.moves = append(w.moves, m)
		}
		tier := func(tag string) int {
			return slices.IndexFunc(w.tiers, func(tags []string) bool { return slices.Contains(tags, tag) })
		}
		b := w.run(t, true)
		for _, e := range b.journal.Journal {
			if a, ok := e.Action.(selector.Select); ok && a.Reason == selector.ReasonKnown && tier(a.Server) > tier(a.From) {
				t.Errorf("seed %d: the memory moves the selection back a tier: %v", seed, a)
			}
		}
		if tag := b.journal.M.Selected("auto"); !w.check[tag](w.until).OK {
			t.Errorf("seed %d: ends on %s, which does not answer", seed, tag)
		}
	}
}

// What the experience costs where its guess is wrong (ADR 0014, «Где хуже»). These are known, and no worse than this.
func TestWhereItIsWorse(t *testing.T) {
	t.Parallel()
	during := func(from, to time.Duration, then, other sim.Behavior) sim.Behavior {
		return func(at time.Duration) sim.Reply {
			if at%(24*time.Hour) >= from && at%(24*time.Hour) < to {
				return then(at)
			}
			return other(at)
		}
	}
	const hour = time.Hour
	died := world{tags: []string{"s0", "s1", "s2", "s3", "every"}, until: 10 * hour, moves: []move{{at: 2 * hour, place: "work"}, {at: 8 * hour, place: "home"}},
		check: map[string]sim.Behavior{"s0": during(2*hour, 24*hour, sim.Hangs(), sim.Answers(40*ms)), "every": sim.Answers(80 * ms)}}
	cafe := world{tags: []string{"s0", "s1", "s2", "s3", "every"}, until: 5 * 24 * hour, check: map[string]sim.Behavior{"every": sim.Answers(120 * ms)}}
	for i := range 4 {
		tag, answers := fmt.Sprintf("s%d", i), sim.Answers(time.Duration(40+10*i)*ms)
		if i > 0 {
			died.check[tag] = during(2*hour, 8*hour, sim.Hangs(), answers)
		}
		cafe.check[tag] = during(12*hour, 18*hour, sim.Hangs(), answers)
	}
	for day := range 5 { // the cafe has the addresses of home
		d := time.Duration(day) * 24 * hour
		cafe.moves = append(cafe.moves, move{at: d + 12*hour, place: "work"}, move{at: d + 16*hour, place: "home"}, move{at: d + 18*hour, place: "home"})
	}
	// The unlike servers answer the checks and freeze the traffic.
	unlike := world{traits: map[string][]string{}, check: map[string]sim.Behavior{}, until: 150 * sec, step: 50 * ms}
	for i := range 12 {
		tag := fmt.Sprintf("s%d", i)
		unlike.tags = append(unlike.tags, tag)
		unlike.traits[tag], unlike.check[tag] = []string{"tcp"}, sim.Answers(time.Duration(40+10*i)*ms)
		if i < 4 {
			unlike.check[tag] = sim.Phases(unlike.check[tag], sim.Phase{From: 91 * sec, Then: sim.Hangs()})
		} else if i >= 10 {
			unlike.traits[tag] = []string{"udp"}
		}
	}
	unlike.stalls = func(server string, _ time.Duration) bool { return server == "s10" || server == "s11" }
	for name, c := range map[string]struct {
		w    world
		most time.Duration
	}{"the pick died while away": {died, 5 * sec}, "a cafe with the addresses of home, 5 days": {cafe, 5 * sec}, "the unlike ones freeze": {unlike, 7 * sec}} {
		a, b := c.w.run(t, false), c.w.run(t, true)
		t.Logf("%s: old %v without an answer, new %v", name, a.lost, b.lost)
		if b.lost > a.lost+c.most {
			t.Errorf("%s: worse than it is known to be", name)
		}
	}
}

// Servers that fail and come back, of several kinds: the search may find another one first.
func TestFlakyServersOfManyKinds(t *testing.T) {
	t.Parallel()
	const worlds = 200
	other, worse, most := 0, 0, time.Duration(0)
	for seed := range uint64(worlds) {
		r := rand.New(rand.NewPCG(seed, 9))
		w := world{traits: map[string][]string{}, check: map[string]sim.Behavior{}, until: 3 * time.Hour}
		for i := range 2 + r.IntN(8) {
			tag := fmt.Sprintf("s%d", i)
			w.tags, w.traits[tag] = append(w.tags, tag), family(fmt.Sprint(i%3), i)
			answers := sim.Answers(time.Duration(40+r.IntN(300)) * ms)
			period, out := time.Duration(5+r.IntN(60))*time.Minute, time.Duration(5+r.IntN(120))*sec
			shift := time.Duration(r.IntN(3600)) * sec
			w.check[tag] = func(at time.Duration) sim.Reply {
				if (at+shift)%period < out {
					return sim.Hangs()(at)
				}
				return answers(at)
			}
		}
		a, b := w.run(t, false), w.run(t, true)
		if fmt.Sprint(a.journal.Selections("auto")) != fmt.Sprint(b.journal.Selections("auto")) {
			other++
		}
		if b.lost > a.lost {
			worse++
			most = max(most, b.lost-a.lost)
		}
	}
	t.Logf("%d worlds: other selections in %d, longer without an answer in %d, by %v at most", worlds, other, worse, most)
	if other > worlds/50 || most > 20*sec {
		t.Error("the experience changes what the checks decide")
	}
}

func mean(list []time.Duration) time.Duration {
	var sum time.Duration
	for _, d := range list {
		sum += d
	}
	return sum / time.Duration(len(list))
}

func quantile(list []time.Duration, q float64) time.Duration {
	sorted := slices.Sorted(slices.Values(list))
	return sorted[int(q*float64(len(sorted)-1))]
}

func report(t *testing.T, name string, old, new []time.Duration) {
	t.Helper()
	for _, row := range []struct {
		name string
		list []time.Duration
	}{{"old", old}, {"new", new}} {
		t.Logf("%s, %s: mean %v, median %v, 95%% %v, worst %v without an answer", name, row.name, mean(row.list).Round(ms),
			quantile(row.list, 0.5), quantile(row.list, 0.95), quantile(row.list, 1))
	}
}

// The first server found takes the selection for a moment, and the search goes on: the move to a better one, whatever its
// reason, tells why the server before them was left. A move of another search, or one back to that server, does not.
func TestAMoveTellsTheCauseOfItsSearch(t *testing.T) {
	t.Parallel()
	const fails = 90 * sec
	type move struct {
		server        string
		reason, cause selector.Reason
	}
	for name, c := range map[string]struct {
		tiers  [][]string
		a      sim.Behavior // the selection, from fails on
		froze  bool         // its traffic, not its checks
		b      sim.Behavior // from fails on
		prefer time.Duration
		want   []move
	}{
		"up a tier": {[][]string{{"a", "b"}, {"w"}}, sim.Refuses(), false, sim.Answers(900 * ms), 0,
			[]move{{"w", selector.ReasonFailover, ""}, {"b", selector.ReasonUp, selector.ReasonFailover}}},
		"up a tier after a freeze": {[][]string{{"a", "b"}, {"w"}}, sim.Answers(40 * ms), true, sim.Answers(900 * ms), 0,
			[]move{{"w", selector.ReasonStalls, ""}, {"b", selector.ReasonUp, selector.ReasonStalls}}},
		"the user puts another tier first": {[][]string{{"a", "w"}, {"b"}}, sim.Refuses(), false, sim.Answers(80 * ms), 3 * sec,
			[]move{{"w", selector.ReasonFailover, ""}, {"b", selector.ReasonUp, ""}}},
	} {
		cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: c.tiers, Selected: "a"}}}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Phases(sim.Answers(40*ms), sim.Phase{From: fails, Then: c.a}),
			"b": sim.Phases(sim.Answers(80*ms), sim.Phase{From: fails, Then: c.b}), "w": sim.Answers(50 * ms)})
		if c.froze {
			for _, at := range []time.Duration{fails + 5*sec, fails + 10*sec} {
				s.At(at, selector.ConnStalled{Server: "a", Since: s.Time(at - 5*sec)})
			}
		} else {
			s.At(fails, selector.DialFailed{Server: "a", Started: s.Time(fails - ms)})
		}
		if c.prefer > 0 {
			s.At(fails+c.prefer, selector.PreferTier{Policy: "auto", Tier: 1})
		}
		s.Run(fails + 30*sec)
		var got []move
		for _, m := range s.Selections("auto") {
			got = append(got, move{m.Server, m.Reason, m.Cause})
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// The memory moves the selection off the first server found when its name comes. That is not a move of the search: it has
// its own reason, also when the episode is not over because it never had to start a wave, and so has the return of that
// first one.
func TestTheMemoryHasItsOwnReason(t *testing.T) {
	t.Parallel()
	for why, learn := range map[selector.Reason]func(*experience.View){
		selector.ReasonKnown: func(v *experience.View) { v.Picked("auto", "c", sim.Start.Add(-time.Hour)) },
		selector.ReasonSteadier: func(v *experience.View) {
			for i := range 20 {
				v.Stalled("b", sim.Start.Add(-time.Duration(i+1)*time.Hour))
			}
		},
	} {
		view := experience.New().View(map[string]string{"a": "a", "b": "b", "c": "c"}, nil)
		view.Enter("home")
		learn(view)
		view.Enter("half of home")
		cfg := selector.Config{Params: selector.Params{Tolerance: 300 * ms}, Experience: view, Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a", "b", "c"}}, Selected: "a"}}}
		if why == selector.ReasonSteadier { // the records speak at the start only against what was measured just before it
			cfg.Latencies = map[string]time.Duration{"a": 40 * ms, "b": 80 * ms, "c": 120 * ms}
		}
		s := newSim(t, cfg, map[string]sim.Behavior{"a": sim.Refuses(), "b": sim.Answers(80 * ms), "c": sim.Answers(1200 * ms)})
		named(s, view, sec)
		for _, at := range []time.Duration{400 * ms, 1300 * ms} { // the traffic proves b
			s.At(at, selector.ConnAnswered{Server: "b", Sent: s.Time(at - 150*ms), At: s.Time(at - 50*ms)})
		}
		s.Run(2 * sec)
		got := s.Selections("auto")
		want := []selector.Select{{Policy: "auto", From: "a", Server: "b", Reason: selector.ReasonFailover}, {Policy: "auto", From: "b", Server: "c", Reason: why}}
		if why == selector.ReasonKnown { // b has no record then
			want = append(want, selector.Select{Policy: "auto", From: "c", Server: "b", Reason: selector.ReasonFaster})
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v", why, got)
		}
	}
}
