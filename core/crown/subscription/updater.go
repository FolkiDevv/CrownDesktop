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
	// Aggregate HTTP and parser results, without the provider address or response.
	Status, Received int `json:"-"`
	Added            []string
	Updated          []string
	Removed          []string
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
	if group.Own {
		return report, ErrOwnGroup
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
		report.Status, report.Received = answer.Status, len(answer.Entries)
		// A device refusal must not replace the previous provider metadata.
		if decision.Notice != NoticeDeviceBlocked && decision.Notice != NoticeDeviceRequired {
			group.Info = answer.Info
			if group.Name == group.Host && answer.Info.Title != "" {
				group.Name = answer.Info.Title
			}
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
	// The chosen record must still run under its ID: a server gone from the answer, or one that came back with an
	// option Crown refuses, loses the choice. It is never moved to another server.
	if group.Selected != 0 {
		if r, ok := group.Record(group.Selected); !ok || !r.Check().Available() {
			group.Selected = 0
			report.SelectionLost = true
		}
	}
	return report, u.Store.Save(ctx, state)
}

// ErrOwnGroup: «Мои серверы» is no subscription; it is never fetched.
var ErrOwnGroup = errors.New("subscription: the own servers are not a subscription")

// ErrNotServers: the plan holds no servers for «Мои серверы».
var ErrNotServers = errors.New("subscription: the plan holds no servers")

// OwnGroupName is the name «Мои серверы» gets when the first server is added.
const OwnGroupName = "Мои серверы"

// AddServers stores the servers of a confirmed PlanServers plan in «Мои серверы» and returns the group and one record
// ID per entry, in the plan's order. The group is made with the first server. A server already there (same content,
// any name) is not added twice: its ID is returned. Entries that cannot run are kept with their reason, as in a
// subscription, so the list says why.
func (u *Updater) AddServers(ctx context.Context, plan Plan) (int64, []int64, error) {
	if plan.Kind != PlanServers || len(plan.Entries) == 0 {
		return 0, nil, ErrNotServers
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	state, err := u.Store.Load(ctx)
	if err != nil {
		return 0, nil, err
	}
	group := state.OwnGroup()
	if group == nil {
		state.Groups = append(state.Groups, Group{ID: state.allocate(), Name: OwnGroupName, Own: true})
		group = &state.Groups[len(state.Groups)-1]
	}
	known := map[string]int64{}
	for _, r := range group.Records {
		if _, seen := known[contentKey(r.Entry)]; !seen {
			known[contentKey(r.Entry)] = r.ID
		}
	}
	ids := make([]int64, 0, len(plan.Entries))
	for _, e := range plan.Entries {
		key := contentKey(e)
		if id, dup := known[key]; dup {
			ids = append(ids, id)
			continue
		}
		id := state.allocate()
		group.Records = append(group.Records, Record{ID: id, Entry: e})
		known[key] = id
		ids = append(ids, id)
	}
	group.UpdatedAt = u.now()
	return group.ID, ids, u.Store.Save(ctx, state)
}

// RemoveServer deletes one record of «Мои серверы». A choice of it is cleared. Records of a subscription go with its
// updates, not one by one.
func (u *Updater) RemoveServer(ctx context.Context, recordID int64) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	state, err := u.Store.Load(ctx)
	if err != nil {
		return err
	}
	group := state.OwnGroup()
	if group == nil {
		return ErrNoGroup
	}
	for i, r := range group.Records {
		if r.ID == recordID {
			group.Records = append(group.Records[:i], group.Records[i+1:]...)
			if group.Selected == recordID {
				group.Selected = 0
			}
			return u.Store.Save(ctx, state)
		}
	}
	return ErrNoServer
}

// Select chooses a record of a group, a subscription or «Мои серверы». Only a record whose plan launchplan builds now
// (Check) can be chosen; the error says why another cannot.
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
	if !ok {
		return ErrNoServer
	}
	if err := record.Check().err(); err != nil {
		return err
	}
	group.Selected = recordID
	return u.Store.Save(ctx, state)
}
