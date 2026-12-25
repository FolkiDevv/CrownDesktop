package subscription

import (
	"errors"
	"sync"
)

// MaxPending bounds the confirmation queue: a page that fires links one after another cannot pile up questions.
const MaxPending = 8

// ErrQueueFull: too many imports wait for the user's answer.
var ErrQueueFull = errors.New("subscription: too many imports wait for confirmation")

// Pending is one plan waiting for the user's answer.
type Pending struct {
	ID   int64
	Plan Plan
}

// Queue holds plans until the user confirms or refuses each, one question at a time, in order. Nothing is fetched or
// written before Confirm. A plan for a subscription already waiting is not asked twice.
type Queue struct {
	mu      sync.Mutex
	next    int64
	pending []Pending
}

// Push adds a plan to ask about. Plans that need no question (empty, not recognized, rejected) are not queued: the UI
// shows their reason directly. It returns the pending ID, or 0 for a plan that was not queued.
func (q *Queue) Push(plan Plan) (int64, error) {
	switch plan.Kind {
	case PlanSubscription, PlanServers:
	default:
		return 0, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if plan.Kind == PlanSubscription {
		want := Normalize(plan.URL)
		for _, p := range q.pending {
			if p.Plan.Kind == PlanSubscription && Normalize(p.Plan.URL) == want {
				return p.ID, nil
			}
		}
	}
	if len(q.pending) >= MaxPending {
		return 0, ErrQueueFull
	}
	q.next++
	q.pending = append(q.pending, Pending{ID: q.next, Plan: plan})
	return q.next, nil
}

// Current is the question to show now.
func (q *Queue) Current() (Pending, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return Pending{}, false
	}
	return q.pending[0], true
}

// Resolve takes a plan off the queue: confirmed or refused, the caller acts on the returned plan. A second answer to the
// same question finds nothing (a double click).
func (q *Queue) Resolve(id int64) (Plan, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, p := range q.pending {
		if p.ID == id {
			q.pending = append(q.pending[:i], q.pending[i+1:]...)
			return p.Plan, true
		}
	}
	return Plan{}, false
}

// Len counts the waiting plans.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending)
}
