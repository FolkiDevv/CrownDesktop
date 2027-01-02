package telemetryclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/proto"
)

const (
	sessionID      = "00000000-0000-0000-0000-000000000001"
	sessionOtherID = "00000000-0000-0000-0000-000000000002"
)

func sessionPlan() *api.TelemetryRemoteChanges {
	return &api.TelemetryRemoteChanges{Revision: 7, LogRequested: true, LogRequestChangeId: sessionID,
		Changes: []*api.TelemetryRemoteChange{
			{Id: sessionID, N: 1, Kid: "lab", SettingsJson: `{"vpn_ipv6":false}`,
				ActionsJson: `[{"action":"reconnect"},{"action":"select_server","server":{"name":"Стенд"}},{"action":"send_log"}]`},
			{Id: sessionOtherID, N: 2, Kid: "lab", SettingsJson: "{}", ActionsJson: `[{"action":"select_server","server":{"auto":true}}]`},
		}}
}

func TestRemoteSessionPlan(t *testing.T) {
	valid := sessionPlan()
	changes, batch, ok := checkedRemoteChanges(valid, 7)
	if !ok || len(changes.Changes) != 2 || changes.LogRequest != sessionID {
		t.Fatal("checked plan rejected")
	}
	accepted := sender.RemoteResult{ChangeID: sessionID, Status: remote.StatusApplied, Skipped: []string{"reconnect:service_off"}, LogID: sessionOtherID}
	if !batch.accepts(accepted) {
		t.Fatal("applied result refused")
	}
	for _, bad := range []sender.RemoteResult{
		{ChangeID: sessionID, Status: remote.StatusApplied},
		{ChangeID: sessionID, Status: remote.StatusPartiallySkipped, LogID: sessionOtherID, Skipped: []string{"send_log:unavailable"}},
		{ChangeID: "00000000-0000-0000-0000-000000000003", Status: remote.StatusApplied},
		{ChangeID: sessionOtherID, Status: remote.StatusApplied, LogID: sessionID},
		{ChangeID: sessionOtherID, Status: remote.StatusPartiallySkipped, Skipped: []string{"mtu:unavailable"}},
		{ChangeID: sessionID, Status: remote.StatusApplied, Skipped: []string{"vpn_ipv6:unavailable"}},
		{ChangeID: sessionID, Status: remote.StatusApplied, Skipped: []string{"reconnect:service_off", "reconnect:service_off"}},
		{ChangeID: sessionID, Status: remote.StatusApplied, Reasons: []string{"untrusted"}},
	} {
		if batch.accepts(bad) {
			t.Fatal("foreign result admitted")
		}
	}
	for name, edit := range map[string]func(*api.TelemetryRemoteChanges){
		"revision":     func(p *api.TelemetryRemoteChanges) { p.Revision-- },
		"foreign log":  func(p *api.TelemetryRemoteChanges) { p.LogRequestChangeId = sessionOtherID },
		"unpaired log": func(p *api.TelemetryRemoteChanges) { p.LogRequested = false },
		"missing row":  func(p *api.TelemetryRemoteChanges) { p.Changes[1] = nil },
		"id":           func(p *api.TelemetryRemoteChanges) { p.Changes[1].Id = "bad" },
		"duplicate":    func(p *api.TelemetryRemoteChanges) { p.Changes[1].Id = sessionID },
		"sequence":     func(p *api.TelemetryRemoteChanges) { p.Changes[1].N = 1 },
		"key":          func(p *api.TelemetryRemoteChanges) { p.Changes[1].Kid = "bad/key" },
		"empty":        func(p *api.TelemetryRemoteChanges) { p.Changes[1].ActionsJson = "[]" },
		"setting":      func(p *api.TelemetryRemoteChanges) { p.Changes[1].SettingsJson = `{"mtu":1390,"mtu":1200}` },
		"target": func(p *api.TelemetryRemoteChanges) {
			p.Changes[1].ActionsJson = `[{"action":"select_server","server":{"name":"bad\nname"}}]`
		},
		"extraneous": func(p *api.TelemetryRemoteChanges) {
			p.Changes[1].ActionsJson = `[{"action":"run_repair","server":{"auto":true}}]`
		},
		"unrecognized": func(p *api.TelemetryRemoteChanges) {
			p.Changes[1].ActionsJson = `[{"action":"extra"},{"action":"send_log"}]`
		},
		"reordered": func(p *api.TelemetryRemoteChanges) {
			p.Changes[1].ActionsJson = `[{"action":"run_repair"},{"action":"reconnect"}]`
		},
		"twice": func(p *api.TelemetryRemoteChanges) {
			p.Changes[1].ActionsJson = `[{"action":"reconnect"},{"action":"reconnect"}]`
		},
		"size": func(p *api.TelemetryRemoteChanges) {
			p.Changes[1].SettingsJson = strings.Repeat(" ", remote.MaxWrapperField) + "{}"
		},
		"unknown": func(p *api.TelemetryRemoteChanges) { p.Changes[1].ProtoReflect().SetUnknown([]byte{0x78, 1}) },
	} {
		p := sessionPlan()
		edit(p)
		if partial, _, ok := checkedRemoteChanges(p, 7); ok || len(partial.Changes) != 0 || partial.LogRequest != "" {
			t.Errorf("%s leaked a partial plan", name)
		}
	}
}

type sessionOwner struct{ logs, acts int }

func (*sessionOwner) ApplySettings(context.Context, json.RawMessage) ([]string, bool, error) {
	return nil, false, errBlocked
}
func (o *sessionOwner) Act(context.Context, string, *remote.Server, bool) (string, bool, error) {
	o.acts++
	return remote.ResultDone, false, nil
}
func (o *sessionOwner) SupportLog(context.Context) ([]byte, []string, error) {
	o.logs++
	return []byte("fixture"), []string{"{}"}, nil
}

// Rotate the grant during synchronous callbacks, with no scheduler or
// network assumptions. A fresh grant may be given the same row again.
func TestRemoteSessionConsent(t *testing.T) {
	c := newClient(t.Context(), Options{}, telemetry.Config{})
	t.Cleanup(c.Close)
	c.core = &core{ctx: c.ctx, call: func(_ context.Context, method string, _, out proto.Message) error {
		if method != "CrownTelemetryStatus" {
			t.Fatalf("ordinary pipe used for %s", method)
		}
		out.(*api.TelemetryStatus).Enabled = true
		return nil
	}}
	renew := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.reset()
		c.view = mode("enabled")
		c.scores = make(chan int)
		c.consent, c.revoke = context.WithCancel(c.ctx)
	}
	renew()
	owner := new(sessionOwner)
	session := &remoteSession{client: c, core: c.core}
	polls, binds := 0, 0
	session.options.Bind = func(grant context.Context) desktop.Applier {
		if grant != c.RemoteConsent() {
			t.Fatal("wrong owner grant")
		}
		binds++
		if binds == 2 {
			renew()
		}
		return owner
	}
	session.options.Call = func(ctx context.Context, method string, in, out proto.Message) error {
		if method != "CrownTelemetryRemoteChanges" {
			t.Fatalf("unexpected delivery %s", method)
		}
		polls++
		req := in.(*api.TelemetryRemoteChangesRequest)
		if req.KnownRevision != 0 && polls != 2 && polls != 6 || (polls == 2 || polls == 6) && req.KnownRevision != 7 {
			t.Fatalf("poll %d retained revision %d", polls, req.KnownRevision)
		}
		switch polls {
		case 2:
			renew()
			if ctx.Err() == nil {
				t.Fatal("poll not cancelled")
			}
		case 3:
			return errBlocked
		}
		reply := sessionPlan()
		if polls == 5 {
			reply.LogRequested = false
			reply.LogRequestChangeId = ""
		}
		proto.Merge(out, reply)
		return nil
	}
	ctx := t.Context()
	if _, err := session.RemoteChanges(ctx, 0, 0); err != nil || binds != 1 {
		t.Fatal("initial bind")
	}
	for i := 0; i < 3; i++ {
		if changes, err := session.RemoteChanges(ctx, 7, 0); err == nil || len(changes.Changes) > 0 || session.bound != nil {
			t.Fatal("stale poll or binding")
		}
	}
	if _, err := session.RemoteChanges(ctx, 7, 0); err != nil || binds != 3 {
		t.Fatal("fresh reissue")
	}
	if _, _, err := session.SupportLog(ctx); err == nil || owner.logs != 0 {
		t.Fatal("log without a request")
	}
	if _, err := session.RemoteChanges(ctx, 7, 0); err != nil || binds != 4 {
		t.Fatal("renewed request")
	}
	data, profiles, err := session.SupportLog(ctx)
	if err != nil || owner.logs != 1 {
		t.Fatal("missing collection")
	}
	renew()
	if _, err := session.SendLog(ctx, sender.LogRequest{Reason: "remote", RemoteChangeID: sessionID, Log: data, Profiles: profiles}); err == nil {
		t.Fatal("retired log")
	}
	if err := session.RemoteChangeResult(sender.RemoteResult{ChangeID: sessionID, Status: remote.StatusApplied}); err == nil {
		t.Fatal("retired answer")
	}
	if _, _, err := session.ApplySettings(ctx, json.RawMessage(`{"mtu":1300}`)); err == nil {
		t.Fatal("retired settings")
	}
	if status, _, _ := session.Act(ctx, remote.ActionReconnect, nil, false); status != remote.ResultUnavailable || owner.acts != 0 {
		t.Fatal("retired action")
	}
	session.notify(desktop.Notice{ChangeID: sessionID, Status: remote.StatusApplied, Actions: []remote.Action{{Action: remote.ActionReconnect}}}, true)
	if c.View().Alert != nil || len(c.noticeIDs) > 0 {
		t.Fatal("retired notice")
	}
}
