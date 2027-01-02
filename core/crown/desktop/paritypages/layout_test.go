package paritypages

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/routing"
)

func handles(rows []string) func(int) string {
	return func(i int) string { return rows[i] }
}

func TestSectionMembership(t *testing.T) {
	c := routing.Catalog{
		Subscriptions: []routing.Server{
			{Group: 22, ID: 1, Country: "DE", Name: "private-name", Key: "private-key"},
			{Group: 22, ID: 2},
			{Group: 22, ID: 3, Country: "DE", Name: "Z"},
			{Group: 66, ID: 4, Country: "DE"},
			{Group: 66, ID: 5, Whitelist: true},
		},
		Own:         []routing.Server{{ID: 6}, {ID: 7, Whitelist: true}},
		Unavailable: []routing.Server{{ID: 8, Name: "private-record"}},
	}
	ids := map[string]int64{"a": 1, "b": 2, "c": 3, "d": 4, "e": 5, "f": 6, "g": 7}
	groups := map[int64]string{22: "same", 66: "same"}
	choices := map[string]routing.Choice{"DE1": routing.CountryChoice(22, "DE"), "DE2": routing.CountryChoice(66, "DE"), "all": routing.AutoChoice()}
	rows := []string{"all", "DE1", "DE2", "a", "b", "c", "d", "e", "f", "g", "disabled"}
	layout, indexed := Layout(c, groups, ids, choices, len(rows), handles(rows))
	got, _ := json.Marshal(layout)
	const want = `[{"kind":"subscription","name":"same","countries":[{"code":"DE","selector":"DE1","members":["a","c"]},{"code":"","members":["b"]}]},{"whitelist":1,"kind":"subscription","name":"same","countries":[{"code":"DE","selector":"DE2","members":["d"]}]},{"kind":"own","members":["f"]},{"kind":"whitelist","members":["e","g"]}]`
	if string(got) != want || indexed != nil {
		t.Fatalf("unexpected layout %s", got)
	}
	groups[22] = strings.Repeat("x", layoutBudget)
	if s, i := Layout(c, groups, ids, choices, len(rows), handles(rows)); s != nil || i != nil {
		t.Fatal("unbounded final packet")
	}
	ids["a"] = 7
	if s, i := Layout(c, nil, ids, choices, len(rows), handles(rows)); s != nil || i != nil {
		t.Fatal("ambiguous handles")
	}
}

func TestIndexedSections(t *testing.T) {
	c := routing.Catalog{
		Subscriptions: []routing.Server{
			{Group: 41, ID: 11, Country: "DE", Name: "Node 10", Key: "internal-key"},
			{Group: 41, ID: 12, Country: "DE", Name: "Node 2"},
			{Group: 41, ID: 13, Whitelist: true, Name: "Z"},
			{Group: 42, ID: 14, Name: "private-name"},
		},
		Own:         []routing.Server{{ID: 15}, {ID: 16, Whitelist: true, Name: "A"}},
		Unavailable: []routing.Server{{ID: 17}},
	}
	groups := map[int64]string{41: "same", 42: "same"}
	ids := map[string]int64{"a": 11, "b": 12, "c": 13, "d": 14, "e": 15, "f": 16}
	choices := map[string]routing.Choice{"auto": routing.AutoChoice(), "sel": routing.CountryChoice(41, "DE")}
	rows := []string{"e", "auto", "sel", "a", "missing", "d", "b", "c", "f"}
	sections, compact := Layout(c, groups, ids, choices, len(rows), handles(rows))
	if len(sections) != 4 || compact != nil || !slices.Equal(sections[0].Countries[0].Members, []string{"b", "a"}) {
		t.Fatal("small layout must keep its original handles and natural order")
	}
	sections[0].Plan = map[string]string{"card": "first"}
	sections[1].Plan = map[string]string{"card": "second"}
	compact = Indexed(sections, len(rows), handles(rows))
	got, err := json.Marshal(compact)
	const want = `[{"plan":{"card":"first"},"whitelist":1,"kind":"subscription","name":"same","countries":[{"code":"DE","selector":"sel","members":[6,3]}]},{"plan":{"card":"second"},"kind":"subscription","name":"same","countries":[{"code":"","members":[5]}]},{"kind":"own","members":[0]},{"kind":"whitelist","members":[8,7]}]`
	if err != nil || string(got) != want || compact[0].Group != 41 || compact[1].Group != 42 {
		t.Fatal("incorrect compact order, member position, selector or plan")
	}
	if !slices.Equal(sections[0].Countries[0].Members, []string{"b", "a"}) || rows[6] != "b" {
		t.Fatal("conversion mutated the original layout or flat list")
	}
}

func TestIndexedCatalog1002(t *testing.T) {
	checkIndexedCatalog(t, 1002)
}

func TestIndexedCatalog2002(t *testing.T) {
	checkIndexedCatalog(t, 2002)
}

func checkIndexedCatalog(t *testing.T, n int) {
	t.Helper()
	const group = 71
	c := routing.Catalog{}
	ids := make(map[string]int64, n)
	rows := []string{"auto", "sel", "unavailable"}
	choices := map[string]routing.Choice{"auto": routing.AutoChoice(), "sel": routing.CountryChoice(group, "DE")}
	for i := n; i > 0; i-- {
		key := fmt.Sprintf("%016x", i)
		rows = append(rows, key)
		ids[key] = int64(i)
		c.Subscriptions = append(c.Subscriptions, routing.Server{
			Group: group, ID: int64(i), Country: "DE", Name: fmt.Sprintf("Node %d", i),
		})
	}
	groups := map[int64]string{group: "Alpine"}
	check := func() {
		t.Helper()
		sections, compact := Layout(c, groups, ids, choices, len(rows), handles(rows))
		if sections != nil || len(compact) != 1 || compact[0].Group != group || len(compact[0].Countries) != 1 {
			t.Fatal("large subscription lost its grouping")
		}
		country := compact[0].Countries[0]
		if country.Selector != "sel" || len(country.Members) != n {
			t.Fatal("missing country selector or members")
		}
		for i, index := range country.Members {
			if index != n+2-i || ids[rows[index]] != int64(i+1) {
				t.Fatal("member references another row")
			}
		}
		raw, err := json.Marshal(compact)
		if err != nil || len(raw) > layoutBudget || strings.Contains(string(raw), "Node") {
			t.Fatal("oversized or unsanitized layout")
		}
	}
	check()
	for len(rows) < MaxRows {
		rows = append(rows, fmt.Sprintf("disabled-%d", len(rows)))
	}
	check()
	overflow := append(rows, "overflow")
	if s, i := Layout(c, groups, ids, choices, len(overflow), handles(overflow)); s != nil || i != nil {
		t.Fatal("flat row limit ignored")
	}
	groups[group] = strings.Repeat("x", layoutBudget)
	if s, i := Layout(c, groups, ids, choices, len(rows), handles(rows)); s != nil || i != nil {
		t.Fatal("layout byte limit ignored")
	}
}

func TestIndexedInvalidReferences(t *testing.T) {
	c := routing.Catalog{Subscriptions: []routing.Server{{ID: 1, Group: 2, Country: "DE"}}}
	ids := map[string]int64{"member": 1}
	choices := map[string]routing.Choice{"sel": routing.CountryChoice(2, "DE")}
	rows := []string{"member", "sel", "second"}
	sections, _ := Layout(c, nil, ids, choices, len(rows), handles(rows))
	if len(sections) != 1 {
		t.Fatal("missing initial layout")
	}
	for _, rows := range [][]string{
		{"member", "member", "sel"}, {"member", "sel", ""}, {"member", "other"}, {"sel", "other"},
	} {
		s, i := Layout(c, nil, ids, choices, len(rows), handles(rows))
		if s != nil || i != nil || Indexed(sections, len(rows), handles(rows)) != nil {
			t.Fatal("bad flat references survived")
		}
	}
	choices["second"] = choices["sel"]
	if s, i := Layout(c, nil, ids, choices, len(rows), handles(rows)); s != nil || i != nil {
		t.Fatal("ambiguous selector")
	}
	sections = append(sections, Section{Kind: "own", Members: []string{"member"}})
	if Indexed(sections, len(rows), handles(rows)) != nil {
		t.Fatal("same member used twice")
	}
}

func TestNaturalOrder(t *testing.T) {
	for _, pair := range [][2]string{{"🇩🇪 Germany 2", "Germany 10"}, {"server 10", "Server 101"}, {"Москва 09", "Москва 11"}, {"EU 0", "EU 1"}, {"9", "123456789012345678901234567890"}} {
		if compareNames(sortName(pair[0]), sortName(pair[1])) >= 0 {
			t.Errorf("unexpected order of %q", pair)
		}
	}
	if compareNames("0012", "12") != 0 {
		t.Fatal("leading zeroes changed order")
	}
}
