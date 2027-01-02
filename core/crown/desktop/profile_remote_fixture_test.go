package desktop

import (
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
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
)

const selectionAddress = "127.0.0.1:4141"

func selectionNow() time.Time { return time.UnixMilli(1796212800000) }

func selectionKey(t *testing.T, kid string) ed25519.PrivateKey {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "telemetry", "remote", "testdata", "vectors", "signatures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Keys map[string]json.RawMessage `json:"test_keys"`
	}
	var key struct{ Seed string }
	if json.Unmarshal(raw, &vectors) != nil || json.Unmarshal(vectors.Keys[kid], &key) != nil {
		t.Fatal("missing test vector")
	}
	seed, err := base64.RawURLEncoding.DecodeString(key.Seed)
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatal("invalid test vector")
	}
	return ed25519.NewKeyFromSeed(seed)
}

// Restore only through Local.RestoreState or Service.Run. Disable automatic
// scheduling on this instance and refuse transport unless a test explicitly
// installs the pipe below. No process-wide sender or linked keys are used.
func selectionLocal(t *testing.T) store.Local {
	t.Helper()
	return selectionStore(t, x509.NewCertPool(), selectionNow)
}

func selectionStore(t *testing.T, pool *x509.CertPool, now func() time.Time) store.Local {
	t.Helper()
	cfg := telemetry.ParseConfig("https://"+selectionAddress, telemetry.DomainHash("127.0.0.1"), "t1:Fa6iJsMWIvAlDibVT3nBVH8jUMf1faCZAWdHDh8RPGs")
	if !cfg.Configured() || len(cfg.Keys) != 1 || standSubscription != "http://127.0.0.1:18080/sub" || !telemetry.IsOwn(standSubscription, cfg.DomainHashes) {
		t.Fatal("invalid synthetic configuration")
	}
	tm := telemetry.NewAt(cfg, now, func() int64 { return 100 }, func() telemetry.NetContext { return telemetry.NetContext{} })
	s := sender.New(tm, sender.Options{Now: now, RootCAs: pool})
	s.SetRoutes(selectionClosed)
	tm.SetHooks(nil, nil)
	tm.SetQueueHook(nil)
	return store.Local{T: tm, S: s}
}

func selectionEndpoint(t *testing.T) (store.Local, *tls.Config) {
	t.Helper()
	return selectionEndpointAt(t, selectionNow)
}

// Move synthetic time past Retry-After without changing the wall clock.
func selectionEndpointAt(t *testing.T, now func() time.Time) (store.Local, *tls.Config) {
	t.Helper()
	// The test-only TLS certificate has a dedicated vector key, separate
	// from the change signature. No OS trust store or listener is involved.
	key := selectionKey(t, "t2")
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return selectionStore(t, pool, now), &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
}

func selectionClosed() sender.Routes {
	return sender.Routes{Core: func(context.Context, string, string) (net.Conn, error) { return nil, net.ErrClosed }}
}

func selectionRegister(t *testing.T, local store.Local) telemetry.Identity {
	t.Helper()
	sub := telemetry.Subscription{URL: standSubscription, HWID: "SYNTHETIC00001"}
	on, err := local.SetDevice([]telemetry.Subscription{sub}, telemetry.Device{AppVersion: "1.0.0-pre.3"})
	pair := telemetry.Identity{Sub: telemetry.SubHash("sub"), HWID: sub.HWID}
	if err != nil || !on || !slices.Equal(local.T.Pairs(), []telemetry.Identity{pair}) {
		t.Fatal("unexpected stand identity")
	}
	return pair
}

func selectionEnvelope(t *testing.T, name string, pair telemetry.Identity) remote.SignedChange {
	t.Helper()
	return settingsEnvelope(t, "", &remote.Server{Name: name, Auto: name == ""}, pair)
}

func settingsEnvelope(t *testing.T, settings string, server *remote.Server, pair telemetry.Identity) remote.SignedChange {
	t.Helper()
	// Each independent stand starts at n=1. Preserve the existing named
	// and automatic selection IDs, then allocate three settings cases.
	id := 3
	parts := ""
	if settings != "" {
		// Sign the exact test bytes. Decoding to a map would discard duplicate
		// keys before the sender could check them.
		parts += `,"settings":` + settings
	}
	if server != nil {
		id = 1
		if server.Auto {
			id = 2
		}
		if settings != "" {
			id += 3
		}
		actions := remote.ActionsJSON([]remote.Action{{Action: remote.ActionSelectServer, Server: server}})
		parts += `,"actions":` + string(actions)
	}
	return signedEnvelope(t, id, pair, parts)
}

func signedEnvelope(t *testing.T, id int, pair telemetry.Identity, parts string) remote.SignedChange {
	t.Helper()
	payload := fmt.Sprintf(`{"id":"9b2e4c6a-1d3f-4a5b-8c7d-%012d","n":1,"sub":%q,"hwid":%q,"iat":%d,"exp":%d,"author_tag":"operator"%s}`, id, pair.Sub, pair.HWID, selectionNow().Add(-time.Minute).UnixMilli(), selectionNow().Add(time.Hour).UnixMilli(), parts)
	signature := ed25519.Sign(selectionKey(t, "t1"), []byte("crown-remote-change/v1\n"+payload))
	return remote.SignedChange{Kid: "t1", Payload: base64.StdEncoding.EncodeToString([]byte(payload)), Sig: base64.RawURLEncoding.EncodeToString(signature)}
}

// Trigger(ReasonExit) is a bounded synchronous attempt. The only route
// terminates in net.Pipe. Each request gets a fresh connection, with neither
// a listener nor a fallback to the system dialer.
func selectionSync(t *testing.T, local store.Local, cfg *tls.Config, change remote.SignedChange, lastN int64, status, reason string) sender.RemoteChanges {
	t.Helper()
	reply, err := json.Marshal(map[string]any{"changes": []remote.SignedChange{change}})
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	seen := make(chan string, 3)
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != selectionAddress || network != "tcp" || ctx.Err() != nil {
			return nil, net.ErrClosed
		}
		client, pipe := net.Pipe()
		workers.Go(func() {
			defer pipe.Close()
			_ = pipe.SetDeadline(time.Now().Add(4 * time.Second))
			conn := tls.Server(pipe, cfg)
			req, err := http.ReadRequest(bufio.NewReader(conn))
			if err != nil {
				t.Error("pipe request", err)
				return
			}
			defer req.Body.Close()
			if req.Host != selectionAddress || req.Method != "POST" || req.Header.Get("Content-Encoding") != "gzip" {
				t.Error("wrong request")
				return
			}
			z, err := gzip.NewReader(req.Body)
			if err != nil {
				t.Error(err)
				return
			}
			defer z.Close()
			raw, err := io.ReadAll(io.LimitReader(z, 64<<10))
			var body struct {
				Identities []telemetry.Identity
				LastN      *int64 `json:"last_n"`
				Route      string
				Events     []struct {
					Type, Status string
					Reasons      []string
				}
			}
			if err != nil || json.Unmarshal(raw, &body) != nil || body.Route != "core" || !slices.Equal(body.Identities, local.T.Pairs()) || len(body.Identities) != 1 {
				t.Error("wrong route or identity")
				return
			}
			response := reply
			switch req.RequestURI {
			case "/v1/sync":
				if body.LastN == nil || *body.LastN != lastN || len(body.Events) != 0 {
					t.Error("incorrect claim frontier")
					return
				}
			case "/v1/events":
				if status == "" || len(body.Events) != 1 || body.Events[0].Type != remote.TypeResult || body.Events[0].Status != status {
					t.Error("unexpected event")
					return
				}
				reasons := body.Events[0].Reasons
				if reason != "" && !slices.Equal(reasons, []string{reason}) || reason == "" && len(reasons) != 0 {
					t.Error("incorrect result reason", reasons)
					return
				}
				response = []byte(`{"accepted":1,"duplicates":0,"dropped":0}`)
			default:
				t.Error("unexpected endpoint")
				return
			}
			select {
			case seen <- req.RequestURI:
			default:
				t.Error("unexpected additional request")
				return
			}
			_, err = fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(response), response)
			if err != nil {
				t.Error(err)
			}
		})
		return client, nil
	}
	local.S.SetRoutes(func() sender.Routes { return sender.Routes{Core: dial} })
	err = local.S.Trigger(t.Context(), sender.ReasonExit)
	local.S.SetRoutes(selectionClosed)
	workers.Wait()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/v1/sync"}
	if status != "" {
		want = append(want, "/v1/events")
	}
	if len(seen) != len(want) {
		t.Fatalf("observed %d requests, want %d", len(seen), len(want))
	}
	for _, path := range want {
		if <-seen != path {
			t.Fatal("incorrect request order")
		}
	}
	got, err := local.RemoteChanges(t.Context(), 0, 0)
	if err != nil || got.LogRequest != "" {
		t.Fatal("unexpected remote changes response", err)
	}
	return got
}

func signedSelection(t *testing.T, name string) sender.RemoteChange {
	t.Helper()
	change, _ := pendingSelection(t, name)
	return change
}

func pendingSelection(t *testing.T, name string) (sender.RemoteChange, []byte) {
	t.Helper()
	change, blob, _ := pendingSettings(t, "", &remote.Server{Name: name, Auto: name == ""})
	return change, blob
}

// pendingSettings returns the actual claimed change, its recoverable pending
// state and the original signed envelope for a later replay through selectionSync.
func pendingSettings(t *testing.T, settings string, server *remote.Server) (sender.RemoteChange, []byte, remote.SignedChange) {
	t.Helper()
	local, cfg := selectionEndpoint(t)
	pair := selectionRegister(t, local)
	signed := settingsEnvelope(t, settings, server, pair)
	got := selectionSync(t, local, cfg, signed, 0, "", "")
	history := local.S.RemoteHistory()
	if len(got.Changes) != 1 || len(history) != 1 || history[0].Status != "" {
		t.Fatal("missing pending change")
	}
	change := got.Changes[0]
	if change.ID != history[0].ChangeID || change.N != 1 || change.Kid != "t1" || change.Iat != selectionNow().Add(-time.Minute).UnixMilli() {
		t.Fatal("wrong change metadata")
	}
	if settings == "" && string(change.Settings) != "{}" {
		t.Fatal("selection supplied unexpected settings")
	}
	var actions []remote.Action
	if server != nil {
		actions = []remote.Action{{Action: remote.ActionSelectServer, Server: server}}
	}
	if !bytes.Equal(change.Actions, remote.ActionsJSON(actions)) {
		t.Fatal("wrong selection target")
	}
	_, blob, err := local.ExportState(t.Context(), -1, 0)
	if err != nil || len(blob) == 0 {
		t.Fatal("missing pending state", err)
	}
	return change, blob, signed
}

func TestSignedSelection(t *testing.T) {
	named := signedSelection(t, "Сервер Б")
	auto := signedSelection(t, "")
	if named.ID == auto.ID || bytes.Equal(named.Actions, auto.Actions) {
		t.Fatal("auto reused named selection")
	}
}

func TestSignedSettings(t *testing.T) {
	const settings = `{"mtu":1400,"traffic_mode":"smart","vpn_ipv6":false}`
	for _, tc := range []struct {
		name    string
		server  *remote.Server
		actions string
	}{
		{"settings", nil, `[]`},
		{"named", &remote.Server{Name: "North"}, `[{"action":"select_server","server":{"name":"North"}}]`},
		{"auto", &remote.Server{Auto: true}, `[{"action":"select_server","server":{"auto":true}}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claim, blob, signed := pendingSettings(t, settings, tc.server)
			if string(claim.Settings) != settings || string(claim.Actions) != tc.actions {
				t.Fatal("wrong settings or action")
			}
			local, cfg := selectionEndpoint(t)
			if err := local.RestoreState(blob); err != nil {
				t.Fatal(err)
			}
			selectionRegister(t, local)
			got, err := local.RemoteChanges(t.Context(), 0, 0)
			if err != nil || len(got.Changes) != 1 || got.Changes[0].ID != claim.ID || string(got.Changes[0].Settings) != settings || string(got.Changes[0].Actions) != tc.actions {
				t.Fatal("incomplete restored claim", err)
			}
			if err := local.RemoteChangeResult(sender.RemoteResult{ChangeID: claim.ID, Status: remote.StatusApplied}); err != nil {
				t.Fatal(err)
			}
			again := selectionSync(t, local, cfg, signed, 1, remote.StatusApplied, "")
			history := local.S.RemoteHistory()
			if len(again.Changes) != 0 || len(history) != 1 || history[0].ChangeID != claim.ID || history[0].Status != remote.StatusApplied {
				t.Fatal("replay changed completed settings")
			}
		})
	}
}

func TestSignedSettingsRefused(t *testing.T) {
	for _, tc := range []struct{ name, settings, reason string }{
		{"unknown", `{"mtu":1400,"unknown":true}`, remote.ReasonNotRemote},
		{"below", `{"mtu":1279}`, remote.ReasonInvalidValue},
		{"above", `{"mtu":9001}`, remote.ReasonInvalidValue},
		{"duplicate", `{"mtu":1400,"mtu":1500}`, remote.ReasonInvalidValue},
		{"escaped_duplicate", `{"mtu":1400,"m\u0074u":1500}`, remote.ReasonInvalidValue},
		{"type", `{"mtu":"1400"}`, remote.ReasonInvalidValue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, cfg := selectionEndpoint(t)
			pair := selectionRegister(t, local)
			// A valid action must not survive rejection of the signed settings.
			server := &remote.Server{Name: "North"}
			bad := settingsEnvelope(t, tc.settings, server, pair)
			got := selectionSync(t, local, cfg, bad, 0, remote.StatusRejected, tc.reason)
			if len(got.Changes) != 0 || len(local.S.RemoteHistory()) != 0 {
				t.Fatal("invalid settings or companion action claimed")
			}
			// The same change ID and n must still be available after rejection.
			good := settingsEnvelope(t, `{"mtu":1400}`, server, pair)
			next := selectionSync(t, local, cfg, good, 0, "", "")
			if len(next.Changes) != 1 || next.Changes[0].N != 1 || string(next.Changes[0].Settings) != `{"mtu":1400}` {
				t.Fatal("invalid settings consumed the claim")
			}
		})
	}
}

func TestSignedSelectionRefused(t *testing.T) {
	for _, invalid := range []string{"signature", "hwid", "subscription"} {
		t.Run(invalid, func(t *testing.T) {
			local, cfg := selectionEndpoint(t)
			pair := selectionRegister(t, local)
			reason := remote.ReasonIdentityMismatch
			switch invalid {
			case "signature":
				reason = remote.ReasonBadSignature
			case "hwid":
				pair.HWID = "SYNTHETIC00002"
			case "subscription":
				pair.Sub = telemetry.SubHash("other")
			}
			signed := selectionEnvelope(t, "North", pair)
			if reason == remote.ReasonBadSignature {
				signed.Sig = base64.RawURLEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
			}
			got := selectionSync(t, local, cfg, signed, 0, remote.StatusRejected, reason)
			if len(got.Changes) != 0 || len(local.S.RemoteHistory()) != 0 {
				t.Fatal("untrusted selection claimed")
			}
		})
	}
}

func TestSignedSelectionReplay(t *testing.T) {
	claim, blob := pendingSelection(t, "North")
	local := selectionLocal(t)
	if err := local.RestoreState(blob); err != nil {
		t.Fatal(err)
	}
	selectionRegister(t, local)
	restored, err := local.RemoteChanges(t.Context(), 0, 0)
	if err != nil || len(restored.Changes) != 1 || restored.Changes[0].ID != claim.ID || !bytes.Equal(restored.Changes[0].Actions, claim.Actions) {
		t.Fatal("pending selection lost on restore")
	}
	if err := local.RemoteChangeResult(sender.RemoteResult{ChangeID: claim.ID, Status: remote.StatusApplied}); err != nil {
		t.Fatal(err)
	}
	_, completed, err := local.ExportState(t.Context(), -1, 0)
	if err != nil {
		t.Fatal(err)
	}
	next, cfg := selectionEndpoint(t)
	if err := next.RestoreState(completed); err != nil {
		t.Fatal(err)
	}
	pair := selectionRegister(t, next)
	got := selectionSync(t, next, cfg, selectionEnvelope(t, "North", pair), 1, remote.StatusApplied, "")
	history := next.S.RemoteHistory()
	if len(got.Changes) != 0 || len(history) != 1 || history[0].ChangeID != claim.ID || history[0].Status != remote.StatusApplied {
		t.Fatal("replay changed completed claim")
	}
}
