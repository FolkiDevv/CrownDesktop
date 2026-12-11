package remote

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"testing"
)

// Ports the scenarios of T/telemetry/RemoteChangePlanTest.kt that are not about Android app packages, and the desktop
// rules: traffic_mode apps and split_tunnel are not applied here.

func TestStatusAndSkipped(t *testing.T) {
	off := map[string]string{ActionReconnect: ResultServiceOff, ActionUpdateSubscription: ResultStarted}
	status, skipped := Outcome(nil, off)
	if status != StatusApplied || !reflect.DeepEqual(skipped, []string{"reconnect:service_off"}) {
		t.Fatalf("service off: %s %v", status, skipped)
	}
	log := map[string]string{ActionSendLog: ResultUnavailable, ActionRunRepair: ResultStarted}
	status, skipped = Outcome(nil, log)
	if status != StatusPartiallySkipped || !reflect.DeepEqual(skipped, []string{"send_log:unavailable"}) {
		t.Fatalf("unavailable: %s %v", status, skipped)
	}
	// A setting not applied comes first, then the actions in their order.
	both := map[string]string{ActionSendLog: ResultUnavailable, ActionReconnect: ResultServiceOff}
	status, skipped = Outcome([]string{"split_tunnel:not_remote"}, both)
	if status != StatusPartiallySkipped || !reflect.DeepEqual(skipped, []string{"split_tunnel:not_remote", "reconnect:service_off", "send_log:unavailable"}) {
		t.Fatalf("both: %s %v", status, skipped)
	}
	status, skipped = Outcome(nil, map[string]string{ActionReconnect: ResultDone})
	if status != StatusApplied || len(skipped) != 0 {
		t.Fatalf("done: %s %v", status, skipped)
	}
}

func TestNoNotificationForOnlyTheLogAndTheSubscriptionUpdate(t *testing.T) {
	quiet := []Action{{Action: ActionUpdateSubscription}, {Action: ActionSendLog}}
	if Notifies(nil, quiet) {
		t.Error("quiet actions notify")
	}
	if !Notifies([]string{"mtu"}, quiet) {
		t.Error("a setting does not notify")
	}
	if !Notifies(nil, append(slices.Clone(quiet), Action{Action: ActionReconnect})) {
		t.Error("reconnect does not notify")
	}
}

var (
	hex32     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	uuidShape = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func TestResultIdsAreStableAndShaped(t *testing.T) {
	id := ResultEventID("9b2e4c6a-1d3f-4a5b-8c7d-9e0f1a2b3c4d")
	if id != ResultEventID("9b2e4c6a-1d3f-4a5b-8c7d-9e0f1a2b3c4d") || !hex32.MatchString(id) {
		t.Fatalf("result id %q", id)
	}
	if w := WrapperID(SignedChange{Kid: "t1", Payload: "e30=", Sig: "x"}); !uuidShape.MatchString(w) {
		t.Fatalf("wrapper id %q", w)
	}
}

// The ids are the phone's: the backend sees one result per change from both platforms the same way.
func TestResultIdsMatchThePhone(t *testing.T) {
	// sha256("crown-remote-change-result\nabc")[:32], sha256("crown-remote-change-wrapper\nk\np\ns") as a UUID.
	if got := ResultEventID("abc"); got != sha256Hex("crown-remote-change-result\nabc")[:32] {
		t.Fatalf("result id %q", got)
	}
	h := sha256Hex("crown-remote-change-wrapper\nk\np\ns")
	if got := WrapperID(SignedChange{Kid: "k", Payload: "p", Sig: "s"}); got != h[:8]+"-"+h[8:12]+"-"+h[12:16]+"-"+h[16:20]+"-"+h[20:32] {
		t.Fatalf("wrapper id %q", got)
	}
}

// Probe minor (telemetry-c7-3) of Crown: a rejected copy's result never has the event id of the applied result.
func TestARejectedResultNeverHasTheAppliedResultsEventId(t *testing.T) {
	id := "9b2e4c6a-1d3f-4a5b-8c7d-000000000001"
	reasons := []string{ReasonBadSignature, ReasonExpired, ReasonInvalidValue}
	seen := map[string]bool{}
	for _, r := range reasons {
		e := RejectedEventID(r, id)
		if e == ResultEventID(id) || len(e) != 32 {
			t.Fatalf("%s: %q", r, e)
		}
		seen[e] = true
	}
	if len(seen) != len(reasons) {
		t.Fatal("rejected ids collide")
	}
}

func TestActionsJSONRoundTrip(t *testing.T) {
	actions := []Action{
		{Action: ActionUpdateSubscription},
		{Action: ActionSelectServer, Server: &Server{Name: "Сервер Б"}},
		{Action: ActionSendLog},
	}
	data := ActionsJSON(actions)
	if string(data) != `[{"action":"update_subscription"},{"action":"select_server","server":{"name":"Сервер Б"}},{"action":"send_log"}]` {
		t.Fatalf("json %s", data)
	}
	if got := ActionsOf(data); !reflect.DeepEqual(got, actions) {
		t.Fatalf("back %+v", got)
	}
	auto := ActionsJSON([]Action{{Action: ActionSelectServer, Server: &Server{Auto: true}}})
	if string(auto) != `[{"action":"select_server","server":{"auto":true}}]` {
		t.Fatalf("auto %s", auto)
	}
	if got := ActionsOf(json.RawMessage(`[{"action":"wipe"},{"action":"reconnect"}]`)); !reflect.DeepEqual(got, []Action{{Action: ActionReconnect}}) {
		t.Fatalf("unknown kept: %+v", got)
	}
}

// --- desktop rules

func plan(t *testing.T, settings, actions string) Plan {
	t.Helper()
	s := newSigner(t)
	var rs, ra json.RawMessage
	if settings != "" {
		rs = json.RawMessage(settings)
	}
	if actions != "" {
		ra = json.RawMessage(actions)
	}
	signed := s.sign(s.payload(rs, ra))
	verdict := Check(signed, checkState(t, s.client))
	if !verdict.Accepted() {
		t.Fatalf("the contract rejects %s %s: %s", settings, actions, verdict.Reason)
	}
	return PlanFor(signed, verdict)
}

func TestAppsAndSplitTunnelAreNotRemoteAndTheRestApplies(t *testing.T) {
	p := plan(t,
		`{"traffic_mode":"apps","mtu":1400,"split_tunnel":{"enabled":true,"bypass":false,"packages":["org.example.bank"]}}`,
		`[{"action":"reconnect"}]`)
	if !p.Apply() || p.Status != StatusPartiallySkipped {
		t.Fatalf("plan %+v", p)
	}
	if !reflect.DeepEqual(p.Skipped, []string{"traffic_mode:not_remote", "split_tunnel:not_remote"}) || !reflect.DeepEqual(p.Reasons, []string{ReasonNotRemote}) {
		t.Fatalf("skipped %v reasons %v", p.Skipped, p.Reasons)
	}
	if got := p.Change.Settings.Keys(); !reflect.DeepEqual(got, []string{"mtu"}) || *p.Change.Settings.MTU != 1400 {
		t.Fatalf("settings %v", got)
	}
	if len(p.Change.Actions) != 1 || !p.Notify || p.EventID != ResultEventID(p.ChangeID) {
		t.Fatalf("plan %+v", p)
	}
	// The skipped settings stay in the final result.
	status, skipped := Outcome(p.Skipped, map[string]string{ActionReconnect: ResultDone})
	if status != StatusPartiallySkipped || !reflect.DeepEqual(skipped, p.Skipped) {
		t.Fatalf("outcome %s %v", status, skipped)
	}
}

func TestTheOtherModesApply(t *testing.T) {
	for _, mode := range []string{"auto", "smart", "whitelist"} {
		p := plan(t, `{"traffic_mode":"`+mode+`"}`, "")
		if p.Status != StatusApplied || len(p.Skipped) != 0 || *p.Change.Settings.TrafficMode != mode || !p.Notify {
			t.Fatalf("%s: %+v", mode, p)
		}
	}
	p := plan(t, `{"remote_dns":"https://dns.example/dns-query","direct_dns":"local","mtu":1500,"vpn_ipv6":false,"sub_auto_update":-120}`, "")
	if p.Status != StatusApplied || !reflect.DeepEqual(p.Change.Settings.Keys(), []string{"remote_dns", "direct_dns", "mtu", "vpn_ipv6", "sub_auto_update"}) {
		t.Fatalf("plan %+v", p)
	}
	if *p.Change.Settings.SubAutoUpdate != -120 || *p.Change.Settings.VPNIPv6 {
		t.Fatalf("values %+v", p.Change.Settings)
	}
}

func TestAChangeOfOnlyAppsOrSplitTunnelIsRejected(t *testing.T) {
	for _, settings := range []string{
		`{"traffic_mode":"apps"}`,
		`{"split_tunnel":{"enabled":false}}`,
		`{"traffic_mode":"apps","split_tunnel":{"packages":[]}}`,
	} {
		p := plan(t, settings, "")
		if p.Apply() || p.Status != StatusRejected || !reflect.DeepEqual(p.Reasons, []string{ReasonNotRemote}) {
			t.Fatalf("%s: %+v", settings, p)
		}
		if p.EventID != RejectedEventID(ReasonNotRemote, p.ChangeID) || len(p.Skipped) == 0 || p.Notify {
			t.Fatalf("%s: %+v", settings, p)
		}
	}
	// With an action left it is applied.
	p := plan(t, `{"traffic_mode":"apps"}`, `[{"action":"send_log"}]`)
	if !p.Apply() || p.Status != StatusPartiallySkipped || p.Notify {
		t.Fatalf("with send_log: %+v", p)
	}
}

func TestActionsComeInTheirOrder(t *testing.T) {
	p := plan(t, "", `[{"action":"update_subscription"},{"action":"reconnect"},{"action":"select_server","server":{"auto":true}},{"action":"run_repair"},{"action":"send_log"}]`)
	var names []string
	for _, a := range p.Change.Actions {
		names = append(names, a.Action)
	}
	if !reflect.DeepEqual(names, Actions) || !p.Change.Actions[2].Server.Auto || p.Status != StatusApplied || !p.Notify {
		t.Fatalf("plan %+v", p)
	}
	quiet := plan(t, "", `[{"action":"update_subscription"},{"action":"send_log"}]`)
	if quiet.Notify {
		t.Fatal("only the log and the subscription update notify")
	}
}

func TestARejectedVerdictPlansTheResultOnly(t *testing.T) {
	v := vector(t, "wrong_key")
	verdict := Check(v.Change, checkState(t, v.Client))
	p := PlanFor(v.Change, verdict)
	if p.Apply() || p.Status != StatusRejected || !reflect.DeepEqual(p.Reasons, []string{ReasonBadSignature}) {
		t.Fatalf("plan %+v", p)
	}
	if p.ChangeID != verdict.ID || p.N != verdict.N || p.Kid != "t1" || p.EventID != RejectedEventID(ReasonBadSignature, verdict.ID) {
		t.Fatalf("plan %+v", p)
	}
	// A wrapper that never parsed: a UUID-shaped hash of it, and a kid with only the pattern's characters.
	broken := SignedChange{Kid: "k1\n<script>" + string(make([]byte, 40)), Payload: "@@@", Sig: "x"}
	p = PlanFor(broken, Check(broken, CheckState{}))
	if p.ChangeID != WrapperID(broken) || p.N != 0 || p.Kid != "k1script" {
		t.Fatalf("broken %+v", p)
	}
}
