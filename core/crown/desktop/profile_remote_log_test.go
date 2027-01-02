package desktop

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/logs"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
)

// Exercise the actual sender, ordered requests, service ledger and window
// owner. A signed send_log alone must never show an alert or a button receipt.
func TestStandLogDelivery(t *testing.T) {
	for _, name := range []string{"acknowledged", "lost_answer", "renewed", "disabled"} {
		t.Run(name, func(t *testing.T) {
			claim, cfg := selectionEndpoint(t)
			pair := selectionRegister(t, claim)
			const action = `[{"action":"send_log"}]`
			d := changeDelivery{silent: true, wantStatus: remote.StatusApplied}
			d.signed = signedEnvelope(t, 9, pair, `,"actions":`+action)
			standLogExchange(t, claim, cfg, d, "", false)
			got, err := claim.RemoteChanges(t.Context(), 0, 0)
			if err != nil || len(got.Changes) != 1 || got.LogRequest == "" || got.Changes[0].ID != got.LogRequest ||
				string(got.Changes[0].Actions) != action || string(got.Changes[0].Settings) != "{}" {
				t.Fatal("missing signed request for a remote bundle")
			}
			d.id = got.LogRequest
			// An actual 429 holds the automatic scheduler at a fixed test clock.
			// Explicit ReasonExit triggers alone may drive this in-memory transport.
			standLogExchange(t, claim, cfg, d, "", true)
			_, seed, err := claim.ExportState(t.Context(), -1, 0)
			files := store.Dir(telemetryOwnerDir(t))
			if err != nil || !standLogPaused(seed) || files.Save(store.StateFile, seed) != nil {
				t.Fatal("missing deferred log claim")
			}
			enabled := name != "disabled"
			if !enabled {
				d.wantStatus = remote.StatusPartiallySkipped
				d.wantSkipped = []string{"send_log:unavailable"}
			}
			dir := telemetryOwnerDir(t)
			d.acknowledge = name == "acknowledged" || !enabled
			id := deliverStandLog(t, dir, files, d, enabled, false, "")
			if !d.acknowledge {
				old := id
				if name == "renewed" {
					// Retain the completed service ledger, but restore the sender's
					// earlier claim. Only a fresh LogRequest can replace that lost bundle.
					if files.Save(store.StateFile, seed) != nil {
						t.Fatal("cannot simulate loss of the queued bundle")
					}
					id = ""
				}
				id = deliverStandLog(t, dir, files, d, true, true, id)
				if (name == "renewed") == (old == id) {
					t.Fatal("wrong replay bundle identity")
				}
			}
			data, err := files.Load(store.StateFile)
			upload, cert := selectionEndpointAt(t, func() time.Time { return selectionNow().Add(2 * time.Second) })
			if err != nil || upload.RestoreState(data) != nil || selectionRegister(t, upload) != pair {
				t.Fatal("incomplete sender restart")
			}
			history := upload.S.RemoteHistory()
			if len(history) != 1 || history[0].ChangeID != d.id || history[0].Status != d.wantStatus || history[0].LogID != id || !slices.Equal(history[0].Skipped, d.wantSkipped) {
				t.Fatal("missing final log result")
			}
			// The server repeats its original signed change on both syncs. No
			// second result, upload, or request for a new bundle is permitted.
			standLogExchange(t, upload, cert, d, id, false)
			if again := selectionSync(t, upload, cert, d.signed, 1, "", ""); len(again.Changes) != 0 || len(upload.S.RemoteHistory()) != 1 || upload.T.Status().PendingEvents != 0 {
				t.Fatal("duplicate send_log after completion")
			}
		})
	}
}

// A fixed Retry-After is part of the guard, never edited into state.
// SendLog would otherwise start a process-lifetime background scheduler.
func standLogPaused(blob []byte) bool {
	var state struct {
		Sections struct {
			Sender struct {
				NotBefore int64 `json:"not_before"`
			}
		}
	}
	data, ok := bytes.CutPrefix(blob, []byte("crown-telemetry-state\n"))
	return ok && json.Unmarshal(data, &state) == nil && state.Sections.Sender.NotBefore == selectionNow().Add(time.Second).UnixMilli()
}

type standLogReceipt struct {
	selectionReceipt
	id, logID string
	calls     int
}

func (c *standLogReceipt) SendLog(ctx context.Context, r sender.LogRequest) (sender.LogResult, error) {
	c.calls++
	_, blob, err := c.Local.ExportState(ctx, -1, 0)
	clean, profiles, e := collectStandLog(ctx)
	if err != nil || !standLogPaused(blob) || e != nil || c.calls != 1 || c.logID != "" ||
		r.Reason != "remote" || r.RemoteChangeID != c.id || r.Wait != 0 || r.CrashID != "" || len(r.RepairArchive) != 0 ||
		!bytes.Equal(r.Log, clean) || !bytes.Contains(clean, []byte("<redacted>")) || !slices.Equal(r.Profiles, profiles) {
		return sender.LogResult{}, errTelemetryPipe
	}
	result, err := c.Local.SendLog(ctx, r)
	if err != nil || result.Outcome != sender.LogQueued || result.ID == "" {
		return sender.LogResult{}, errTelemetryPipe
	}
	c.logID = result.ID
	return result, nil
}

func deliverStandLog(t *testing.T, dir string, files store.Files, d changeDelivery, enabled, replay bool, prior string) string {
	t.Helper()
	var w *profileWindow
	var p *ownerPeer
	if replay {
		w = clientFixture(t, dir)
		p = attachOwnerPeer(t, w)
		p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend && p.parked != 0 })
	} else {
		w, p = enabledOwner(t, dir)
	}
	defer closeStandOwner(t, w, p)
	if w.stand.remoteLog {
		t.Fatal("remote log enabled by default")
	}
	w.stand.remoteLog = enabled
	before, writes := w.list, reconnectWrites(t, w)
	options := store.Options{
		Files: files, Device: telemetry.Device{AppVersion: "1.0.0-pre.3", Model: "synthetic", OSVersion: "lab"},
		Subscriptions: func() []telemetry.Subscription {
			return []telemetry.Subscription{{URL: standSubscription, HWID: "SYNTHETIC00001"}}
		},
		Retry: time.Millisecond, PollWait: 50 * time.Millisecond,
	}
	if !w.bindStandChanges(&options) {
		t.Fatal("missing test owner")
	}
	a := &countedSelection{Applier: options.Applier}
	options.Applier = a
	publish := options.Notify
	notices := 0
	options.Notify = func(n store.Notice, notify bool) {
		notices++
		if notify || n.ChangeID != d.id || n.Status != d.wantStatus || !slices.Equal(n.Skipped, d.wantSkipped) {
			t.Error("wrong remote log notice")
		}
		publish(n, notify)
	}
	service, err := store.New(options)
	if err != nil {
		t.Fatal(err)
	}
	runner, finish := context.WithTimeout(t.Context(), 6*time.Second)
	defer finish()
	ctx, stop := context.WithCancel(runner)
	defer stop()
	local, _ := selectionEndpoint(t)
	p.history = local.S.RemoteHistory
	drop := !d.acknowledge && !replay
	c := &standLogReceipt{id: d.id, logID: prior, selectionReceipt: selectionReceipt{Local: local, drop: drop, stop: func() {
		// Save the real sender at the answer boundary, before detaching.
		if service.SaveNow(runner) != nil {
			t.Error("failed to persist log handoff")
		}
		stop()
	}}}
	closed := make(chan bool, 1)
	run := make(chan error, 1)
	go func() { closed <- w.serve(runner, nil, nil, nil, 3) }()
	go func() { run <- service.Run(ctx, c) }()
	for {
		select {
		case frame, ok := <-p.frames:
			if !ok {
				t.Fatal("lost synthetic peer")
			}
			p.respond(t, frame)
		case err = <-run:
			finish()
			<-closed
			if !errors.Is(err, context.Canceled) {
				t.Fatal("unexpected log service termination")
			}
			wantCalls, wantReplies, wantNotices := 0, 1, 1
			if enabled && prior == "" {
				wantCalls = 1
			}
			if drop {
				wantReplies = 3
			}
			if replay {
				wantNotices = 0
			}
			if c.calls != wantCalls || c.replies != wantReplies || notices != wantNotices || a.calls != 0 || a.settings != 0 ||
				c.answer.ChangeID != d.id || c.answer.Status != d.wantStatus || !slices.Equal(c.answer.Skipped, d.wantSkipped) ||
				c.answer.LogID != c.logID || enabled != (c.logID != "") {
				t.Fatal("incorrect remote log collection, retry or answer")
			}
			pending, e := local.RemoteChanges(t.Context(), 0, 0)
			if e != nil || pending.LogRequest != "" || drop && len(pending.Changes) != 1 || !drop && len(pending.Changes) != 0 {
				t.Fatal("unsettled bundle claim")
			}
			checkChangePresentation(t, w, p, d, false, drop)
			v := changeView(t, w, d.id)
			line := telemetryclient.Line{Key: remote.ActionSendLog}
			if !enabled {
				line.Skipped = remote.ResultUnavailable
			}
			data, e := json.Marshal(v)
			if e != nil || v.Alert != nil || v.Entry == nil || !slices.Equal(v.Entry.Lines, []telemetryclient.Line{line}) ||
				c.logID != "" && bytes.Contains(data, []byte(c.logID)) || bytes.Contains(data, []byte("stand source")) {
				t.Fatal("log data leaked into history")
			}
			if p.uploads != 0 || len(p.scores) != 0 || len(p.updates) != 0 || w.stand.saved.Log.At != 0 ||
				reconnectWrites(t, w) != writes || w.list.settings != before.settings || w.list.generation != before.generation ||
				w.list.view.Selection != before.view.Selection || w.cancel != nil || w.choiceDone != nil || w.importDone != nil || w.state.Phase != "ready" {
				t.Fatal("unexpected side effect of remote log")
			}
			return c.logID
		case <-runner.Done():
			stop()
			<-run
			<-closed
			t.Fatal("no remote log result")
		}
	}
}

type standLogPost struct {
	path    string
	headers http.Header
	data    []byte
}

// No listener, proxy, fallback dialer or process-wide sender. Every TLS
// peer closes after a single POST and joins before the test reads its data.
func standLogExchange(t *testing.T, local store.Local, cfg *tls.Config, d changeDelivery, id string, pause bool) {
	t.Helper()
	reply, err := json.Marshal(map[string]any{"changes": []remote.SignedChange{d.signed}})
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	posts := make(chan standLogPost, 3)
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != selectionAddress || network != "tcp" || ctx.Err() != nil {
			return nil, net.ErrClosed
		}
		client, pipe := net.Pipe()
		workers.Go(func() {
			defer pipe.Close()
			_ = pipe.SetDeadline(time.Now().Add(4 * time.Second))
			conn := tls.Server(pipe, cfg)
			req, e := http.ReadRequest(bufio.NewReader(conn))
			if e != nil {
				t.Error("missing pipe request")
				return
			}
			defer req.Body.Close()
			if req.Host != selectionAddress || req.Method != http.MethodPost || req.UserAgent() != sender.UserAgent {
				t.Error("unexpected log destination")
				return
			}
			var reader io.Reader = req.Body
			status, header, response := "200 OK", "", reply
			if req.RequestURI == "/v1/logs" {
				if req.Header.Get("Content-Type") != "application/zip" || req.Header.Get("Content-Encoding") != "" {
					t.Error("invalid zip request")
					return
				}
				response = []byte(`{"log_id":"LAB1"}`)
			} else {
				if req.Header.Get("Content-Encoding") != "gzip" || req.Header.Get("Content-Type") != "application/json" {
					t.Error("invalid batch")
					return
				}
				z, e := gzip.NewReader(req.Body)
				if e != nil {
					t.Error("invalid compression")
					return
				}
				defer z.Close()
				reader = z
				switch req.RequestURI {
				case "/v1/sync":
					if pause {
						status, header, response = "429 Too Many Requests", "Retry-After: 1\r\n", []byte(`{}`)
					}
				case "/v1/events":
					response = []byte(`{"accepted":1,"duplicates":0,"dropped":0}`)
				default:
					t.Error("unexpected endpoint")
					return
				}
			}
			raw, e := io.ReadAll(io.LimitReader(reader, 64<<10))
			if e != nil || len(raw) == 0 || len(raw) == 64<<10 {
				t.Error("invalid payload size")
				return
			}
			select {
			case posts <- standLogPost{req.RequestURI, req.Header, raw}:
			default:
				t.Error("extra post")
				return
			}
			if _, e = fmt.Fprintf(conn, "HTTP/1.1 %s\r\n%sContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", status, header, len(response), response); e != nil {
				t.Error("lost pipe reply")
			}
		})
		return client, nil
	}
	local.S.SetRoutes(func() sender.Routes { return sender.Routes{Core: dial} })
	err = local.S.Trigger(t.Context(), sender.ReasonExit)
	local.S.SetRoutes(selectionClosed)
	workers.Wait()
	var frontier int64
	if d.id != "" {
		frontier = 1
	}
	want := []string{"/v1/sync"}
	if !pause && d.id != "" {
		want = append(want, "/v1/events")
		if id != "" {
			want = append(want, "/v1/logs")
		}
	}
	if err != nil || len(posts) != len(want) {
		t.Fatalf("received %d of %d log exchange requests", len(posts), len(want))
	}
	for _, path := range want {
		post := <-posts
		if post.path != path {
			t.Fatal("incorrect remote log request order")
		}
		if path == "/v1/logs" {
			checkStandLogBundle(t, post, d.id, id)
			continue
		}
		var body struct {
			Identities []telemetry.Identity
			Route      string
			LastN      *int64 `json:"last_n"`
			Events     []struct {
				ID, Type, Status, Kid string
				N                     int64
				ChangeID              string `json:"change_id"`
				LogID                 string `json:"log_id"`
				Skipped, Reasons      []string
			}
		}
		if json.Unmarshal(post.data, &body) != nil || body.Route != "core" || len(body.Identities) != 1 || !slices.Equal(body.Identities, local.T.Pairs()) {
			t.Fatal("wrong synthetic pair or route")
		}
		if path == "/v1/sync" {
			if len(body.Events) != 0 || body.LastN == nil || *body.LastN != frontier {
				t.Fatal("wrong claim frontier")
			}
			continue
		}
		if len(body.Events) != 1 {
			t.Fatal("expected exactly one answer")
		}
		event := body.Events[0]
		if event.Type != remote.TypeResult || event.ID != remote.ResultEventID(d.id) || event.N != 1 || event.Kid != "t1" ||
			event.ChangeID != d.id || event.LogID != id || event.Status != d.wantStatus || len(event.Reasons) != 0 || !slices.Equal(event.Skipped, d.wantSkipped) {
			t.Fatal("remote result did not match the bundle and signed change")
		}
	}
}

func checkStandLogBundle(t *testing.T, post standLogPost, change, id string) {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(post.data), int64(len(post.data)))
	if err != nil || len(reader.File) != 2 || reader.Comment != "" {
		t.Fatal("unexpected support archive")
	}
	var meta logs.Meta
	for i, name := range []string{logs.MetaName, logs.LogName} {
		file := reader.File[i]
		if file.Name != name || file.UncompressedSize64 > 4096 {
			t.Fatal("unexpected support entry")
		}
		rc, e := file.Open()
		if e != nil {
			t.Fatal("unreadable support entry")
		}
		data, e := io.ReadAll(io.LimitReader(rc, 4097))
		if rc.Close() != nil || e != nil || len(data) > 4096 {
			t.Fatal("bad support entry")
		}
		if name == logs.MetaName {
			if json.Unmarshal(data, &meta) != nil {
				t.Fatal("invalid log metadata")
			}
		} else {
			// The button's first pass hides the path. The sender scrubs
			// that text again, replacing the host with its subscription label.
			const want = "stand source http://<subscription-1-host>:18080/<redacted><redacted>"
			if string(data) != want ||
				bytes.Contains(data, []byte("/sub")) || bytes.Contains(data, []byte("127.0.0.1")) || bytes.Contains(data, []byte("SYNTHETIC00001")) {
				t.Fatal("unexpected or unredacted diagnostic")
			}
		}
	}
	pairs := []logs.Identity{{Sub: telemetry.SubHash("sub"), HWID: "SYNTHETIC00001"}}
	for name, want := range logs.Headers(id, pairs) {
		if !slices.Equal(post.headers.Values(name), []string{want}) {
			t.Fatal("wrong upload identity or log reference")
		}
	}
	if id == "" || id == change || meta.ID != id || meta.Reason != logs.ReasonRemote || meta.RemoteChangeID != change || meta.Process != telemetry.ProcessUI ||
		!slices.Equal(meta.Identities, pairs) || meta.CrashID != "" || meta.Exception != "" || meta.MarkedT != 0 {
		t.Fatal("wrong remote log metadata")
	}
}
