package game

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestCalendarAndItinerary(t *testing.T) {
	for m := time.January; m <= time.December; m++ {
		winter, _ := season(time.Date(2028, m, 1, 0, 0, 0, 0, time.Local))
		if winter != (m <= 2 || m == 12) {
			t.Fatal(m)
		}
	}
	for day, want := range map[int]bool{1214: false, 1215: true, 107: true, 108: false} {
		_, got := season(time.Date(2028, time.Month(day/100), day%100, 0, 0, 0, 0, time.Local))
		if got != want {
			t.Fatal(day)
		}
	}
	a := newAlbum([]int{-1, 0, 0, placeCount, 1})
	if !slices.Equal(a.Visits, []int{0, 1}) {
		t.Fatal(a.Visits)
	}
	r := rand.New(rand.NewPCG(1, 2))
	for len(a.Visits) < placeCount {
		id := a.next(r)
		if slices.Contains(a.Visits, id) {
			t.Fatal(id)
		}
		a.visit(id)
	}
	if a.next(r) == a.last {
		t.Fatal("repeated last visit")
	}
}

func TestRunJumpShieldAndCrash(t *testing.T) {
	for sec, want := range map[float64]float64{0: 83, 45: 207.5, 90: 332, 180: 332} {
		if pace(sec) != want {
			t.Fatal(sec)
		}
	}
	a := newAlbum(nil)
	c := newCourse(false, 7)
	c.advance(.34, 320, &a)
	if c.Height <= 16 || c.Score != 2 {
		t.Fatal(c.Height, c.Score)
	}
	c.press()
	c.press()
	if !slices.Equal(c.Sounds, []sound{jump, coin, jump}) {
		t.Fatal(c.Sounds)
	}
	c.advance(.5, 320, &a)
	if c.Height <= 5 {
		t.Fatal(c.Height)
	}
	c.advance(.3, 320, &a)
	if c.Height != 0 {
		t.Fatal(c.Height)
	}
	c.Items = []item{{Kind: shield, X: c.Time, Y: 11}, {Kind: crate, X: c.Time}}
	c.advance(.01, 320, &a)
	if c.Shield || c.Over || c.Sounds[len(c.Sounds)-1] != shieldBreak {
		t.Fatal(c)
	}
	c.advance(.65, 320, &a)
	c.Items = []item{{Kind: spike, X: c.Time}}
	c.advance(.01, 320, &a)
	ended := c.Time
	c.advance(3, 320, &a)
	if !c.Over || c.Time != ended {
		t.Fatal(c)
	}
}

func TestPickupOnFinalStep(t *testing.T) {
	for _, winter := range []bool{false, true} {
		a := newAlbum(nil)
		c := newCourse(winter, 1)
		c.advance(.8, 320, &a)
		x := choose(winter, c.Distance, c.Time)
		score := c.Score
		c.Items = []item{{Kind: gem, X: x, Y: 10}, {Kind: choose(winter, rock, crate), X: x}}
		c.advance(.01, 320, &a)
		if !c.Over || c.Score != score+2 || len(c.Items) != 1 {
			t.Fatal(c)
		}
	}
}

func TestSkiRampFlipSmash(t *testing.T) {
	a := newAlbum(nil)
	c := newCourse(true, 2)
	if math.Abs(c.ground(1120)-316) > .001 || math.Abs(c.slope(1120)-.14) > .02 || c.ground(175) == newCourse(true, 3).ground(175) {
		t.Fatal("hill join")
	}
	c.advance(.01, 320, &a)
	c.Items = []item{{Kind: ramp, X: c.Distance + 1}}
	c.advance(.02, 320, &a)
	if !c.Airborne {
		t.Fatal("ramp")
	}
	c.press()
	c.advance(.8, 320, &a)
	c.held = false
	c.advance(.85, 320, &a)
	if c.Over || c.Flips != 1 || c.Score != 3 || c.Boost <= 0 {
		t.Fatal(c)
	}
	c.Items = []item{{Kind: rock, X: c.Distance + 2}}
	c.advance(.04, 320, &a)
	if c.Score != 6 {
		t.Fatal(c)
	}
}

func TestTransferAndLanding(t *testing.T) {
	a := newAlbum(nil)
	c := newCourse(true, 1)
	c.advance(.01, 320, &a)
	c.Items = []item{{Kind: rail, X: 10, Length: 175}}
	c.press()
	c.held = false
	c.advance(.9, 320, &a)
	if c.Rail == nil || c.Score != 0 || c.Pending < 4 {
		t.Fatal(c)
	}
	c.press()
	c.held = false
	if c.Rail != nil || !c.Airborne {
		t.Fatal(c)
	}
	c.advance(1.7, 320, &a)
	if c.Boost <= 0 || c.Score < 4 {
		t.Fatal(c)
	}
	c = newCourse(true, 2)
	c.press()
	c.advance(.45, 320, &a)
	c.held = false
	c.advance(1, 320, &a)
	if !c.Over || c.Notice != "landing" {
		t.Fatal(c)
	}
}

func TestLongCoursesBoundedFrames(t *testing.T) {
	for _, winter := range []bool{false, true} {
		s := newSession(preferences{}, time.Now())
		c := newCourse(winter, 17)
		s.Course = c
		for i := range 2000 {
			c.Shield = true
			c.advance(.05, 1024, &s.album)
			if c.Over || c.Speed > 332 || len(c.Items) >= 100 || (c.Time < 15 && len(s.album.Visits) > 0) {
				t.Fatal(i, c)
			}
			if i%10 == 0 {
				if n := len(s.encode()); n == 0 || n >= 16384 {
					t.Fatal(n)
				}
			}
			c.Sounds = nil
		}
		if len(s.album.Visits) < 3 {
			t.Fatal(s.album.Visits)
		}
	}
}

func TestSessionOutcomes(t *testing.T) {
	now := time.Date(2027, 3, 1, 0, 0, 0, 0, time.Local)
	s := newSession(preferences{}, now)
	press := input{Op: "press"}
	tick := input{Op: "tick", Width: 640}
	s.apply(press, now)
	for i := 1; i <= 8; i++ {
		s.apply(tick, now.Add(time.Duration(i)*50*time.Millisecond))
	}
	s.apply(input{Op: "pause"}, now)
	before := s.Course.Time
	s.apply(tick, now.Add(time.Hour))
	if s.Course.Time != before || !s.Paused {
		t.Fatal("pause advanced clock")
	}
	s.apply(press, now.Add(time.Hour))
	if s.Paused || s.Course.Time != before {
		t.Fatal("resume restarted")
	}
	if score, _ := s.apply(input{Op: "reset"}, now); score != 0 || s.Best != 2 || s.Course != nil {
		t.Fatal("reset submitted a result")
	}
	s.Best = 70
	s.apply(press, now)
	s.Course.Score = 8
	s.Course.Items = []item{{Kind: crate}}
	if score, _ := s.apply(tick, now.Add(time.Millisecond)); score != 8 || s.Best != 70 {
		t.Fatal(score)
	}
	if score, _ := s.apply(tick, now.Add(time.Second)); score != 0 {
		t.Fatal("duplicate outcome")
	}
}

func TestWorkerAndQtSettings(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		// Replacing runner.ini can leave a file pending deletion after Close.
		// Let TempDir report any persistent cleanup failure.
		t.Cleanup(func() {
			for delay := time.Millisecond; delay <= 256*time.Millisecond; delay *= 2 {
				if !errors.Is(os.RemoveAll(dir), fs.ErrExist) {
					return
				}
				time.Sleep(delay)
			}
		})
	}
	if err := os.WriteFile(filepath.Join(dir, "runner.ini"), []byte("[runner]\r\nbest=22\r\nvolume=150\r\nvisits=-1, 0, 0, 122, 1\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(dir)
	defer r.Close()
	for _, bad := range []string{`{"op":"gamescore"}`, `{"op":"press","score":20}`, `{"op":"volume","level":101}`, `{"op":"tick","width":4,"width":8}`} {
		if r.Send([]byte(bad)) {
			t.Fatal(bad)
		}
	}
	read := func(raw string) frame {
		t.Helper()
		if !r.Send([]byte(raw)) {
			t.Fatal(raw)
		}
		select {
		case line := <-r.Frames():
			var m struct{ Game frame }
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatal(err)
			}
			return m.Game
		case <-time.After(time.Second):
			t.Fatal("frame timeout")
		}
		return frame{}
	}
	if f := read(`{"op":"show"}`); f.Volume != 100 || !f.Intro || f.Best != 22 || !slices.Equal(f.Visits, []int{0, 1}) {
		t.Fatal(f)
	}
	if read(`{"op":"show"}`).Intro {
		t.Fatal("repeated intro")
	}
	read(`{"op":"volume","level":33}`)
	read(`{"op":"mute"}`)
	read(`{"op":"press"}`)
	r.Pause()
	if !read(`{"op":"show"}`).Paused {
		t.Fatal("renderer loss")
	}
	r.Close()
	got := load(dir)
	want := preferences{path: filepath.Join(dir, "runner.ini"), volume: 33, best: 22, muted: true, introSeen: true, visits: []int{0, 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestRanking(t *testing.T) {
	var r Ranking
	if !r.Begin(12) || r.Begin(0) || r.Begin(23) || r.Begin(18) {
		t.Fatal("concurrent request")
	}
	if next := r.Complete(); next != 23 || !r.Begin(next) {
		t.Fatal(next)
	}
	if r.Begin(41) {
		t.Fatal("concurrent request")
	}
	r = Ranking{} // revoked consent
	if !r.Begin(0) || r.Complete() != 0 {
		t.Fatal("stale result")
	}
}
