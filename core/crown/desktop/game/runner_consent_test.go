package game

import (
	"testing"
	"time"
)

func TestRunKeepsStartingConsent(t *testing.T) {
	now := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	for _, start := range []chan int{nil, make(chan int)} {
		next := make(chan int)
		s := newSession(preferences{}, now)
		s.apply(input{Op: "press", scores: start}, now)
		s.apply(input{Op: "pause"}, now)
		s.apply(input{Op: "press", scores: next}, now)
		s.Course.Score = 8
		s.Course.Items = []item{{Kind: crate}}
		if n, _ := s.apply(input{Op: "tick", Width: 640, scores: next}, now.Add(time.Millisecond)); n != 8 || s.scores != start {
			t.Fatal("resume or tick redirected a score")
		}
		s.apply(input{Op: "press", scores: next}, now)
		if s.scores != next {
			t.Fatal("new run retained previous consent")
		}
	}
}
