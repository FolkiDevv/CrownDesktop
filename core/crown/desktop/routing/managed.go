package routing

import (
	"errors"
	"slices"
)

// Keys of the managed profiles, as Qt keeps them in CrownSettings "managed_profiles".
const (
	KeyAuto          = "servers.auto"
	KeyAutoWhitelist = "servers.auto_whitelist"
	KeyCountry       = "servers.country"
)

// SelectorType is the type of Crown's managed auto-selectors (ADR 0013); local Throne groups keep "auto-selector".
const SelectorType = "crown-auto-selector"

// SelectorSpec is the definition of a managed auto-selector that Crown owns: its name and its members by tier. Fields
// the spec does not own stay as the user set them.
type SelectorSpec struct {
	Key  string
	Name string
	// Tiers are member IDs, the first tier tried first; the last one is the implicit tier of «Авто».
	Tiers [][]int64
}

// Members are every member in tier order.
func (s SelectorSpec) Members() []int64 {
	var out []int64
	for _, t := range s.Tiers {
		out = append(out, t...)
	}
	return out
}

func (s SelectorSpec) equal(o SelectorSpec) bool {
	return s.Name == o.Name && slices.EqualFunc(s.Tiers, o.Tiers, slices.Equal[[]int64])
}

// Profile is a stored profile as the managed registry sees it.
type Profile struct {
	ID    int64
	Group int64
	Type  string
	Spec  SelectorSpec
}

// Profiles is the profile store of the coordinator (#299). Main owner only.
type Profiles interface {
	Get(id int64) (Profile, bool)
	// Add stores a new profile in group and returns its ID.
	Add(p Profile) (int64, error)
	Save(p Profile) error
	// AddGroup makes the service group «Crown · служебная» and returns its ID.
	AddGroup(name string) (int64, error)
	GroupExists(id int64) bool
}

// ServiceGroupName is the name of the service group that the simple interface hides.
const ServiceGroupName = "Crown · служебная"

// ManagedEntry is what the registry remembers of one key.
type ManagedEntry struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

// Registry is Crown::Managed: profiles under stable keys in one service group. It is part of the persisted State.
type Registry struct {
	Group    int64                   `json:"group"`
	Profiles map[string]ManagedEntry `json:"profiles"`
}

// ErrNoServers is returned when «Авто» has nothing to run.
var ErrNoServers = errors.New("routing: no servers")

// Ensured is the outcome of Ensure.
type Ensured struct {
	ID int64
	// Changed: the stored definition is new (made, or put back). A running copy runs the old one until restarted.
	Changed bool
}

func (r *Registry) serviceGroup(store Profiles) (int64, error) {
	if r.Group > 0 && store.GroupExists(r.Group) {
		return r.Group, nil
	}
	id, err := store.AddGroup(ServiceGroupName)
	if err != nil {
		return 0, err
	}
	r.Group = id
	return id, nil
}

// StoredID is the profile under key while it is still Crown's (in the service group, of its type), else 0. Changes
// nothing.
func (r *Registry) StoredID(store Profiles, key string) int64 {
	e, ok := r.Profiles[key]
	if !ok || r.Group <= 0 || !store.GroupExists(r.Group) {
		return 0
	}
	p, ok := store.Get(e.ID)
	if !ok || p.Group != r.Group || p.Type != e.Type {
		return 0
	}
	return e.ID
}

// IsManaged reports whether id is one of the stored managed profiles.
func (r *Registry) IsManaged(id int64) bool {
	for _, e := range r.Profiles {
		if e.ID == id {
			return true
		}
	}
	return false
}

// Ensure is Crown::Managed::Ensure: finds the profile, makes a new one when it was deleted, moved out of the service
// group or retyped (a moved one stays the user's), and puts the definition back when it was edited. runningID is never
// touched: the core runs it, so its change waits for the next connection.
func (r *Registry) Ensure(store Profiles, spec SelectorSpec, runningID int64) (Ensured, error) {
	group, err := r.serviceGroup(store)
	if err != nil {
		return Ensured{}, err
	}
	if e, ok := r.Profiles[spec.Key]; ok && e.Type == SelectorType {
		if p, ok := store.Get(e.ID); ok && p.Group == group && p.Type == SelectorType {
			if p.Spec.equal(spec) || p.ID == runningID {
				return Ensured{ID: p.ID}, nil
			}
			p.Spec = spec
			if err := store.Save(p); err != nil {
				return Ensured{}, err
			}
			return Ensured{ID: p.ID, Changed: true}, nil
		}
	}
	id, err := store.Add(Profile{Group: group, Type: SelectorType, Spec: spec})
	if err != nil {
		return Ensured{}, err
	}
	if r.Profiles == nil {
		r.Profiles = map[string]ManagedEntry{}
	}
	r.Profiles[spec.Key] = ManagedEntry{ID: id, Type: SelectorType}
	return Ensured{ID: id, Changed: true}, nil
}

// AutoSpecs are the two managed «Авто» of ServerChoice::ensureAutoPair: «Авто» runs the ordinary servers of every
// subscription first and the servers for whitelists as its last tier; «Авто · белые списки» (#32) the other way
// round. Without any subscription server both run the own servers. ok is false when there is nothing to run. The same
// server listed twice (the same Key, in one subscription or in two) is a member once, under its first ID.
func AutoSpecs(c Catalog) (auto, whitelist SelectorSpec, ok bool) {
	pool := c.Subscriptions
	if len(pool) == 0 {
		pool = c.Own
	}
	var ordinary, wl []int64
	for _, s := range distinct(pool) {
		if s.Whitelist {
			wl = append(wl, s.ID)
		} else {
			ordinary = append(ordinary, s.ID)
		}
	}
	if len(ordinary)+len(wl) == 0 {
		return SelectorSpec{}, SelectorSpec{}, false
	}
	auto = SelectorSpec{Key: KeyAuto, Name: "Crown · Авто", Tiers: nonEmpty(ordinary, wl)}
	whitelist = SelectorSpec{Key: KeyAutoWhitelist, Name: "Crown · Авто · белые списки", Tiers: nonEmpty(wl, ordinary)}
	return auto, whitelist, true
}

// CountrySpec is the managed selector of a country: the servers of that subscription in that country, each server once.
func CountrySpec(c Catalog, group int64, code string) (SelectorSpec, bool) {
	var ids []int64
	for _, s := range distinct(c.Country(group, code)) {
		ids = append(ids, s.ID)
	}
	if len(ids) == 0 {
		return SelectorSpec{}, false
	}
	return SelectorSpec{Key: KeyCountry, Name: "Crown · " + code, Tiers: [][]int64{ids}}, true
}

// distinct drops the later copies of a server: a selector that held one server twice would weigh it twice in its
// checks and in the Опыт. A server without a Key (a catalog built by hand) is kept.
func distinct(list []Server) []Server {
	seen := map[string]bool{}
	out := make([]Server, 0, len(list))
	for _, s := range list {
		if s.Key != "" {
			if seen[s.Key] {
				continue
			}
			seen[s.Key] = true
		}
		out = append(out, s)
	}
	return out
}

func nonEmpty(tiers ...[]int64) [][]int64 {
	var out [][]int64
	for _, t := range tiers {
		if len(t) > 0 {
			out = append(out, t)
		}
	}
	return out
}
