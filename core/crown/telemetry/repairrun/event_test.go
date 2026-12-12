package repairrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ThroneCore/crown/repair"
	"ThroneCore/crown/telemetry/connection"
)

// repair_run from reference results (T/telemetry/RepairRunEventTest.kt of Crown): no note, no error text, no address,
// foreign servers only in the counters, days_left only for own subscriptions.

const (
	ownID     = 11
	foreignID = 22
)

func servers(id int64) connection.Server {
	if id == ownID {
		return connection.OwnServer("Own NL-1")
	}
	return connection.Foreign
}

const secretNote = "connect to 203.0.113.77:8443 failed: foreign.example.net refused"

func results() repair.Results {
	return repair.Results{
		repair.Internet: {Status: repair.OK, Values: map[string]int64{repair.ValueReached: 3, repair.ValueAsked: 3, "secret": 7}},
		repair.Clock:    {Status: repair.Skipped, Skip: repair.SkipError, Note: "IOException: " + secretNote},
		repair.DNSDirect: {
			Status: repair.Fail, Findings: []repair.Finding{repair.FindingDNSNoAnswer}, Note: secretNote, ElapsedMs: 2500,
			RolledBack: []repair.Fix{repair.FixDirectDNSWhitelisted},
		},
		repair.Subscription: {
			Status: repair.Warn, Findings: []repair.Finding{repair.FindingSubscriptionEndsSoon},
			Values: map[string]int64{repair.ValueDaysLeft: 2},
		},
		repair.Servers: {
			Status: repair.Fixed, Findings: []repair.Finding{repair.FindingCurrentServerDown}, Fix: repair.FixSwitchedServer,
			FixChange: &repair.FixChange{Setting: "server", Before: "22", After: "11"},
			Servers: &repair.ServersSummary{
				Total: 2, Answering: 1, ChosenID: ownID, Delays: map[int64]int{ownID: 140, foreignID: repair.NoAnswer},
			},
		},
		repair.DNSVPN: {
			Status: repair.OK, UndoneFix: repair.FixVPNDNSAlternative,
			// A private DoH address: its token in the user info and the path.
			FixChange: &repair.FixChange{Setting: "remote_dns", Before: "https://u:pw@dns.example.org/secret-token-1234", After: "tls://1.1.1.1"},
		},
	}
}

// decoded is fields as the backend reads them.
func decoded(t *testing.T, fields connection.Fields) (map[string]any, string) {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out, string(raw)
}

func assertNoSecret(t *testing.T, text string) {
	t.Helper()
	for _, trace := range []string{"203.0.113.77", "8443", "foreign.example.net", "refused", "secret", "IOException", "pw@"} {
		if strings.Contains(text, trace) {
			t.Errorf("%s leaked: %s", trace, text)
		}
	}
}

func stepsByName(t *testing.T, event map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, s := range event["steps"].([]any) {
		step := s.(map[string]any)
		out[step["step"].(string)] = step
	}
	return out
}

func assertJSON(t *testing.T, want string, got any) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w, got) {
		t.Errorf("want %s, got %v", want, got)
	}
}

func TestForeignSubscriptionRun(t *testing.T) {
	verdict := &repair.Outcome{Kind: repair.KindFixed, Fixes: []repair.StepFix{{Step: repair.Servers, Fix: repair.FixSwitchedServer}}}
	event, text := decoded(t, Fields(Run{Trigger: TriggerUser, Results: results(), Verdict: verdict, Server: servers}))
	assertNoSecret(t, text)
	if strings.Contains(text, "Foreign") {
		t.Errorf("a foreign server's name leaked: %s", text)
	}
	if event["trigger"] != "user" || event["verdict"] != "fixed" {
		t.Fatal(text)
	}
	assertJSON(t, `["switched_server"]`, event["fixes"])
	steps := stepsByName(t, event)
	assertJSON(t, `{"reached":3,"asked":3}`, steps["INTERNET"]["values"])
	clock := steps["CLOCK"]
	if clock["skip_reason"] != "error" {
		t.Error(clock)
	}
	// The desktop's notes carry no exception class: none goes.
	if _, ok := clock["error_class"]; ok {
		t.Error(clock)
	}
	if steps["DNS_DIRECT"]["elapsed_ms"] != 2500.0 {
		t.Error(steps["DNS_DIRECT"])
	}
	// C7: the fixes tried and put back; a step without any has no field.
	assertJSON(t, `["direct_dns_whitelisted"]`, steps["DNS_DIRECT"]["fixes_rolled_back"])
	if _, ok := steps["INTERNET"]["fixes_rolled_back"]; ok {
		t.Error(steps["INTERNET"])
	}
	subscription := steps["SUBSCRIPTION"]
	if _, ok := subscription["values"]; ok || subscription["subscription"] != "foreign" {
		t.Error(subscription)
	}
	serversStep := steps["SERVERS"]
	change := serversStep["fix_change"].(map[string]any)
	assertJSON(t, `{"foreign":true}`, change["before"])
	assertJSON(t, `{"name":"Own NL-1"}`, change["after"])
	if serversStep["counts"].(map[string]any)["total"] != 2.0 {
		t.Error(serversStep)
	}
	assertJSON(t, `[{"name":"Own NL-1","ok":true,"ms":140}]`, serversStep["own_servers"])
	dns := steps["DNS_VPN"]
	if dns["fix"] != "vpn_dns_alternative" || dns["fix_undone"] != true {
		t.Error(dns)
	}
	// User info in the DNS link: only set; a plain one by scheme and host.
	dnsChange := dns["fix_change"].(map[string]any)
	if dnsChange["setting"] != "remote DNS" {
		t.Error(dnsChange)
	}
	assertJSON(t, `{"set":true}`, dnsChange["before"])
	assertJSON(t, `{"scheme":"tls","host":"1.1.1.1"}`, dnsChange["after"])
}

func TestOwnSubscriptionKeepsDaysLeft(t *testing.T) {
	verdict := &repair.Outcome{Kind: repair.KindCauseFound, Cause: repair.CauseClock}
	event, _ := decoded(t, Fields(Run{Trigger: TriggerUser, Results: results(), Verdict: verdict, SubscriptionsOwn: true, Server: servers}))
	if event["verdict"] != "cause_found" || event["cause"] != "clock" {
		t.Fatal(event)
	}
	if _, ok := event["fixes"]; ok {
		t.Error(event)
	}
	subscription := stepsByName(t, event)["SUBSCRIPTION"]
	if subscription["subscription"] != "own" {
		t.Error(subscription)
	}
	assertJSON(t, `{"days_left":2}`, subscription["values"])
}

func TestVerdicts(t *testing.T) {
	verdictOf := func(verdict *repair.Outcome) string {
		event, _ := decoded(t, Fields(Run{Trigger: TriggerUser, Results: results(), Verdict: verdict, Server: servers}))
		if _, ok := event["cause"]; ok {
			t.Error(event)
		}
		return event["verdict"].(string)
	}
	for _, c := range []struct {
		verdict *repair.Outcome
		want    string
	}{
		{&repair.Outcome{Kind: repair.KindUnknown, NothingFound: true}, "nothing_found"},
		{&repair.Outcome{Kind: repair.KindUnknown, NothingFound: true, NotChecked: true}, "not_checked"},
		{&repair.Outcome{Kind: repair.KindUnknown, NotChecked: true}, "unknown"},
		{nil, "stopped"},
	} {
		if got := verdictOf(c.verdict); got != c.want {
			t.Errorf("%+v: %s, want %s", c.verdict, got, c.want)
		}
	}
}

// The steps go in the order of the plan, by the contract's names; a skipped «Подписка» says nothing of whose it is.
func TestStepsInOrderByTheirNames(t *testing.T) {
	run := Run{Trigger: TriggerRemote, Results: repair.Results{
		repair.RUDirect:     repair.Ok(),
		repair.OtherVPN:     repair.Warning(repair.FindingOtherTUN),
		repair.Subscription: repair.NotChecked(repair.SkipNoSubscription),
		repair.ProxyPort:    repair.Failed(repair.FindingPortBusy),
	}}
	event, _ := decoded(t, Fields(run))
	if event["trigger"] != "remote" || event["verdict"] != "stopped" {
		t.Fatal(event)
	}
	var names []string
	for _, s := range event["steps"].([]any) {
		names = append(names, s.(map[string]any)["step"].(string))
	}
	if strings.Join(names, ",") != "OTHER_VPN,PROXY_PORT,SUBSCRIPTION,RU_DIRECT" {
		t.Fatal(names)
	}
	if _, ok := stepsByName(t, event)["SUBSCRIPTION"]["subscription"]; ok {
		t.Error(event)
	}
}

// Numbers as they are, an unknown setting by a safe key at most, a server id nobody knows as foreign.
func TestFixChangeValues(t *testing.T) {
	for _, c := range []struct {
		change repair.FixChange
		want   string
	}{
		{repair.FixChange{Setting: "vpn_mtu", Before: "9000", After: "1400"}, `{"setting":"MTU","before":"9000","after":"1400"}`},
		{repair.FixChange{Setting: "inbound_socks_port", Before: "2080", After: "20817"}, `{"setting":"port","before":"2080","after":"20817"}`},
		{repair.FixChange{Setting: "vpn_mtu", Before: "", After: "x 1400"}, `{"setting":"MTU","before":{"set":false},"after":{"set":true}}`},
		{repair.FixChange{Setting: "direct_dns", Before: "localhost", After: "https://dns.example.com:8443/dns-query?x=1"},
			`{"setting":"direct DNS","before":{"host":"localhost"},"after":{"scheme":"https","host":"dns.example.com"}}`},
		{repair.FixChange{Setting: "server", Before: "-1", After: "abc"}, `{"setting":"server","before":{"foreign":true},"after":{"foreign":true}}`},
		{repair.FixChange{Setting: "Bad Key 203.0.113.77", Before: "1", After: "2"}, `{"setting":"other","before":{"host":"1"},"after":{"host":"2"}}`},
	} {
		got, _ := decoded(t, connection.Fields{"x": fixChange(c.change, servers)})
		assertJSON(t, c.want, got["x"])
	}
}

// Own servers: the answering ones first, the fastest first, then the rest by name; at most MaxOwnServers.
func TestOwnServersOrderAndBound(t *testing.T) {
	delays := map[int64]int{1: 300, 2: repair.NoAnswer, 3: 0, 4: 120, 5: repair.NoAnswer}
	names := map[int64]string{1: "C", 2: "Z", 3: "B", 4: "A", 5: "Y"}
	own := func(id int64) connection.Server { return connection.OwnServer(names[id]) }
	got, _ := decoded(t, connection.Fields{"x": ownServers(delays, own)})
	assertJSON(t, `[{"name":"B","ok":true},{"name":"A","ok":true,"ms":120},{"name":"C","ok":true,"ms":300},`+
		`{"name":"Y","ok":false},{"name":"Z","ok":false}]`, got["x"])

	many := map[int64]int{}
	for id := int64(1); id <= 150; id++ {
		many[id] = int(id)
	}
	if n := len(ownServers(many, func(int64) connection.Server { return connection.OwnServer("S") })); n != MaxOwnServers {
		t.Fatal(n)
	}
}

// The fixture of the contract (fixtures/events/repair_run.json) from the desktop's results: the same type fields but
// error_class, which the desktop never sends.
func TestTheEventMatchesTheContractFixture(t *testing.T) {
	names := map[int64]string{1: "Test Server A", 2: "Test Server B"}
	run := Run{
		Trigger:          TriggerUser,
		SubscriptionsOwn: true,
		Server: func(id int64) connection.Server {
			if name, ok := names[id]; ok {
				return connection.OwnServer(name)
			}
			return connection.Foreign
		},
		Results: repair.Results{
			repair.Internet: {Status: repair.OK, ElapsedMs: 640, Values: map[string]int64{repair.ValueReached: 3, repair.ValueAsked: 3}},
			repair.Clock:    {Status: repair.OK, ElapsedMs: 120, Values: map[string]int64{repair.ValueClockOffsetS: 2}},
			repair.DNSDirect: {
				Status: repair.Warn, Findings: []repair.Finding{repair.FindingDNSNoAnswer}, Fix: repair.FixDirectDNSWhitelisted,
				FixChange: &repair.FixChange{Setting: "direct_dns", Before: "tls://dns.example.com", After: "192.0.2.53"},
				ElapsedMs: 900,
			},
			repair.Subscription: {Status: repair.OK, Values: map[string]int64{repair.ValueDaysLeft: 12}},
			repair.Servers: {
				Status: repair.OK, Fix: repair.FixSwitchedServer,
				FixChange: &repair.FixChange{Setting: "server", Before: "2", After: "1"},
				Servers: &repair.ServersSummary{
					Total: 9, Answering: 7, WhitelistTotal: 2, WhitelistAnswering: 2, ChosenID: 1, CurrentAnswers: true,
					Delays: map[int64]int{1: 110, 2: repair.NoAnswer, 3: 90},
				},
			},
			repair.DNSVPN: {Status: repair.Skipped, Skip: repair.SkipError, Note: "java.io.IOException: dns.example.net"},
		},
		Verdict: &repair.Outcome{Kind: repair.KindFixed, Fixes: []repair.StepFix{
			{Step: repair.DNSDirect, Fix: repair.FixDirectDNSWhitelisted}, {Step: repair.Servers, Fix: repair.FixSwitchedServer},
		}},
	}
	got, _ := decoded(t, Fields(run))

	raw, err := os.ReadFile(filepath.Join("..", "testdata", "contract", "fixtures", "events", "repair_run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "seq", "type", "t", "mono", "boot", "process", "net"} {
		delete(want, key)
	}
	for _, s := range want["steps"].([]any) {
		delete(s.(map[string]any), "error_class")
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		t.Fatalf("the event differs from the fixture:\n%s", gotJSON)
	}
}
