package subscription

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/launchplan"
)

// One record of every approved type, as links and as document records. Addresses are private, secrets invented.
var approvedLines = map[string]string{
	"shadowsocks": "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:s3cret-ss")) + "@10.6.0.1:8388#SS",
	"socks":       "socks5://user:s3cret-socks@10.6.0.2:1080#SOCKS",
	"http":        "https://user:s3cret-http@10.6.0.3:8443?sni=h.test#HTTPS",
	"trojan":      "trojan://s3cret-trojan@10.6.0.4:443?sni=t.test&type=ws&path=%2Fws&host=t.test#Trojan",
	"vless":       "vless://" + testUUID + "@10.6.0.5:443?security=tls&sni=v.test&type=grpc&serviceName=g#VLESS",
	"vmess":       "vmess://" + testUUID + "@10.6.0.6:443?encryption=auto&security=tls&sni=m.test#VMess",
	"hysteria":    "hy2://s3cret-hy2@10.6.0.7:443?sni=y.test&obfs=salamander&obfs-password=s3cret-obfs#HY2",
	"tuic":        "tuic://" + testUUID + ":s3cret-tuic@10.6.0.8:443?sni=u.test&congestion_control=bbr#TUIC",
}

var approvedDocuments = []string{
	"proxies:\n  - {name: Clash VLESS, type: vless, server: 10.6.1.1, port: 443, uuid: " + testUUID +
		", tls: true, servername: c.test}\n  - {name: Clash SS, type: ss, server: 10.6.1.2, port: 8388, cipher: aes-128-gcm, password: s3cret-cl}\n",
	`{"outbounds":[{"type":"trojan","tag":"SB Trojan","server":"10.6.2.1","server_port":443,"password":"s3cret-sb",` +
		`"tls":{"enabled":true,"server_name":"sb.test"}},{"type":"direct","tag":"direct"}]}`,
}

func approvedEntries(t *testing.T) []Entry {
	t.Helper()
	var entries []Entry
	for _, line := range approvedLines {
		entries = append(entries, ParseBody([]byte(line))...)
	}
	for _, doc := range approvedDocuments {
		entries = append(entries, ParseBody([]byte(doc))...)
	}
	if len(entries) != len(approvedLines)+3 {
		t.Fatalf("%d entries", len(entries))
	}
	return entries
}

// Every approved type runs, and the plan of a record read back from disk is the plan of the entry that was parsed:
// the same bytes, one proxy outbound as the final, nothing direct.
func TestCheckApprovedTypesAndPlanParity(t *testing.T) {
	settings := launchplan.Settings{LocalPort: 20808}
	for _, e := range approvedEntries(t) {
		a := e.Check()
		if !a.Available() || a.Type != e.Type || len(a.Key) != 24 {
			t.Fatalf("%s %q: %+v", e.Scheme, e.Name, a)
		}
		fresh, err := e.Plan(settings)
		if err != nil {
			t.Fatalf("%s: %v", e.Name, err)
		}
		data, err := json.Marshal(Record{ID: 7, Entry: e})
		if err != nil {
			t.Fatal(err)
		}
		var back Record
		if err := json.Unmarshal(data, &back); err != nil {
			t.Fatal(err)
		}
		stored, err := back.Plan(settings)
		if err != nil || !bytes.Equal(fresh, stored) {
			t.Fatalf("%s: the stored record plans otherwise: %v", e.Name, err)
		}
		if back.Check().Key != a.Key {
			t.Errorf("%s: the key changed on disk", e.Name)
		}
		server, err := back.LaunchServer()
		if err != nil {
			t.Fatal(err)
		}
		direct, err := launchplan.Plan(server, settings)
		if err != nil || !bytes.Equal(direct, fresh) {
			t.Errorf("%s: LaunchServer plans otherwise: %v", e.Name, err)
		}
		var plan struct {
			Outbounds []struct{ Type, Tag string } `json:"outbounds"`
			Route     struct{ Final string }       `json:"route"`
		}
		if err := json.Unmarshal(fresh, &plan); err != nil || plan.Route.Final != "proxy" {
			t.Fatalf("%s: final %q %v", e.Name, plan.Route.Final, err)
		}
		for _, o := range plan.Outbounds {
			if o.Type == "direct" || o.Type == "block" {
				t.Errorf("%s: plan has a %s outbound", e.Name, o.Type)
			}
		}
		// The first path's Shadowsocks server plans the same as the typed path.
		if e.Server != nil {
			first, err := launchplan.Plan(launchplan.ShadowsocksServer{Host: e.Server.Host, Port: e.Server.Port,
				Method: e.Server.Method, Password: e.Server.Password}, settings)
			if err != nil || !bytes.Equal(first, fresh) {
				t.Errorf("%s: the first path plans otherwise: %v", e.Name, err)
			}
		}
	}
}

// The same server under another name or in another link form is one Key; another password is another Key.
func TestCheckKeyFindsDuplicates(t *testing.T) {
	a := ParseBody([]byte("trojan://pw@10.6.3.1:443?sni=d.test#One"))[0].Check()
	b := ParseBody([]byte("trojan://pw@10.6.3.1:443?sni=d.test#Two"))[0].Check()
	c := ParseBody([]byte("trojan://pw2@10.6.3.1:443?sni=d.test#One"))[0].Check()
	if a.Key == "" || a.Key != b.Key || a.Key == c.Key {
		t.Fatalf("keys %q %q %q", a.Key, b.Key, c.Key)
	}
}

func TestCheckRefusals(t *testing.T) {
	vless := ParseBody([]byte(approvedLines["vless"]))[0]
	ss := ParseBody([]byte(approvedLines["shadowsocks"]))[0]
	roundTrip := func(e Entry) Entry {
		data, _ := json.Marshal(e)
		var back Entry
		_ = json.Unmarshal(data, &back)
		return back
	}
	tampered := func(e Entry, edit func(*Entry)) Entry {
		e = roundTrip(e)
		if e.Server != nil {
			s := *e.Server
			e.Server = &s
		}
		edit(&e)
		return e
	}
	cases := []struct {
		name   string
		entry  Entry
		reason string
		detail string
	}{
		{"rejected option", ParseBody([]byte(strings.Replace(approvedLines["vless"], "#", "&ech=s3cret-ech#", 1)))[0], ReasonOption, "ech"},
		{"documentation address", ParseBody([]byte("trojan://pw@192.0.2.1:443#Doc"))[0], ReasonUnroutable, ""},
		{"placeholder", ParseBody([]byte("vless://" + testUUID + "@0.0.0.0:1#Expired"))[0], ReasonPlaceholder, ""},
		{"protocol not read", ParseBody([]byte("anytls://pw@10.6.4.1:443#AnyTLS"))[0], ReasonProtocol, ""},
		{"bad 2022 key", ParseBody([]byte("ss://2022-blake3-aes-128-gcm:short@10.6.4.2:8388#K"))[0], ReasonMalformed, "password:password"},
		{"address edited on disk", tampered(vless, func(e *Entry) { e.Address = "10.9.9.9:443" }), ReasonStale, ""},
		{"type edited on disk", tampered(vless, func(e *Entry) { e.Type = "direct" }), ReasonStale, ""},
		{"password edited on disk", tampered(ss, func(e *Entry) { e.Server.Password = "other" }), ReasonStale, ""},
		{"host edited on disk", tampered(ss, func(e *Entry) { e.Server.Host = "10.9.9.9" }), ReasonStale, ""},
		{"raw edited on disk", tampered(vless, func(e *Entry) { e.Raw = strings.Replace(e.Raw, "10.6.0.5", "10.9.9.9", 1) }), ReasonStale, ""},
		{"scheme edited on disk", tampered(vless, func(e *Entry) { e.Scheme = "sing-box" }), ReasonStale, ""},
		{"empty raw", tampered(vless, func(e *Entry) { e.Raw = "" }), ReasonMalformed, ""},
	}
	for _, c := range cases {
		a := c.entry.Check()
		if a.Available() || a.Reason != c.reason || (c.detail != "" && a.Detail != c.detail) {
			t.Errorf("%s: %+v", c.name, a)
		}
		_, err := c.entry.Plan(launchplan.Settings{LocalPort: 20808})
		var ue *UnavailableError
		if !errors.As(err, &ue) || !errors.Is(err, ErrNoServer) || ue.Reason != c.reason {
			t.Errorf("%s: plan error %v", c.name, err)
		}
		if strings.Contains(err.Error(), "s3cret") || strings.Contains(a.Detail, "s3cret") {
			t.Errorf("%s: a secret in %q", c.name, err)
		}
		if _, err := c.entry.LaunchServer(); err == nil {
			t.Errorf("%s: LaunchServer gave a server", c.name)
		}
	}
	// A record stored before its type was read (an older version) is not stale: the text decides, and it runs.
	old := roundTrip(vless)
	old.Type, old.Reason, old.Detail = "", ReasonProtocol, ""
	if a := old.Check(); !a.Available() || a.Type != "vless" {
		t.Errorf("older record: %+v", a)
	}
	// A Shadowsocks record stored before Type existed still runs.
	oldSS := roundTrip(ss)
	oldSS.Type = ""
	if !oldSS.Check().Available() {
		t.Error("older shadowsocks record")
	}
}

// A type whose plan launchplan only checks is named as such, apart from one that is not ported or never runs.
func TestPlanReasonCheckedOnly(t *testing.T) {
	for _, c := range []struct{ typeID, reason string }{
		{"anytls", ReasonCheckedOnly}, {"ssh", ReasonCheckedOnly}, {"wireguard", ReasonCheckedOnly}, {"chain", ReasonCheckedOnly},
		{"naive", ReasonProtocol}, {"direct", ReasonProtocol}, {"custom", ReasonProtocol},
	} {
		if reason, _ := planReason(c.typeID, launchplan.CanLaunch(c.typeID)); reason != c.reason {
			t.Errorf("%s: %q, want %q", c.typeID, reason, c.reason)
		}
	}
}

func TestCheckMissingLinkDelimiter(t *testing.T) {
	e := Entry{Scheme: "ss", Raw: "ss"}
	if a := e.Check(); a.Available() || a.Reason != ReasonMalformed {
		t.Fatalf("check: %+v", a)
	}
	if _, err := e.LaunchServer(); !errors.Is(err, ErrNoServer) {
		t.Fatalf("launch: %v", err)
	}
}

func serveBody(s *stand, body *string) {
	s.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		_, _ = w.Write([]byte(*body))
		return true
	})
}

// Select takes every approved type and refuses what cannot run; a refresh keeps a choice that still runs under its ID
// and loses, never moves, one that came back with a refused option.
func TestUpdaterSelectTypedAndRefresh(t *testing.T) {
	ctx := context.Background()
	s := newStand(t)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	u, store := newTestUpdater(&now)
	body := strings.Join([]string{approvedLines["vless"], approvedLines["trojan"], approvedLines["tuic"],
		"anytls://pw@10.6.4.1:443#AnyTLS", strings.Replace(approvedLines["vmess"], "#", "&ech=x#", 1)}, "\n")
	serveBody(s, &body)
	gid, err := u.Add(ctx, Classify(s.sub(""), SourceText))
	if err != nil {
		t.Fatal(err)
	}
	if report, err := u.Update(ctx, gid); err != nil || !report.Applied || len(report.Added) != 5 {
		t.Fatalf("update: %+v %v", report, err)
	}
	state, _ := store.Load(ctx)
	ids := idByName(state.Group(gid).Records)
	for _, name := range []string{"VLESS", "Trojan", "TUIC"} {
		if err := u.Select(ctx, gid, ids[name]); err != nil {
			t.Fatalf("select %s: %v", name, err)
		}
	}
	for _, name := range []string{"AnyTLS", "VMess"} {
		err := u.Select(ctx, gid, ids[name])
		var ue *UnavailableError
		if !errors.As(err, &ue) || !errors.Is(err, ErrNoServer) {
			t.Fatalf("select %s: %v", name, err)
		}
	}
	if err := u.Select(ctx, gid, 99999); !errors.Is(err, ErrNoServer) {
		t.Fatalf("select a missing record: %v", err)
	}

	// The same TUIC server with a new password and name: the choice stays.
	if err := u.Select(ctx, gid, ids["TUIC"]); err != nil {
		t.Fatal(err)
	}
	body = strings.Join([]string{approvedLines["vless"], approvedLines["trojan"],
		strings.Replace(strings.Replace(approvedLines["tuic"], "s3cret-tuic", "n3w", 1), "#TUIC", "#TUIC 2", 1)}, "\n")
	if report, err := u.Update(ctx, gid); err != nil || report.SelectionLost {
		t.Fatalf("renamed: %+v %v", report, err)
	}
	if state, _ = store.Load(ctx); state.Group(gid).Selected != ids["TUIC"] {
		t.Fatal("the choice moved")
	}

	// The chosen VLESS comes back under its ID with ECH, which Crown refuses: the choice is lost, the record stays.
	if err := u.Select(ctx, gid, ids["VLESS"]); err != nil {
		t.Fatal(err)
	}
	body = strings.Join([]string{strings.Replace(approvedLines["vless"], "#", "&ech=x#", 1), approvedLines["trojan"]}, "\n")
	report, err := u.Update(ctx, gid)
	if err != nil || !report.Applied || !report.SelectionLost {
		t.Fatalf("refused option: %+v %v", report, err)
	}
	state, _ = store.Load(ctx)
	g := state.Group(gid)
	if g.Selected != 0 || idByName(g.Records)["VLESS"] != ids["VLESS"] {
		t.Fatalf("selected %d, records %v", g.Selected, idByName(g.Records))
	}
}

// «Мои серверы»: typed servers added from a text, each server once, never fetched, chosen like any other.
func TestOwnServers(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	u, store := newTestUpdater(&now)
	if _, _, err := u.AddServers(ctx, Classify("https://sub.test/x", SourceText)); !errors.Is(err, ErrNotServers) {
		t.Fatalf("a subscription as servers: %v", err)
	}
	text := strings.Join([]string{approvedLines["vless"], approvedLines["socks"],
		strings.Replace(approvedLines["vless"], "#VLESS", "#Same server", 1), "mieru://x@10.6.5.1:443#Mieru"}, "\n")
	plan := Classify(text, SourceText)
	if plan.Kind != PlanServers {
		t.Fatalf("plan %v", plan.Kind)
	}
	gid, ids, err := u.AddServers(ctx, plan)
	if err != nil || len(ids) != 4 || ids[0] != ids[2] || ids[0] == ids[1] {
		t.Fatalf("add: %d %v %v", gid, ids, err)
	}
	again, more, err := u.AddServers(ctx, Classify(approvedLines["socks"]+"\n"+approvedLines["hysteria"], SourceFile))
	if err != nil || again != gid || more[0] != ids[1] || more[1] <= ids[3] {
		t.Fatalf("add again: %d %v %v", again, more, err)
	}
	state, _ := store.Load(ctx)
	own := state.OwnGroup()
	if own == nil || own.ID != gid || !own.Own || own.Name != OwnGroupName || len(own.Records) != 4 {
		t.Fatalf("own group %+v", own)
	}
	if _, err := u.Update(ctx, gid); !errors.Is(err, ErrOwnGroup) {
		t.Fatalf("own group fetched: %v", err)
	}
	if due := Due(state.Groups, now.Add(1000*time.Hour), 0); len(due) != 0 {
		t.Fatalf("own group due: %v", due)
	}
	if err := u.Select(ctx, gid, more[1]); err != nil {
		t.Fatal(err)
	}
	if err := u.Select(ctx, gid, ids[3]); !errors.Is(err, ErrNoServer) {
		t.Fatalf("mieru chosen: %v", err)
	}
	if err := u.RemoveServer(ctx, more[1]); err != nil {
		t.Fatal(err)
	}
	state, _ = store.Load(ctx)
	if state.OwnGroup().Selected != 0 || len(state.OwnGroup().Records) != 3 {
		t.Fatal("the removed server stayed chosen")
	}
	if err := u.RemoveServer(ctx, more[1]); !errors.Is(err, ErrNoServer) {
		t.Fatal(err)
	}
	// A subscription added later is a group of its own; the own group is never its match.
	sub, err := u.Add(ctx, Classify("https://sub.test/x", SourceText))
	if err != nil || sub == gid {
		t.Fatalf("subscription %d %v", sub, err)
	}
}
