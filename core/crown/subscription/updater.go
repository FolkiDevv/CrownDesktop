package subscription

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Report is what an update did, for the UI. Names only: no URL, no password.
type Report struct {
	GroupID int64
	Applied bool
	Notice  string
	Failure FailureKind
	Added   []string
	Updated []string
	Removed []string
	// SelectionLost: the chosen server is gone. The choice is cleared, never moved to another server silently.
	SelectionLost bool
}

// Updater fetches subscriptions and writes the result through a Store. One update runs at a time.
type Updater struct {
	Store   Store
	Fetcher *Fetcher
	// Identity gives the HWID headers of a group (nil: none).
	Identity func(Group) http.Header
	Now      func() time.Time

	mu sync.Mutex
}

func (u *Updater) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

// Add plans a confirmed subscription into the state and returns the new group's ID. It does not fetch: Update does.
// A URL already added (same Normalize form) returns the existing group.
func (u *Updater) Add(ctx context.Context, plan Plan) (int64, error) {
	if plan.Kind != PlanSubscription {
		return 0, ErrNotHTTP
	}
	if _, err := Preview(plan.URL); err != nil {
		return 0, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	state, err := u.Store.Load(ctx)
	if err != nil {
		return 0, err
	}
	want := Normalize(plan.URL)
	for _, g := range state.Groups {
		if Normalize(g.URL) == want {
			return g.ID, nil
		}
	}
	name := plan.Name
	if name == "" {
		name = plan.Host
	}
	g := Group{ID: state.allocate(), Name: name, URL: plan.URL, Host: plan.Host}
	state.Groups = append(state.Groups, g)
	return g.ID, u.Store.Save(ctx, state)
}

// Remove deletes a group. Adding the same URL again later makes a new group with new IDs.
func (u *Updater) Remove(ctx context.Context, groupID int64) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	state, err := u.Store.Load(ctx)
	if err != nil {
		return err
	}
	for i, g := range state.Groups {
		if g.ID == groupID {
			state.Groups = append(state.Groups[:i], state.Groups[i+1:]...)
			return u.Store.Save(ctx, state)
		}
	}
	return ErrNoGroup
}

// Update fetches one group and applies the answer when Decide allows it. A failed fetch is not an error of Update: it
// is in the report and the group, and the working servers stay. Update returns an error only when the state cannot be
// read or written.
func (u *Updater) Update(ctx context.Context, groupID int64) (Report, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	report := Report{GroupID: groupID}
	state, err := u.Store.Load(ctx)
	if err != nil {
		return report, err
	}
	group := state.Group(groupID)
	if group == nil {
		return report, ErrNoGroup
	}
	request := Request{URL: group.URL, UserAgent: group.UserAgent}
	if u.Identity != nil {
		request.Identity = u.Identity(*group)
	}
	fetcher := u.Fetcher
	if fetcher == nil {
		fetcher = &Fetcher{}
	}
	answer, fetchErr := fetcher.Fetch(ctx, request)
	if errors.Is(fetchErr, context.Canceled) {
		return report, fetchErr
	}
	// Re-read: the fetch may have taken a while, and only this group changes.
	state, err = u.Store.Load(ctx)
	if err != nil {
		return report, err
	}
	if group = state.Group(groupID); group == nil {
		return report, ErrNoGroup
	}
	now := u.now()
	decision := Decide(group.Records, answer, fetchErr)
	report.Notice = decision.Notice
	var fe *FetchError
	if errors.As(fetchErr, &fe) {
		report.Failure = fe.Kind
	} else if fetchErr != nil {
		report.Failure = FailNetwork
	}
	if answer != nil {
		// What the headers say is news even when the list stays: expiry, traffic, an announcement.
		group.Info = answer.Info
		if group.Name == group.Host && answer.Info.Title != "" {
			group.Name = answer.Info.Title
		}
	}
	group.Notice, group.Failure = decision.Notice, report.Failure
	if !decision.Apply {
		group.TriedAt = now
		return report, u.Store.Save(ctx, state)
	}
	result := Reconcile(group.Records, answer.Entries, state.allocate)
	group.Records = result.Records
	group.UpdatedAt, group.TriedAt = now, time.Time{}
	report.Applied = true
	report.Added, report.Updated, report.Removed = result.Added, result.Updated, result.Removed
	if group.Selected != 0 {
		if _, ok := group.Record(group.Selected); !ok {
			group.Selected = 0
			report.SelectionLost = true
		}
	}
	return report, u.Store.Save(ctx, state)
}

// Select chooses a record of a group. Only a usable record can be chosen.
func (u *Updater) Select(ctx context.Context, groupID, recordID int64) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	state, err := u.Store.Load(ctx)
	if err != nil {
		return err
	}
	group := state.Group(groupID)
	if group == nil {
		return ErrNoGroup
	}
	record, ok := group.Record(recordID)
	if !ok || !record.Usable() {
		return ErrNoServer
	}
	group.Selected = recordID
	return u.Store.Save(ctx, state)
}
