package telemetryclient

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
)

// Exercise the actual HTTPS sender without opening a listening port, using
// system trust, consulting DNS, or permitting fallback to the default route.
func pipeReceiver(t *testing.T, respond func(*http.Request, []byte) (int, string)) (*x509.CertPool, sender.Dial) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	lifetime := t.Context()
	return roots, func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "127.0.0.1:4141" || lifetime.Err() != nil || ctx.Err() != nil {
			return nil, errBlocked
		}
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			_ = server.SetDeadline(time.Now().Add(4 * time.Second))
			conn := tls.Server(server, cfg)
			req, err := http.ReadRequest(bufio.NewReader(conn))
			if err != nil {
				return
			}
			defer req.Body.Close()
			var reader io.Reader = req.Body
			if req.Header.Get("Content-Encoding") == "gzip" {
				z, err := gzip.NewReader(req.Body)
				if err != nil {
					return
				}
				defer z.Close()
				reader = z
			}
			raw, err := io.ReadAll(io.LimitReader(reader, 5<<20))
			if err != nil {
				return
			}
			code, body := respond(req, raw)
			fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", code, http.StatusText(code), len(body), body)
		}()
		return client, nil
	}
}

func checkBundle(t *testing.T, data []byte) {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Error(err)
		return
	}
	file, err := z.Open("log.txt")
	if err != nil {
		t.Error(err)
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil || !bytes.Contains(raw, []byte("diagnostic")) {
		t.Error("missing diagnostic")
	}
	for _, secret := range []string{"secretToken", own.HWID, foreign.HWID, "hidden.invalid", "private-password"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Error("unclean log")
		}
	}
}

func TestIsolatedStand(t *testing.T) {
	cfg := config()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Keys = []telemetry.Key{{Kid: "stand", Key: pub}}
	pair := telemetry.Identities([]telemetry.Subscription{own}, cfg.DomainHashes)[0]
	now := time.Now()
	payload := fmt.Sprintf(`{"id":"9b2e4c6a-1d3f-4a5b-8c7d-000000000001","n":1,"sub":%q,"hwid":%q,"iat":%d,"exp":%d,"author_tag":"operator","settings":{"mtu":1400},"actions":[{"action":"reconnect"}]}`, pair.Sub, pair.HWID, now.Add(-time.Minute).UnixMilli(), now.Add(time.Hour).UnixMilli())
	signed := remote.SignedChange{Kid: "stand", Payload: base64.StdEncoding.EncodeToString([]byte(payload)), Sig: base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte("crown-remote-change/v1\n"+payload)))}
	syncReply, err := json.Marshal(map[string]any{"changes": []remote.SignedChange{signed}})
	if err != nil {
		t.Fatal(err)
	}
	var syncs, boards, logs, events atomic.Int32
	farewell := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	roots, dial := pipeReceiver(t, func(r *http.Request, raw []byte) (int, string) {
		if r.Method != "POST" || r.Header.Get("User-Agent") != sender.UserAgent {
			t.Error("bad request")
		}
		if r.URL.Path == "/v1/logs" {
			checkBundle(t, raw)
			if logs.Add(1) == 1 {
				return 400, `{"error":"bad_request"}`
			}
			return 200, `{"log_id":"K7F2"}`
		}
		var body struct {
			Identities []telemetry.Identity
			Score      int32
			Events     []struct{ Type string }
		}
		if json.Unmarshal(raw, &body) != nil || len(body.Identities) != 1 || body.Identities[0] != pair || bytes.Contains(raw, []byte("secretToken")) || bytes.Contains(raw, []byte(foreign.HWID)) {
			t.Error("identity scope violation")
		}
		switch r.URL.Path {
		case "/v1/sync":
			if syncs.Add(1) == 1 {
				return 200, string(syncReply)
			}
			return 200, `{"changes":[]}`
		case "/v1/runner":
			boards.Add(1)
			if body.Score != 37 {
				t.Error("score mismatch")
			}
			return 200, `{"top":[37],"nicknames":["Skier"],"nickname":"Skier","best":37,"rank":1}`
		case "/v1/events":
			for _, event := range body.Events {
				events.Add(1)
				switch event.Type {
				case "farewell":
					signal(farewell)
					<-release
				case "settings_snapshot":
					if bytes.Contains(raw, []byte("SECRET")) || bytes.Contains(raw, []byte("other.invalid")) {
						t.Error("unmasked settings")
					}
				default:
					t.Error("unexpected event type")
				}
			}
			return 200, fmt.Sprintf(`{"accepted":%d,"duplicates":0,"dropped":0}`, len(body.Events))
		default:
			t.Error("unexpected endpoint")
			return 404, ""
		}
	})
	tm := telemetry.NewAt(cfg, time.Now, func() int64 { return 1234 }, func() telemetry.NetContext { return telemetry.NetContext{Type: "ethernet"} })
	backend := sender.New(tm, sender.Options{RootCAs: roots})
	backend.SetRoutes(func() sender.Routes { return sender.Routes{Core: dial} })
	s := stand{t: t, device: tm, backend: backend}
	files := standFiles(t)
	c := newClient(t.Context(), Options{IsolatedStand: true, Call: s.call, Files: files, Device: telemetry.Device{AppVersion: "1.0.0-pre.3", Model: "Synthetic laptop"}, Subscriptions: []telemetry.Subscription{foreign},
		Collect: func(context.Context) ([]byte, []string, error) {
			return []byte("diagnostic " + own.URL + " " + own.HWID + " " + foreign.HWID + " hidden.invalid private-password\n"), []string{`{"outbounds":[{"type":"trojan","tag":"Example","server":"hidden.invalid","server_port":444,"password":"private-password"}]}`}, nil
		}}, cfg)
	defer c.Close()
	waitFor(t, c, func(v View) bool { return v.Mode == "off" })
	c.Command("telemetrysend", nil)
	c.Command("gamescore", []byte("37"))
	if syncs.Load()+logs.Load()+boards.Load()+events.Load() != 0 {
		t.Fatal("traffic before consent")
	}
	c.SubscriptionsChanged([]telemetry.Subscription{foreign, own})
	waitFor(t, c, func(v View) bool { return v.Runner && v.CanSend })
	c.Command("gamescore", []byte("37"))
	waitFor(t, c, func(v View) bool { return v.Board != nil && v.Board.Best == 37 })
	if queued, err := c.RecordSettings(syntheticSettings); !queued || err != nil {
		t.Fatal("settings not queued", err)
	}
	c.Command("telemetrysend", nil)
	waitFor(t, c, func(v View) bool { return v.Send == "rejected" })
	c.Command("telemetrysend", nil)
	waitFor(t, c, func(v View) bool { return v.Send == "sent" && v.Number == "K7F2" })
	c.Command("telemetryhistory", nil)
	history := waitFor(t, c, func(v View) bool { return v.Entry != nil })
	if history.Entry.Status != "" || len(history.Entry.Lines) != 2 || history.Entry.Lines[0].After != "1400" {
		t.Fatalf("expected a pending change, got %+v", history.Entry)
	}
	data, _ := json.Marshal(history)
	for _, secret := range []string{pair.Sub, pair.HWID, "secretToken", "9b2e4c6a"} {
		if strings.Contains(string(data), secret) {
			t.Error("private data in UI")
		}
	}
	// One final packet may leave using the retained identities. Keep the
	// response pending long enough to inspect both phases without sleeps.
	c.SubscriptionsChanged([]telemetry.Subscription{foreign})
	select {
	case <-farewell:
	case <-time.After(3 * time.Second):
		t.Fatal("no farewell")
	}
	v := waitFor(t, c, func(v View) bool { return v.Mode == "farewell" })
	if v.CanSend || v.Runner {
		t.Error("new sends available while off")
	}
	c.Command("telemetrysend", nil)
	c.Command("gamescore", []byte("37"))
	release <- struct{}{}
	deadline := time.Now().Add(2 * time.Second)
	for tm.Status().Farewell && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	c.Command("telemetryrefresh", nil)
	v = waitFor(t, c, func(v View) bool { return v.Mode == "off" })
	if len(tm.Pairs()) != 0 || logs.Load() != 2 || boards.Load() != 1 || events.Load() != 2 || v.Count != 1 {
		t.Errorf("after farewell pairs=%d logs=%d boards=%d events=%d history=%d", len(tm.Pairs()), logs.Load(), boards.Load(), events.Load(), v.Count)
	}

	// This checks restart from a completed save only. Off in the UI is
	// not a disk barrier. Immediate shutdown can leave a stale farewell
	// on disk (#307 BLOCK). Do not force a write or change the ledger.
	deadline = time.Now().Add(2 * time.Second)
	for {
		_, current, err := tm.ExportState(t.Context(), -1, 0)
		saved, loadErr := files.Load(desktop.StateFile)
		if err == nil && loadErr == nil && len(current) > 0 && bytes.Equal(current, saved) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the state did not reach disk")
		}
		time.Sleep(time.Millisecond)
	}
	c.Close()
	next := telemetry.NewAt(cfg, time.Now, func() int64 { return 1234 }, func() telemetry.NetContext { return telemetry.NetContext{Type: "ethernet"} })
	nextBackend := sender.New(next, sender.Options{RootCAs: roots})
	nextBackend.SetRoutes(func() sender.Routes { return sender.Routes{Core: dial} })
	restarted := stand{t: t, device: next, backend: nextBackend}
	other := newClient(t.Context(), Options{IsolatedStand: true, Call: restarted.call, Files: files, Device: telemetry.Device{AppVersion: "1.0.0-pre.3"}, Subscriptions: []telemetry.Subscription{foreign}}, cfg)
	defer other.Close()
	waitFor(t, other, func(v View) bool { return v.Mode == "off" && v.Count == 1 })
	other.Command("telemetryhistory", nil)
	entry := other.View().Entry
	if entry == nil || entry.Status != "" || entry.When != history.Entry.When || len(entry.Lines) != 2 || entry.Lines[0].After != "1400" {
		t.Error("pending history lost on restart")
	}
}
