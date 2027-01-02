package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/desktop/routing"
)

type refusalCase struct {
	name                                 string
	status                               int
	headers, body, notice, code, message string
}

func deviceRefusals() []refusalCase {
	const (
		blocked  = "Поставщик заблокировал это устройство."
		required = "Поставщик требует идентификатор устройства (HWID)."
		block    = "x-hwid-blocked: true\r\n"
		require  = "x-hwid-not-supported: 1\r\n"
		// Even the 200 replies have a valid list that would remove the selection.
		list = "# Subscription-Userinfo: expire=1\nsocks://west.example.test:1081#West"
	)
	return []refusalCase{
		{"blocked_valid_list", 200, block, list, "device-blocked", "deviceblocked", blocked},
		{"required_valid_list", 200, require, list, "device-required", "devicerequired", required},
		{"blocked_forbidden", 403, block, "private-refusal-301", "device-blocked", "deviceblocked", blocked},
		{"required_bad_request", 400, require, "private-refusal-301", "device-required", "devicerequired", required},
		{"required_body", 403, "", "HWID header required\nprivate-refusal-301", "device-required", "devicerequired", required},
	}
}

const refusalMetadata = "Profile-Title: private-refusal-301\r\nAnnounce: private-refusal-301\r\n" +
	"Subscription-Userinfo: upload=99; download=99; total=100; expire=1\r\nProfile-Update-Interval: 8\r\n" +
	"Profile-Web-Page-Url: https://one.example.test/private-refusal-301\r\nSupport-Url: https://two.example.test/private-refusal-301\r\n"

func refusalFixture(t *testing.T, dir string) *profileWindow {
	t.Helper()
	w := clientFixture(t, dir)
	if _, err := w.source.DB.Exec("INSERT INTO settings VALUES('sub_send_hwid','0')"); err != nil {
		t.Fatal("cannot seed the device opt-out")
	}
	return w
}

// Track attempts at dial time, including a retry that never sends a request.
// Neither the first request nor explicit recovery may carry a device identity.
func refusalReply(t *testing.T, w *profileWindow, status int, headers, body string) func() {
	t.Helper()
	var attempts atomic.Int32
	var accepted atomic.Bool
	w.source.library.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
		if attempts.Add(1) != 1 {
			return nil, net.ErrClosed
		}
		c, p := net.Pipe()
		go func() {
			defer p.Close()
			p.SetDeadline(time.Now().Add(3 * time.Second))
			req, err := http.ReadRequest(bufio.NewReader(p))
			if err != nil {
				return
			}
			defer req.Body.Close()
			if req.Method != "GET" || "http://"+req.Host+req.RequestURI != parameterURL {
				return
			}
			for _, key := range []string{"X-Hwid", "X-Device-OS", "X-Ver-OS", "X-Device-Model"} {
				if req.Header.Values(key) != nil {
					return
				}
			}
			accepted.Store(true)
			fmt.Fprintf(p, "HTTP/1.1 %d Reply\r\n%sContent-Length: %d\r\nConnection: close\r\n\r\n%s", status, headers, len(body), body)
		}()
		return c, nil
	}
	return func() {
		t.Helper()
		if attempts.Load() != 1 || !accepted.Load() {
			t.Fatal("unexpected retry, target, or device headers")
		}
	}
}

func refusalPacket(t *testing.T, w *profileWindow, phase, message string) profilePacket {
	t.Helper()
	var pref string
	if w.source.DB.QueryRow("SELECT value FROM settings WHERE key='sub_send_hwid'").Scan(&pref) != nil || pref != "0" ||
		w.peer != nil || w.stand != nil || len(w.list.requestIdentities) != 0 || w.refresh != nil || w.importDone != nil || w.pending != nil ||
		w.state.Phase != phase || w.state.Error != message {
		t.Fatal("wrong owner state or changed device consent")
	}
	lines := mustParameterFrames(t, w)
	for _, line := range lines {
		for _, hidden := range []string{"private-refusal-301", "?test=private", "example.test", "socks://", "x-hwid", "hwid header required", "subscription-userinfo"} {
			if strings.Contains(strings.ToLower(line), hidden) {
				t.Fatal("provider details leaked to renderer")
			}
		}
	}
	var packet profilePacket
	if len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &packet) != nil || packet.State == nil ||
		packet.State.Phase != phase || packet.State.Error != message || packet.Pages == nil || packet.Pages.SubscriptionAdded != nil {
		t.Fatal("missing or incorrect refusal projection")
	}
	return packet
}

func TestClientDeviceRefusalInitial(t *testing.T) {
	for _, tc := range deviceRefusals() {
		t.Run(tc.name, func(t *testing.T) {
			w := refusalFixture(t, sqliteFixtureDir(t, "copy"))
			snapshot := func() (int64, []byte, []byte) {
				t.Helper()
				var rev int64
				var prefs, records []byte
				if w.source.DB.QueryRow(readLibrary).Scan(&rev, &prefs, &records) != nil {
					t.Fatal("missing library")
				}
				return rev, prefs, records
			}
			rev, prefs, records := snapshot()
			checkRequest := refusalReply(t, w, tc.status, tc.headers+refusalMetadata, tc.body)
			importText(t, w, parameterURL)
			checkRequest()
			next, p, r := snapshot()
			var n int
			if next != rev || w.list.generation != rev || !bytes.Equal(p, prefs) || !bytes.Equal(r, records) ||
				w.source.DB.QueryRow("SELECT count(*) FROM groups WHERE url=?", parameterURL).Scan(&n) != nil || n != 0 ||
				len(w.browser.items) != 0 || len(w.list.rows) != 0 {
				t.Fatal("refusal created a group or changed the library")
			}
			packet := refusalPacket(t, w, "failed", tc.message)
			if packet.Pages.Plan != nil || packet.Pages.SubscriptionAddFailed != nil || packet.Source != nil {
				t.Fatal("refusal exposed a plan or generic add failure")
			}
		})
	}
}

func TestClientDeviceRefusalRefresh(t *testing.T) {
	const west = "socks://west.example.test:1081#West"
	const east = "socks://east.example.test:1082#East"
	const good = "Profile-Title: Alpine\r\nSubscription-Userinfo: upload=1; download=2; total=10737418240\r\nProfile-Update-Interval: 3\r\n"
	for _, tc := range deviceRefusals() {
		t.Run(tc.name, func(t *testing.T) {
			dir := sqliteFixtureDir(t, "copy")
			w := refusalFixture(t, dir)
			initial := refusalReply(t, w, 200, good, west+"\n"+east)
			importText(t, w, parameterURL)
			initial()
			managedPick(t, w, available, "East")
			w.scheduleRefresh(t.Context())
			before := ownerState(t, w)
			old := before.Groups[0]
			saved := w.list.view.Selection
			rows := slices.Clone(w.list.rows)
			if old.Name != "Alpine" || !old.TriedAt.IsZero() || len(old.Records) != 2 || old.Records[1].Raw != east ||
				saved.Stored != routing.ServerChoice(old.Records[1].ID) || saved.Effective != saved.Stored || saved.Lost != "" {
				t.Fatal("bad seed or saved selection")
			}
			refresh := func(status int, headers, body, notice string) {
				t.Helper()
				generation := w.list.generation
				checkRequest := refusalReply(t, w, status, headers, body)
				eligibilityManual(t, w)
				r := eligibilityResult(t, w)
				w.finishImport(t.Context(), r)
				checkRequest()
				if r.err != nil || r.notice != notice || w.list.generation != generation+1 {
					t.Fatal("wrong refresh commit")
				}
			}
			var tried time.Time
			check := func(phase, message string, recovered bool) {
				t.Helper()
				state := ownerState(t, w)
				g := state.Groups[0]
				if state.NextID != before.NextID || g.ID != old.ID || g.URL != old.URL || g.Name != old.Name || g.Info != old.Info ||
					w.list.view.Selection != saved || w.list.label != "East" || w.list.port == 0 || w.cancel != nil {
					t.Fatal("refusal displaced the subscription, metadata or saved selection")
				}
				source, plan := tc.code, tc.code
				if recovered {
					source, plan = "updated", ""
					if g.Notice != "" || g.Failure != "" || !g.TriedAt.IsZero() || w.problem != nil || len(g.Records) != 2 ||
						g.Records[0].ID != old.Records[1].ID || g.Records[1].ID != old.Records[0].ID {
						t.Fatal("explicit recovery did not replace the list or clear the refusal")
					}
				} else {
					if g.Notice != tc.notice || g.TriedAt.IsZero() || !tried.IsZero() && !g.TriedAt.Equal(tried) || !g.UpdatedAt.Equal(old.UpdatedAt) ||
						!reflect.DeepEqual(g.Records, old.Records) || !slices.Equal(w.list.rows, rows) {
						t.Fatal("wrong refusal, attempt time or retained roster")
					}
					tried = g.TriedAt
				}
				packet := refusalPacket(t, w, phase, message)
				s, p := packet.Source, packet.Pages.Plan
				if s == nil || s.Notice != source || s.Action != "refresh" || s.Records != 2 || s.Used == nil || *s.Used != 3 || s.Total != 10737418240 || s.Expires != "" ||
					p == nil || p.Card != sourceCard(g.ID) || p.Notice != plan || p.Name != "Alpine" || p.Used == nil || *p.Used != 3 || p.Total != s.Total || p.Expires != "" {
					t.Fatal("wrong Home or source notice and quota")
				}
			}
			refresh(tc.status, tc.headers+refusalMetadata, tc.body, tc.notice)
			check("failed", tc.message, false)
			w.closeClient()
			w.runner, w.telemetry = nil, nil
			if w.source.DB.Close() != nil {
				t.Fatal("close")
			}
			w = clientFixture(t, dir)
			w.browse(t.Context(), "sources", 0)
			check("ready", "", false)
			refresh(200, good, east+"\n"+west, "")
			check("ready", "", true)
		})
	}
}
