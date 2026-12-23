package experience

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

// TestPenaltyMatchesLean compares the formula with the exact values Estimate.lean prints: what is proved there holds for
// this code as far as they are the same.
func TestPenaltyMatchesLean(t *testing.T) {
	data, err := os.ReadFile("testdata/estimate.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) < 100 {
		t.Fatalf("%d rows", len(rows))
	}
	for i, row := range rows {
		x := make([]float64, len(row))
		for j, cell := range row {
			r, ok := new(big.Rat).SetString(cell)
			if !ok {
				t.Fatalf("row %d: %q", i, cell)
			}
			x[j], _ = r.Float64()
		}
		if got := rate(x[0], x[1]); math.Abs(got-x[2]) > 1e-9*max(1, x[2]) {
			t.Errorf("row %d: rate(%v) = %v, Lean %v", i, x[:2], got, x[2])
		}
		if ms := float64(penalty(x[0], x[1])) / 1e6; math.Abs(ms-x[3]) > 1e-3 {
			t.Errorf("row %d: penalty %v ms, Lean %v", i, ms, x[3])
		}
	}
}

// view has n servers, s0 and on, at home.
func view(m *Memory, n int) *View {
	servers := map[string]string{}
	for i := range n {
		servers[fmt.Sprint("s", i)] = fmt.Sprint("server-", i)
	}
	v := m.View(servers, nil)
	v.Enter("home")
	return v
}

func TestStallsBecomeAHabit(t *testing.T) {
	v := view(New(), 2)
	v.Stalled("s0", noon)
	if p := v.Penalty("s0", noon); p != 0 {
		t.Errorf("one stall costs %v", p)
	}
	v.Stalled("s0", noon.Add(10*time.Second)) // the same one, told by another selector
	if p := v.Penalty("s0", noon); p != 0 {
		t.Errorf("one stall told twice costs %v", p)
	}
	now := noon.Add(time.Hour)
	v.Stalled("s0", now)
	twice := v.Penalty("s0", now)
	if twice < 90*time.Millisecond || twice > 100*time.Millisecond {
		t.Errorf("two stalls cost %v", twice)
	}
	if p := v.Penalty("s1", now); p != 0 {
		t.Errorf("another server pays %v", p)
	}
	v.Carried("s0", now, 12*time.Hour)
	if p := v.Penalty("s0", now); p > twice/2 {
		t.Errorf("after 12 hours of traffic %v, was %v", p, twice)
	}
}

func TestForgivenWithTime(t *testing.T) {
	v := view(New(), 1)
	for i := range 8 {
		v.Stalled("s0", noon.Add(time.Duration(i)*time.Hour))
	}
	last := v.Penalty("s0", noon.Add(8*time.Hour))
	for day := 1; day <= 12; day++ {
		p := v.Penalty("s0", noon.AddDate(0, 0, day))
		if p > last {
			t.Fatalf("day %d: %v after %v", day, p, last)
		}
		last = p
	}
	if last != 0 {
		t.Errorf("after 12 days %v", last)
	}
}

// Time told twice, by two selectors or under two names of one server, counts once.
func TestTimeCountsOnce(t *testing.T) {
	m := New()
	v := m.View(map[string]string{"a": "one", "b": "one"}, nil)
	v.Enter("home")
	for i := range 360 {
		now := noon.Add(time.Duration(i) * 10 * time.Second)
		v.Carried("a", now, 10*time.Second)
		v.Carried("b", now, 10*time.Second)
	}
	r := m.places[digest("place", "home")].servers[digest("server", "one")]
	if math.Abs(r.hours-1) > 0.01 {
		t.Errorf("an hour is %v", r.hours)
	}
}

// Two selectors tell of the same time out of order.
func TestTimeOutOfOrder(t *testing.T) {
	m := New()
	v := view(m, 1)
	v.Carried("s0", noon.Add(10*time.Second), 10*time.Second)
	v.Carried("s0", noon.Add(9*time.Second), 9*time.Second)
	v.Carried("s0", noon.Add(20*time.Second), 10*time.Second)
	for _, p := range m.places {
		for _, r := range p.servers {
			if seconds := r.hours * 3600; math.Abs(seconds-20) > 0.1 {
				t.Errorf("20 seconds are %v", seconds)
			}
		}
	}
	// The clock was a year ahead, and is set right: what was learned till then fades from now on, not from the next year.
	for i := range 5 {
		v.Stalled("s0", noon.AddDate(1, 0, 0).Add(time.Duration(i)*time.Hour))
	}
	v.Carried("s0", noon, 10*time.Second)
	if first, later := v.Penalty("s0", noon), v.Penalty("s0", noon.Add(2*HalfLife)); first == 0 || later > first/2 {
		t.Errorf("the penalty is %v, and %v later", first, later)
	}
}

func TestPick(t *testing.T) {
	m := New()
	v := m.View(map[string]string{"a": "one", "again": "one", "b": "two", "hidden": ""}, nil)
	v.Enter("home")
	v.Picked("auto", "b", noon)
	v.Picked("auto", "a", noon)
	v.Picked("de", "b", noon)
	if got := v.Pick("auto", noon); !slices.Equal(got, []string{"a", "again"}) {
		t.Errorf("auto: %v", got)
	}
	if got := v.Pick("de", noon); !slices.Equal(got, []string{"b"}) {
		t.Errorf("de: %v", got)
	}
	v.Enter("work")
	if got := v.Pick("auto", noon); got != nil {
		t.Errorf("at work: %v", got)
	}
	v.Enter("")
	v.Picked("auto", "a", noon)
	if got := v.Pick("auto", noon); got != nil {
		t.Errorf("nowhere: %v", got)
	}
	v.Enter("home")
	if got := v.Pick("auto", noon.Add(pickAge+time.Second)); got != nil {
		t.Errorf("too long ago: %v", got)
	}
	// A server that cannot be told again is not the one before it.
	v.Picked("auto", "hidden", noon)
	if got := v.Pick("auto", noon); got != nil {
		t.Errorf("a server without a name: %v", got)
	}
}

func TestBounds(t *testing.T) {
	m := New()
	v := view(m, 3*maxServers)
	v.Stalled("s0", noon)
	v.Stalled("s0", noon.Add(time.Hour))
	now := noon.Add(2 * time.Hour)
	for i := range 3 * maxServers {
		v.Carried(fmt.Sprint("s", i), now, time.Minute)
		v.Picked(fmt.Sprint("policy", i), "s0", now.Add(time.Duration(i)*time.Second))
	}
	if v.Penalty("s0", now) == 0 {
		t.Error("the server that stalls is forgotten for ones with less to tell")
	}
	if v.Pick(fmt.Sprint("policy", 3*maxPicks-1), now) == nil {
		t.Error("the last pick is forgotten")
	}
	for i := range 3 * maxPlaces {
		v.Enter(fmt.Sprint("place", i))
		v.Picked("auto", "s1", now.Add(time.Duration(i)*time.Minute))
	}
	if len(m.places) != maxPlaces || v.Pick("auto", now) == nil {
		t.Errorf("%d places, the last one known: %t", len(m.places), v.Pick("auto", now) != nil)
	}
	for _, p := range m.places {
		if len(p.servers) > maxServers || len(p.picks) > maxPicks {
			t.Errorf("%d servers, %d picks", len(p.servers), len(p.picks))
		}
	}
}

// What is kept names nothing: whatever the callers pass, only digests of it leave the package.
func TestExportImport(t *testing.T) {
	m := New()
	if data, _ := m.Export(noon); data != nil {
		t.Errorf("an empty memory is kept: %s", data)
	}
	v := m.View(map[string]string{"tag-a": "secret-server-a", "tag-b": "secret-server-b"}, nil)
	v.Enter("secret-place")
	v.Stalled("tag-a", noon.Add(-time.Hour))
	v.Stalled("tag-a", noon)
	v.Carried("tag-b", noon, time.Hour)
	v.Picked("secret-policy", "tag-b", noon)
	data, _ := m.Export(noon)
	for _, name := range []string{"secret", "tag-"} {
		if strings.Contains(string(data), name) {
			t.Errorf("%q in %s", name, data)
		}
	}
	kept := New()
	w := kept.View(map[string]string{"new-a": "secret-server-a", "new-b": "secret-server-b"}, nil)
	w.Enter("secret-place")
	if err := kept.Import(data, noon.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got, want := w.Penalty("new-a", noon), v.Penalty("tag-a", noon); want == 0 || (got-want).Abs() > time.Millisecond {
		t.Errorf("the penalty is %v, was %v", got, want)
	}
	if got := w.Pick("secret-policy", noon); !slices.Equal(got, []string{"new-b"}) {
		t.Errorf("the pick is %v", got)
	}
	// A copy is read once: a later one is older than what was learned since, and would bring back what that replaced.
	w.Picked("secret-policy", "of another list", noon.Add(time.Minute))
	if err := kept.Import(data, noon.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := w.Pick("secret-policy", noon); len(got) > 0 {
		t.Errorf("the second copy brought back %v", got)
	}
}

func TestImportDistrusts(t *testing.T) {
	for _, data := range []string{"{", `{"v":2,"places":{}}`, `[]`, strings.Repeat(" ", MaxStored+1)} {
		if err := New().Import([]byte(data), noon); err == nil {
			t.Errorf("%.20q was read", data)
		}
	}
	m := New()
	future := noon.AddDate(5, 0, 0).Unix()
	home, server := digest("place", "home"), func(i int) string { return digest("server", fmt.Sprint("server-", i)) }
	data := fmt.Sprintf(`{"v":1,"places":{"home":{"seen":1,"servers":{"%[3]s":{"at":1,"stalls":3}}},"%[1]s":{"seen":%[2]d,
		"servers":{"%[3]s":{"at":%[2]d,"stalls":5},"%[4]s":{"at":1,"hours":-1},"%[5]s":{"at":1,"hours":1e300},"plain":{"at":1,"hours":1}},
		"picks":{"%[3]s":{"at":1,"server":"plain"},"plain":{"at":1,"server":"%[3]s"}}}}}`, home, future, server(0), server(1), server(2))
	if err := m.Import([]byte(data), noon); err != nil {
		t.Fatal(err)
	}
	if p := m.places[home]; len(m.places) != 1 || len(p.servers) != 1 || p.servers[server(0)] == nil || len(p.picks) != 0 {
		t.Fatalf("%+v", m.places)
	}
	v := view(m, 1)
	if first, later := v.Penalty("s0", noon), v.Penalty("s0", noon.AddDate(0, 0, 3)); later >= first {
		t.Errorf("a record from the future does not fade: %v, then %v", first, later)
	}
}

func TestRevision(t *testing.T) {
	v := view(New(), 2)
	changed := func(f func()) bool {
		before := v.memory.Revision()
		f()
		return v.memory.Revision() != before
	}
	v.Carried("s0", noon, time.Second)
	if changed(func() { v.Carried("s0", noon.Add(time.Minute), time.Minute) }) {
		t.Error("a minute of work is worth keeping")
	}
	if !changed(func() { v.Picked("auto", "s0", noon) }) || changed(func() { v.Picked("auto", "s0", noon) }) {
		t.Error("a pick is worth keeping once")
	}
	if !changed(func() { v.Picked("auto", "s0", noon.Add(keepEvery)) }) {
		t.Error("a pick that lives on is as old in the file as on its first day")
	}
	if !changed(func() { v.Stalled("s0", noon) }) {
		t.Error("a stall is not worth keeping")
	}
	if !changed(func() {
		for i := range 90 {
			v.Carried("s0", noon.Add(-time.Hour+time.Duration(10*i)*time.Second), 10*time.Second)
		}
	}) {
		t.Error("the clock went back, and a quarter of an hour of work is not worth keeping")
	}
}

// Whatever happens to a memory, a penalty stays within its bounds, and so after a kept copy is read.
func TestRandomHistory(t *testing.T) {
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 1))
		m := New()
		v := view(m, 8)
		now := noon
		for range 300 {
			tag := fmt.Sprint("s", r.IntN(8))
			switch r.IntN(6) {
			case 0:
				v.Stalled(tag, now)
			case 1:
				v.Carried(tag, now, time.Duration(r.IntN(600))*time.Second)
			case 2:
				v.Picked("auto", tag, now)
				if !slices.Contains(v.Pick("auto", now), tag) && v.place != "" {
					t.Fatalf("seed %d: the pick is lost", seed)
				}
			case 3:
				v.Enter([]string{"home", "work", ""}[r.IntN(3)])
			case 4:
				now = now.Add(time.Duration(r.IntN(72)-6) * time.Hour) // the clock may go back
			case 5:
				data, _ := m.Export(now)
				m = New()
				if err := m.Import(data, now); err != nil {
					t.Fatal(err)
				}
				place := v.place
				v = view(m, 8)
				v.place = place
			}
			if p := v.Penalty(tag, now); p < 0 || p > maxPenalty {
				t.Fatalf("seed %d: penalty %v", seed, p)
			}
		}
	}
}

// A file of nothing but places, near the most Import takes: it is read without holding up those who ask the memory, and the
// places seen last stay.
func TestImportOfManyPlaces(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	stored := storedMemory{Version: storeVersion, Places: map[string]storedPlace{}}
	const n = 20000
	for i := range n {
		seen := now.Unix() - n + int64(i)
		stored.Places[digest("place", fmt.Sprint(i))] = storedPlace{Seen: seen,
			Picks: map[string]storedPick{digest("policy", "auto"): {At: seen, Server: digest("server", "a")}}}
	}
	data, err := json.Marshal(stored)
	if err != nil || len(data) > MaxStored {
		t.Fatal(len(data), err)
	}
	m := New()
	began := time.Now()
	if err := m.Import(data, now); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("read in %v", took)
	}
	v := m.View(map[string]string{"a": "a"}, nil)
	for i, want := range map[int]bool{n - 1: true, n - maxPlaces: true, n - maxPlaces - 1: false} {
		v.Enter(fmt.Sprint(i))
		if got := v.Pick("auto", now) != nil; got != want {
			t.Errorf("place %d of %d: known %t", i, n, got)
		}
	}
}

// A device asleep for a month has a month older memory, though its monotonic clock stood still.
func TestSleepFades(t *testing.T) {
	m := New()
	v := m.View(map[string]string{"a": "a"}, nil)
	v.Enter("home")
	now := time.Now()
	for i := range 5 {
		v.Stalled("a", now.Add(time.Duration(i)*2*time.Minute))
	}
	v.Picked("auto", "a", now)
	for _, p := range m.places {
		for _, r := range p.servers {
			if strings.Contains(r.at.String(), " m=") {
				t.Errorf("the record is of the monotonic clock: %v", r.at)
			}
		}
		for _, last := range p.picks {
			if strings.Contains(last.at.String(), " m=") {
				t.Errorf("the pick is of the monotonic clock: %v", last.at)
			}
		}
	}
	later := now.Round(0).Add(30 * 24 * time.Hour)
	if cost := v.Penalty("a", later); cost > 0 {
		t.Errorf("a month later the stalls cost %v", cost)
	}
	if v.Pick("auto", later) != nil {
		t.Error("a month later the pick is known")
	}
}

// The client gives every selector it runs one tag: their names tell them apart. A pick that is dropped stays dropped
// over a restart.
func TestPicksOfSelectors(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	m, servers := New(), map[string]string{"a": "a", "b": "b", "nameless": ""}
	auto, country := m.View(servers, map[string]string{"proxy": "auto"}), m.View(servers, map[string]string{"proxy": "country"})
	auto.Enter("home")
	country.Enter("home")
	auto.Picked("proxy", "a", now)
	country.Picked("proxy", "b", now)
	if a, b := auto.Pick("proxy", now), country.Pick("proxy", now); fmt.Sprint(a, b) != "[a] [b]" {
		t.Errorf("picks %v and %v", a, b)
	}
	auto.Picked("proxy", "nameless", now)
	country.Picked("proxy", "nameless", now)
	data, _ := m.Export(now)
	if len(data) == 0 {
		t.Fatal("nothing to keep instead of the old picks")
	}
	kept := New()
	if data, revision := kept.Export(now); data != nil || revision != 0 {
		t.Errorf("a new memory gives %q of revision %d", data, revision)
	}
	if err := kept.Import(data, now); err != nil {
		t.Fatal(err)
	}
	v := kept.View(servers, map[string]string{"proxy": "auto"})
	v.Enter("home")
	if got := v.Pick("proxy", now); got != nil {
		t.Errorf("the dropped pick is back: %v", got)
	}
}
