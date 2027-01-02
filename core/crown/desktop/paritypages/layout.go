// Package paritypages describes the presentation order of a committed catalog.
// Only presentation data and the same opaque handles as the flat list cross
// the pipe. A layout cannot grant permission to select or connect.
package paritypages

import (
	"cmp"
	"encoding/json"
	"slices"

	"ThroneCore/crown/desktop/routing"
)

type Section = section[string]
type Country = country[string]
type IndexedSection = section[int]

type section[T string | int] struct {
	// The coordinator joins the sanitized quota by ID before encoding.
	Group     int64        `json:"-"`
	Plan      any          `json:"plan,omitempty"`
	Whitelist int          `json:"whitelist,omitempty"`
	Kind      string       `json:"kind"`
	Name      string       `json:"name,omitempty"`
	Countries []country[T] `json:"countries,omitempty"`
	Members   []T          `json:"members,omitempty"`
}

type country[T string | int] struct {
	Code     string `json:"code"`
	Selector string `json:"selector,omitempty"`
	Members  []T    `json:"members"`
}

const layoutBudget = 16 << 10

// MaxRows includes Auto, country selectors and unavailable records, as in the renderer.
const MaxRows = 2048

func fits(sections any) bool {
	raw, err := json.Marshal(sections)
	return err == nil && len(raw) <= layoutBudget
}

// Layout follows ServerList::Build. groups already contains display names
// from profileRows. Never derive new handles, or copy raw subscription fields.
// Prefer the original handles. Only member references may become offsets in
// the current flat list. Return no decoration for ambiguous or oversized lists.
func Layout(servers routing.Catalog, groups map[int64]string, ids map[string]int64, choices map[string]routing.Choice, rows int, handle func(int) string) ([]Section, []IndexedSection) {
	if len(ids) == 0 || len(ids)+len(choices) > rows || rows > MaxRows || handle == nil {
		return nil, nil
	}
	// Reuse the name map for reference validation. Small lists don't
	// allocate an index or copy the flat list.
	names := make(map[string]string, rows)
	for i := range rows {
		id := handle(i)
		if _, duplicate := names[id]; duplicate || id == "" {
			return nil, nil
		}
		names[id] = ""
	}
	sections := ordered(servers, groups, ids, choices, names)
	if len(ids) <= layoutBudget/19 && fits(sections) {
		return sections, nil
	}
	return nil, Indexed(sections, rows, handle)
}

// Indexed retries a full packet without reordering members or recomputing plans.
func Indexed(sections []Section, rows int, handle func(int) string) []IndexedSection {
	if len(sections) == 0 || rows <= 0 || rows > MaxRows || len(sections) > rows+1 || handle == nil {
		return nil
	}
	pos := make(map[string]int, rows)
	for i := range rows {
		id := handle(i)
		if _, duplicate := pos[id]; duplicate || id == "" {
			return nil
		}
		pos[id] = i
	}
	consume := func(ids []string) ([]int, bool) {
		if len(ids) > len(pos) {
			return nil, false
		}
		out := make([]int, len(ids))
		for i, id := range ids {
			n, ok := pos[id]
			if !ok {
				return nil, false
			}
			out[i] = n
			delete(pos, id)
		}
		return out, true
	}
	out := make([]IndexedSection, len(sections))
	for i, s := range sections {
		members, ok := consume(s.Members)
		if !ok {
			return nil
		}
		x := IndexedSection{Group: s.Group, Plan: s.Plan, Whitelist: s.Whitelist, Kind: s.Kind, Name: s.Name, Members: members}
		for _, c := range s.Countries {
			if c.Selector != "" {
				if _, ok := pos[c.Selector]; !ok {
					return nil
				}
				delete(pos, c.Selector)
			}
			members, ok := consume(c.Members)
			if !ok || len(members) == 0 {
				return nil
			}
			x.Countries = append(x.Countries, country[int]{Code: c.Code, Selector: c.Selector, Members: members})
		}
		out[i] = x
	}
	if !fits(out) {
		return nil
	}
	return out
}

func ordered(servers routing.Catalog, groups map[int64]string, ids map[string]int64, choices map[string]routing.Choice, names map[string]string) []Section {
	count := len(servers.Subscriptions) + len(servers.Own)
	if count == 0 || count != len(ids) || count > MaxRows {
		return nil
	}
	keys := make(map[int64]string, count)
	for key, id := range ids {
		if _, found := names[key]; !found || id <= 0 || keys[id] != "" {
			return nil
		}
		keys[id] = key
	}
	selectors := make(map[routing.Choice]string)
	for key, c := range choices {
		if _, found := names[key]; !found || ids[key] != 0 || selectors[c] != "" || c != routing.AutoChoice() && c.Kind != routing.ChoiceCountry {
			return nil
		}
		selectors[c] = key
	}

	compare := func(a, b string) int {
		if result := compareNames(names[a], names[b]); result != 0 {
			return result
		}
		return cmp.Compare(ids[a], ids[b])
	}
	var sections []Section
	byGroup := make(map[int64]int)
	byCountry := make(map[routing.Choice]int)
	mine := Section{Kind: "own"}
	whitelist := Section{Kind: "whitelist"}
	for _, s := range servers.Subscriptions {
		key := keys[s.ID]
		if key == "" {
			return nil
		}
		delete(keys, s.ID)
		names[key] = sortName(s.Name)
		index, found := byGroup[s.Group]
		if !found {
			index = len(sections)
			byGroup[s.Group] = index
			sections = append(sections, Section{Kind: "subscription", Group: s.Group, Name: groups[s.Group]})
		}
		if s.Whitelist {
			sections[index].Whitelist++
			whitelist.Members = append(whitelist.Members, key)
			continue
		}
		section := &sections[index]
		choice := routing.CountryChoice(s.Group, s.Country)
		row, found := byCountry[choice]
		if !found {
			row = len(section.Countries)
			byCountry[choice] = row
			section.Countries = append(section.Countries, Country{Code: s.Country, Selector: selectors[choice]})
		}
		country := &section.Countries[row]
		country.Members = append(country.Members, key)
	}
	for _, s := range servers.Own {
		key := keys[s.ID]
		if key == "" {
			return nil
		}
		delete(keys, s.ID)
		names[key] = sortName(s.Name)
		target := &mine
		if s.Whitelist {
			target = &whitelist
		}
		target.Members = append(target.Members, key)
	}
	if len(mine.Members) > 0 {
		sections = append(sections, mine)
	}
	if len(whitelist.Members) > 0 {
		sections = append(sections, whitelist)
	}
	for _, section := range sections {
		slices.SortFunc(section.Members, compare)
		for _, country := range section.Countries {
			slices.SortFunc(country.Members, compare)
		}
	}
	return sections
}
