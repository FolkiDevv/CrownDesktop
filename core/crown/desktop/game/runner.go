package game

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"math"
	"math/rand/v2"
	"sync"
	"time"
)

// Runner has its own clock, input queue and output mailbox. Waiting for the
// renderer, filesystem or score consumer never holds the VPN controller.
type Runner struct {
	in         chan input
	frames     chan string
	scores     chan int
	stop, done chan struct{}
	once       sync.Once
}

type input struct {
	scores chan<- int // trusted owner only, never on the wire
	Op     string     `json:"op"`
	Width  int        `json:"width,omitempty"`
	Level  *int       `json:"level,omitempty"`
}

func New(absoluteDataDir string) *Runner {
	r := &Runner{in: make(chan input, 64), frames: make(chan string), scores: make(chan int), stop: make(chan struct{}), done: make(chan struct{})}
	go r.run(absoluteDataDir)
	return r
}

func (r *Runner) Frames() <-chan string { return r.frames }
func (r *Runner) Scores() <-chan int    { return r.scores }
func (r *Runner) Close()                { r.once.Do(func() { close(r.stop) }); <-r.done }

func (r *Runner) Send(raw json.RawMessage) bool {
	return r.SendForRun(raw, r.scores)
}

// SendForRun pins a course to the owner's current score destination at
// the initial press. A pause, resume or later opt-in cannot redirect it.
func (r *Runner) SendForRun(raw json.RawMessage, scores chan<- int) bool {
	var cmd input
	if len(raw) > 256 || jsonv2.Unmarshal(raw, &cmd, jsonv2.RejectUnknownMembers(true)) != nil {
		return false
	}
	cmd.scores = scores
	switch cmd.Op {
	case "show", "press", "release", "pause", "reset", "mute", "sample":
		if cmd.Level != nil || cmd.Width != 0 {
			return false
		}
	case "tick":
		if cmd.Level != nil || cmd.Width < 1 || cmd.Width > 16384 {
			return false
		}
	case "volume":
		if cmd.Width != 0 || cmd.Level == nil || *cmd.Level < 0 || *cmd.Level > 100 {
			return false
		}
	default:
		return false
	}
	select {
	case <-r.stop:
		return false
	case r.in <- cmd:
		return true
	default:
		// Only a saturated input stream can get here. Release any held jump.
		r.Pause()
		return true
	}
}

func (r *Runner) Pause() {
	// Renderer loss invalidates queued input, including a pending resume.
	for {
		select {
		case <-r.in:
			continue
		default:
		}
		select {
		case r.in <- input{Op: "pause"}:
			return
		default:
		}
	}
}

type frame struct {
	Winter, Holiday, Intro, Paused, Sample, SaveFailed bool
	Best, Volume                                       int
	Muted                                              bool
	Visits                                             []int
	Course                                             *course
	FirstHill                                          int
	Hills                                              [][6]key
}

type session struct {
	scores chan<- int
	frame
	album    album
	settings preferences
	last     time.Time
}

func newSession(p preferences, now time.Time) *session {
	s := &session{album: newAlbum(p.visits), settings: p}
	s.Winter, s.Holiday = season(now)
	s.Best, s.Volume, s.Muted = p.best, p.volume, p.muted
	s.Visits = s.album.Visits
	return s
}
func (s *session) running() bool { return s.Course != nil && !s.Paused && !s.Course.Over }

func (s *session) apply(cmd input, now time.Time) (finished int, changed bool) {
	s.Intro, s.Sample = false, false
	c := s.Course
	if c != nil {
		c.Sounds = nil
	}
	switch cmd.Op {
	case "show":
		if !s.settings.introSeen {
			s.Intro = c == nil
			s.settings.introSeen = true
			changed = true
		}
	case "press":
		if s.running() {
			c.press()
		} else {
			if !s.Paused {
				s.Course = newCourse(s.Winter, rand.Uint64())
				s.scores = cmd.scores
			}
			s.Paused = false
			s.last = now
		}
	case "release":
		if c != nil {
			c.held = false
		}
	case "pause":
		if s.running() {
			c.held = false
			s.Paused = true
		}
	case "reset":
		if c != nil && c.Score > s.Best {
			s.Best = c.Score
			changed = true
		}
		s.Course = nil
		s.Paused = false
	case "mute":
		s.Muted = !s.Muted
		s.Sample = !s.Muted
		changed = true
	case "volume":
		s.Muted = *cmd.Level == 0
		if !s.Muted {
			s.Volume = *cmd.Level
		}
		changed = true
	case "sample":
		s.Sample = !s.Muted
	case "tick":
		if s.running() {
			dt := clamp(now.Sub(s.last).Seconds(), 0, .06)
			s.last = now
			c.advance(dt, float64(min(1024, cmd.Width/2)), &s.album)
			changed = len(s.Visits) != len(s.album.Visits)
			s.Visits = s.album.Visits
			if c.Over {
				finished = c.Score
				if c.Score > s.Best {
					s.Best = c.Score
					changed = true
				}
			}
		}
	}
	if changed {
		s.settings.best, s.settings.volume, s.settings.muted, s.settings.visits = s.Best, s.Volume, s.Muted, s.Visits
	}
	return
}

func (s *session) encode() string {
	s.Hills = nil
	if c := s.Course; c != nil && c.winter {
		s.FirstHill = int(math.Floor(c.Distance/1120)) - 1
		for i := range 5 {
			s.Hills = append(s.Hills, c.hill(s.FirstHill+i))
		}
	}
	data, _ := json.Marshal(struct {
		Game frame `json:"game"`
	}{s.frame})
	return string(data)
}

func (r *Runner) run(dir string) {
	defer close(r.done)
	p := load(dir)
	s := newSession(p, time.Now())
	var dirty bool
	var pending int
	var score chan<- int
	var frameOut chan string
	var line string
	var sounds []sound
	for {
		select {
		case <-r.stop:
			if dirty {
				s.settings.save()
			}
			return
		case frameOut <- line:
			frameOut = nil
			sounds = nil
		case score <- pending:
			score, pending = nil, 0
		case cmd := <-r.in:
			finished, changed := s.apply(cmd, time.Now())
			if score != nil && score != cmd.scores && cmd.Op != "pause" {
				// Drop a queued high score when the owner rotates consent.
				score, pending = nil, 0
			}
			if finished > 0 && s.scores != nil && cmd.scores == s.scores {
				score, pending = s.scores, max(pending, finished)
			}
			if changed {
				dirty = s.settings.save() != nil
				s.SaveFailed = dirty
			}
			// A quick release may arrive before the display reads the jump.
			// Preserve only unsent effects, bounded by the eight audio voices.
			if c := s.Course; c != nil {
				if cmd.Op == "pause" || c.Time == 0 && cmd.Op == "press" {
					sounds = nil
				}
				sounds = append(sounds, c.Sounds...)
				if len(sounds) > 8 {
					sounds = sounds[len(sounds)-8:]
				}
				c.Sounds = sounds
			} else {
				sounds = nil
			}
			line = s.encode()
			frameOut = r.frames
		}
	}
}
