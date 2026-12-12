package sender

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
)

// signChange signs a remote change for the first pair of tm with the test key t1 of contract/vectors.
func signChange(t *testing.T, tm *telemetry.Telemetry, id string, n int64, now time.Time, settings, actions string) remote.SignedChange {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "remote", "testdata", "vectors", "signatures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		TestKeys struct {
			T1 struct {
				Seed string `json:"seed"`
			} `json:"t1"`
		} `json:"test_keys"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	seed, err := base64.RawURLEncoding.DecodeString(vectors.TestKeys.T1.Seed)
	if err != nil {
		t.Fatal(err)
	}
	pair := tm.Pairs()[0]
	payload := fmt.Sprintf(`{"id":%q,"n":%d,"sub":%q,"hwid":%q,"iat":%d,"exp":%d,"author_tag":"operator","settings":%s,"actions":%s}`,
		id, n, pair.Sub, pair.HWID, now.Add(-time.Minute).UnixMilli(), now.Add(24*time.Hour).UnixMilli(), settings, actions)
	sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), append([]byte("crown-remote-change/v1\n"), payload...))
	return remote.SignedChange{
		Kid: "t1", Payload: base64.StdEncoding.EncodeToString([]byte(payload)), Sig: base64.RawURLEncoding.EncodeToString(sig),
	}
}

func syncWith(t *testing.T, changes ...remote.SignedChange) reply {
	t.Helper()
	body, err := json.Marshal(map[string]any{"changes": changes})
	if err != nil {
		t.Fatal(err)
	}
	return reply{code: 200, body: string(body)}
}

const changeID = "9b2e4c6a-1d3f-4a5b-8c7d-000000000001"

// A change signed with the test key comes with /v1/sync, waits for the client in RemoteChanges (asking for the log
// when it has send_log), and its result goes out as its one remote_change_result, with the log the core took; after
// Export and Restore the same change is a replay and is refused.
func TestARemoteChangeGoesThrough(t *testing.T) {
	e := newEnv(t)
	signed := signChange(t, e.tm, changeID, 1, t0, `{"mtu":1400}`, `[{"action":"send_log"}]`)
	e.b.answer("/v1/sync", syncWith(t, signed))
	ctx := context.Background()
	before, err := e.s.RemoteChanges(ctx, 0, 0)
	if err != nil || len(before.Changes) != 0 {
		t.Fatal(before, err)
	}
	// The long poll answers when the attempt claims the change.
	polled := make(chan RemoteChanges, 1)
	go func() {
		answer, _ := e.s.RemoteChanges(ctx, before.Revision, 10*time.Second)
		polled <- answer
	}()
	time.Sleep(50 * time.Millisecond)
	e.attempt(t)
	var changes RemoteChanges
	select {
	case changes = <-polled:
	case <-time.After(5 * time.Second):
		t.Fatal("the long poll did not answer")
	}
	if len(changes.Changes) != 1 || changes.Revision == before.Revision || changes.LogRequest != changeID {
		t.Fatalf("%+v", changes)
	}
	change := changes.Changes[0]
	if change.ID != changeID || change.N != 1 || change.Kid != "t1" || string(change.Settings) != `{"mtu":1400}` ||
		string(change.Actions) != `[{"action":"send_log"}]` || change.Iat != t0.Add(-time.Minute).UnixMilli() {
		t.Fatalf("%+v", change)
	}
	if sync := e.b.took()[0].json(t); sync["last_n"] != 0.0 {
		t.Fatal(sync)
	}

	// The client sends the log for it: the core keeps its id; the log request is answered.
	logResult, err := e.s.SendLog(ctx, LogRequest{Reason: "remote", RemoteChangeID: changeID, Log: []byte("log\n")})
	if err != nil || logResult.Outcome != LogQueued || logResult.ID == "" {
		t.Fatal(logResult, err)
	}
	if again, _ := e.s.RemoteChanges(ctx, 0, 0); again.LogRequest != "" || len(again.Changes) != 1 {
		t.Fatalf("%+v", again)
	}
	// A log_id the client makes up never goes; the core's does.
	err = e.s.RemoteChangeResult(RemoteResult{ChangeID: changeID, Status: "partially_skipped", Skipped: []string{"mtu", "\x00bad"},
		Reasons: []string{"invalid_value", "made_up"}, LogID: "11111111-2222-4333-8444-555555555555"})
	if err != nil {
		t.Fatal(err)
	}
	event := queuedEvent(t, e.tm, remote.ResultEventID(changeID))
	if event == nil || event["type"] != "remote_change_result" || event["change_id"] != changeID || event["n"] != 1.0 ||
		event["kid"] != "t1" || event["status"] != "partially_skipped" || event["log_id"] != logResult.ID ||
		!reflect.DeepEqual(event["skipped"], []any{"mtu"}) || !reflect.DeepEqual(event["reasons"], []any{"invalid_value"}) {
		t.Fatalf("%v", event)
	}
	if after, _ := e.s.RemoteChanges(ctx, 0, 0); len(after.Changes) != 0 {
		t.Fatalf("%+v", after)
	}
	// A result sent again is taken as done: no second event.
	if err := e.s.RemoteChangeResult(RemoteResult{ChangeID: changeID, Status: "applied"}); err != nil {
		t.Fatal(err)
	}
	history := e.s.RemoteHistory()
	if len(history) != 1 || history[0].Status != "partially_skipped" || history[0].LogID != logResult.ID || history[0].N != 1 {
		t.Fatalf("%+v", history)
	}
	if err := e.s.RemoteChangeResult(RemoteResult{ChangeID: changeID, Status: "bogus"}); err != errUnknownStatus {
		t.Fatal(err)
	}

	// Export, then a new process restores: the same change again is a replay, never given to the client.
	_, blob, err := e.tm.ExportState(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	tm2 := newTelemetry(t, e.c.Now)
	s2 := newSenderOf(t, tm2, e.b, e.c.Now)
	if err := tm2.RestoreState(blob); err != nil {
		t.Fatal(err)
	}
	setDevice(tm2, ownURL)
	drainKicks(s2)
	if len(s2.RemoteHistory()) != 1 {
		t.Fatal(s2.RemoteHistory())
	}
	e.b.reset()
	e.b.answer("/v1/sync", syncWith(t, signed), reply{code: 400})
	r := s2.attempt(ctx, "test")
	if sync := e.b.took()[0].json(t); sync["last_n"] != 1.0 {
		t.Fatal(sync, r)
	}
	if again, _ := s2.RemoteChanges(ctx, 0, 0); len(again.Changes) != 0 {
		t.Fatalf("%+v", again)
	}
	var results []map[string]any
	for _, sent := range events(t, e.b.took()) {
		if sent["type"] == "remote_change_result" {
			results = append(results, sent)
		}
	}
	// The result queued before Export goes from the restored queue; the replay of a change in the history is not
	// reported again (remote.Store.ReportRejected).
	if len(results) != 1 || results[0]["status"] != "partially_skipped" || results[0]["change_id"] != changeID {
		t.Fatalf("%v in %s", results, e.b.paths())
	}
	if history := s2.RemoteHistory(); len(history) != 1 || history[0].Status != "partially_skipped" {
		t.Fatalf("%+v", history)
	}
}

// A change that fails its check is never given to the client: the core reports it as rejected.
func TestABadSignatureIsReported(t *testing.T) {
	e := newEnv(t)
	signed := signChange(t, e.tm, changeID, 1, t0, `{"mtu":1400}`, `[]`)
	signed.Sig = base64.RawURLEncoding.EncodeToString(make([]byte, 64))
	e.b.answer("/v1/sync", syncWith(t, signed))
	e.attempt(t)
	if changes, _ := e.s.RemoteChanges(context.Background(), 0, 0); len(changes.Changes) != 0 {
		t.Fatalf("%+v", changes)
	}
	var found bool
	for _, sent := range events(t, e.b.took()) {
		if sent["type"] == "remote_change_result" && reflect.DeepEqual(sent["reasons"], []any{"bad_signature"}) {
			found = true
		}
	}
	if !found {
		t.Fatal(events(t, e.b.took()))
	}
}

// select_server: the core does not know the own servers' names, so a name of the right form is taken and the client
// looks it up when it applies.
func TestSelectServerIsTakenByForm(t *testing.T) {
	e := newEnv(t)
	signed := signChange(t, e.tm, changeID, 1, t0, `{"mtu":1400}`, `[{"action":"select_server","server":{"name":"Any Server 1"}}]`)
	e.b.answer("/v1/sync", syncWith(t, signed))
	e.attempt(t)
	changes, _ := e.s.RemoteChanges(context.Background(), 0, 0)
	if len(changes.Changes) != 1 || changes.LogRequest != "" {
		t.Fatalf("%+v", changes)
	}
}

// The parts the core held back (split_tunnel) never reach the client, yet its result names them: an applied change
// goes as partially skipped, split_tunnel:not_remote first.
func TestTheHeldBackPartsGoInTheResult(t *testing.T) {
	e := newEnv(t)
	signed := signChange(t, e.tm, changeID, 1, t0, `{"mtu":1400,"split_tunnel":{"enabled":true,"bypass":false,"packages":["org.example.bank"]}}`, `[{"action":"reconnect"}]`)
	e.b.answer("/v1/sync", syncWith(t, signed))
	e.attempt(t)
	changes, _ := e.s.RemoteChanges(context.Background(), 0, 0)
	if len(changes.Changes) != 1 || string(changes.Changes[0].Settings) != `{"mtu":1400}` {
		t.Fatalf("%+v", changes)
	}
	if err := e.s.RemoteChangeResult(RemoteResult{ChangeID: changeID, Status: "applied", Skipped: []string{"split_tunnel:not_remote", "mtu"}}); err != nil {
		t.Fatal(err)
	}
	event := queuedEvent(t, e.tm, remote.ResultEventID(changeID))
	if event == nil || event["status"] != "partially_skipped" ||
		!reflect.DeepEqual(event["skipped"], []any{"split_tunnel:not_remote", "mtu"}) {
		t.Fatalf("%v", event)
	}
	if history := e.s.RemoteHistory(); len(history) != 1 || history[0].Status != "partially_skipped" {
		t.Fatalf("%+v", history)
	}
}

// A button log that replaces the remote log before it went makes the change ask for its log again.
func TestAReplacedRemoteLogIsAskedForAgain(t *testing.T) {
	e := newEnv(t)
	signed := signChange(t, e.tm, changeID, 1, t0, `{"mtu":1400}`, `[{"action":"send_log"}]`)
	e.b.answer("/v1/sync", syncWith(t, signed))
	e.attempt(t)
	ctx := context.Background()
	e.b.srv.Close()
	if r, err := e.s.SendLog(ctx, LogRequest{Reason: "remote", RemoteChangeID: changeID, Log: []byte("log\n")}); err != nil || r.Outcome != LogQueued {
		t.Fatal(r, err)
	}
	if changes, _ := e.s.RemoteChanges(ctx, 0, 0); changes.LogRequest != "" {
		t.Fatalf("%+v", changes)
	}
	if r, err := e.s.SendLog(ctx, LogRequest{Reason: "button", Log: []byte("log\n")}); err != nil || r.Outcome != LogQueued {
		t.Fatal(r, err)
	}
	if changes, _ := e.s.RemoteChanges(ctx, 0, 0); changes.LogRequest != changeID {
		t.Fatalf("%+v", changes)
	}
}
