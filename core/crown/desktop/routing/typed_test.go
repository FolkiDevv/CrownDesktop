package routing

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/subscription"
)

const typedUUID = "6c2b2d3e-1f4a-4b5c-8d9e-0a1b2c3d4e5f"

// Synthetic servers on private addresses with invented secrets.
var typedLinks = map[string]string{
	"vless":   "vless://" + typedUUID + "@10.7.0.1:443?security=tls&sni=v.test#DE VLESS",
	"vlessWL": "vless://" + typedUUID + "@10.7.0.2:443?security=tls&sni=w.test#DE WL",
	"same":    "vless://" + typedUUID + "@10.7.0.1:443?security=tls&sni=v.test#DE VLESS copy",
	"trojan":  "trojan://s3cret@10.7.0.3:443?sni=t.test#NL Trojan",
	"ss":      "ss://aes-128-gcm:s3cret@10.7.0.4:8388#DE SS",
	"ech":     "vless://" + typedUUID + "@10.7.0.5:443?security=tls&sni=e.test&ech=s3cret#DE ECH",
	"anytls":  "anytls://s3cret@10.7.0.6:443#AnyTLS",
	"expired": "trojan://x@0.0.0.0:1#Подписка истекла",
	"socks":   "socks5://u:s3cret@10.7.1.1:1080#Own SOCKS",
	"hy2":     "hy2://s3cret@10.7.1.2:443?sni=h.test#Own HY2",
}

func typedRecords(t *testing.T, start int64, names ...string) []subscription.Record {
	t.Helper()
	var entries []subscription.Entry
	for _, n := range names {
		entries = append(entries, subscription.ParseBody([]byte(typedLinks[n]))...)
	}
	if len(entries) != len(names) {
		t.Fatalf("parsed %d of %d", len(entries), len(names))
	}
	return subscription.Reconcile(nil, entries, func() int64 { start++; return start }).Records
}

func countryOf(name string) string {
	code, _, _ := strings.Cut(name, " ")
	if len(code) == 2 {
		return code
	}
	return ""
}

func typedState(t *testing.T) subscription.State {
	return subscription.State{Groups: []subscription.Group{
		{ID: 10, Name: "Sub", Records: typedRecords(t, 10, "vless", "vlessWL", "same", "trojan", "ss", "ech", "anytls", "expired")},
		{ID: 20, Name: subscription.OwnGroupName, Own: true, Records: typedRecords(t, 20, "socks", "hy2")},
	}}
}

func ids(list []Server) []int64 {
	var out []int64
	for _, s := range list {
		out = append(out, s.ID)
	}
	return out
}

func TestCatalogTypedOwnAndAvailability(t *testing.T) {
	c := CatalogFrom(typedState(t), CatalogOptions{WLKeywords: []string{"WL"}, CountryOf: countryOf})
	if got := ids(c.Subscriptions); !slices.Equal(got, []int64{11, 12, 13, 14, 15}) {
		t.Fatalf("subscriptions %v", got)
	}
	if got := ids(c.Own); !slices.Equal(got, []int64{21, 22}) {
		t.Fatalf("own %v", got)
	}
	types := map[int64]string{}
	for _, s := range append(slices.Clone(c.Subscriptions), c.Own...) {
		types[s.ID] = s.Type
		if s.Key == "" || s.Reason != "" {
			t.Errorf("%d: %+v", s.ID, s)
		}
	}
	if types[11] != "vless" || types[14] != "trojan" || types[15] != "shadowsocks" || types[21] != "socks" || types[22] != "hysteria" {
		t.Errorf("types %v", types)
	}
	want := map[int64]string{16: subscription.ReasonOption, 17: subscription.ReasonProtocol, 18: subscription.ReasonPlaceholder}
	if len(c.Unavailable) != len(want) {
		t.Fatalf("unavailable %+v", c.Unavailable)
	}
	for _, s := range c.Unavailable {
		if want[s.ID] != s.Reason || s.Key != "" {
			t.Errorf("unavailable %d: %+v", s.ID, s)
		}
		if strings.Contains(s.Detail, "s3cret") {
			t.Errorf("%d: secret in detail", s.ID)
		}
	}
	if s, ok := c.FindUnavailable(16); !ok || s.Detail != "ech" {
		t.Errorf("ech detail %+v", s)
	}
	if _, ok := c.Find(16); ok {
		t.Error("an unavailable server is found as runnable")
	}

	// The copy of the VLESS server (13) runs if chosen, but is no second member of any selector.
	auto, wl, ok := AutoSpecs(c)
	if !ok || !slices.EqualFunc(auto.Tiers, [][]int64{{11, 14, 15}, {12}}, slices.Equal[[]int64]) {
		t.Fatalf("auto %v", auto.Tiers)
	}
	if !slices.EqualFunc(wl.Tiers, [][]int64{{12}, {11, 14, 15}}, slices.Equal[[]int64]) {
		t.Fatalf("whitelist %v", wl.Tiers)
	}
	if spec, ok := CountrySpec(c, 10, "DE"); !ok || !slices.Equal(spec.Members(), []int64{11, 12, 15}) {
		t.Fatalf("country %v", spec.Members())
	}
	if r := Resolve(ServerChoice(13), c); r.Lost != LossNone {
		t.Fatalf("a duplicate cannot be chosen: %+v", r)
	}

	// Without subscription servers «Авто» runs the own typed servers.
	ownOnly := CatalogFrom(subscription.State{Groups: typedState(t).Groups[1:]}, CatalogOptions{})
	if auto, _, ok := AutoSpecs(ownOnly); !ok || !slices.Equal(auto.Members(), []int64{21, 22}) {
		t.Fatalf("own auto %v", auto.Members())
	}
	// The coordinator's OwnGroup option still names the own group of a state without the flag.
	plain := typedState(t)
	plain.Groups[1].Own = false
	if c := CatalogFrom(plain, CatalogOptions{OwnGroup: 20}); !slices.Equal(ids(c.Own), []int64{21, 22}) {
		t.Fatalf("own by option %v", ids(c.Own))
	}
}

// The catalog of a state read back from disk is the catalog of the state that was written; a record edited on disk
// so that it no longer matches its text stops running.
func TestCatalogFromDisk(t *testing.T) {
	state := typedState(t)
	opts := CatalogOptions{WLKeywords: []string{"WL"}, CountryOf: countryOf}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var back subscription.State
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	before, after := CatalogFrom(state, opts), CatalogFrom(back, opts)
	if !slices.Equal(before.Subscriptions, after.Subscriptions) || !slices.Equal(before.Own, after.Own) ||
		!slices.Equal(before.Unavailable, after.Unavailable) {
		t.Fatal("the catalog changed on disk")
	}
	// The record's address is moved on disk, as a hand edit would: the text still names the old server.
	edited := strings.Replace(string(data), `"address":"10.7.0.3:443"`, `"address":"10.9.9.9:443"`, 1)
	if edited == string(data) {
		t.Fatal("no address to edit")
	}
	var tampered subscription.State
	if err := json.Unmarshal([]byte(edited), &tampered); err != nil {
		t.Fatal(err)
	}
	c := CatalogFrom(tampered, opts)
	if s, ok := c.FindUnavailable(14); !ok || s.Reason != subscription.ReasonStale {
		t.Fatalf("tampered record: %+v %v", s, ok)
	}
	if r := Resolve(ServerChoice(14), c); r.Lost != LossServerUnavailable || r.Effective != AutoChoice() {
		t.Fatalf("tampered choice: %+v", r)
	}
}

// A chosen server that comes back under its ID with an option Crown refuses is reported and «Авто» runs; once it runs
// again it is chosen again. Choosing an unavailable server is refused, and nothing runs direct.
func TestChoiceOfUnavailableServer(t *testing.T) {
	ctx := context.Background()
	opts := CatalogOptions{CountryOf: countryOf}
	state := typedState(t)
	store := &memState{}
	svc, err := NewService(ctx, store, newProfiles(), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.UpdateCatalog(CatalogFrom(state, opts)); err != nil {
		t.Fatal(err)
	}
	if err := svc.Choose(ctx, ServerChoice(14), false); err != nil {
		t.Fatal(err)
	}
	saves := store.saves
	if err := svc.Choose(ctx, ServerChoice(16), false); !errors.Is(err, ErrServerUnavailable) {
		t.Fatalf("unavailable chosen: %v", err)
	}
	if err := svc.Choose(ctx, ServerChoice(999), false); !errors.Is(err, ErrServerGone) {
		t.Fatalf("missing chosen: %v", err)
	}
	if store.saves != saves || ParseChoice(store.state.Choice) != ServerChoice(14) {
		t.Fatal("a refused choice was stored")
	}

	// The provider adds ECH to the chosen Trojan server: same address, the ID stays, it cannot run.
	next := 100
	incoming := []subscription.Entry{}
	for _, r := range state.Groups[0].Records {
		e := r.Entry
		if r.ID == 14 {
			e = subscription.ParseBody([]byte(strings.Replace(typedLinks["trojan"], "#", "&ech=x#", 1)))[0]
		}
		incoming = append(incoming, e)
	}
	result := subscription.Reconcile(state.Groups[0].Records, incoming, func() int64 { next++; return int64(next) })
	if result.Records[3].ID != 14 {
		t.Fatalf("the trojan record got id %d", result.Records[3].ID)
	}
	changed := state
	changed.Groups = slices.Clone(state.Groups)
	changed.Groups[0].Records = result.Records
	if err := svc.UpdateCatalog(CatalogFrom(changed, opts)); err != nil {
		t.Fatal(err)
	}
	snap := svc.Snapshot()
	if snap.Choice.Lost != LossServerUnavailable || snap.Choice.Stored != ServerChoice(14) || snap.Choice.Effective != AutoChoice() {
		t.Fatalf("snapshot %+v", snap.Choice)
	}
	target, err := svc.PrepareTarget(ctx)
	if err != nil || target.Profile == 14 || target.Profile == 0 {
		t.Fatalf("target %+v %v", target, err)
	}
	if err := svc.UpdateCatalog(CatalogFrom(state, opts)); err != nil {
		t.Fatal(err)
	}
	if snap := svc.Snapshot(); snap.Choice.Lost != LossNone || snap.Choice.Effective != ServerChoice(14) {
		t.Fatalf("back: %+v", snap.Choice)
	}

	// Only records that cannot run: no target, never a direct connection.
	none := subscription.State{Groups: []subscription.Group{{ID: 10, Records: typedRecords(t, 50, "ech", "anytls", "expired")}}}
	empty, err := NewService(ctx, &memState{}, newProfiles(), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := empty.UpdateCatalog(CatalogFrom(none, opts)); err != nil {
		t.Fatal(err)
	}
	if _, err := empty.PrepareTarget(ctx); !errors.Is(err, ErrNoTarget) {
		t.Fatalf("no server: %v", err)
	}
}
