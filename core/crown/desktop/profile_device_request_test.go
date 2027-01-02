package desktop

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"testing"

	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
)

func TestDeviceClosed(t *testing.T) {
	telemetryclient.New(t.Context(), telemetryclient.Options{}).Close()
	if telemetry.Std().Config().Configured() {
		t.Skip("requires unconfigured build")
	}
	w := requestOwnerFixture(t)
	l := w.source.library
	l.peer = refusingPeer()
	l.peer.source = &subscriptionDevice{allow: func(int64, int64, string, string) bool {
		t.Fatal("consulted device without a configured build")
		return true
	}}
	if s, id := l.authorizedDevice(1, 1, ownerURL, ownerFirst); s != nil || id != "" {
		t.Fatal("default build sent identity")
	}
}

func TestDeviceFlowRestart(t *testing.T) {
	w, _ := importedDevice(t, deviceFlowCase{})
	l := w.source.library
	opts := freshOptions(false)
	opts.AllowURL = l.options.AllowURL
	opts.peer = l.peer
	dir := w.source.systemDir
	if err := w.source.DB.Close(); err != nil {
		t.Fatal(err)
	}
	src, err := freshSource(t.Context(), dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer src.DB.Close()
	if src.library.peer != l.peer || src.library.options.peer != nil || !src.library.hasIdentity() {
		t.Fatal("request authority not handed to private library")
	}
	next, err := src.load(t.Context(), nil)
	if err != nil || next.generation != w.list.generation || len(next.requestIdentities) != 0 {
		t.Fatal("reopened library trusted a previous receipt")
	}
}

func TestDeviceFlowScope(t *testing.T) {
	for _, test := range []string{"foreign", "bad_id", "invalid_revision", "ambiguous", "replaced", "changed_facts", "stand", "pin"} {
		t.Run(test, func(t *testing.T) {
			w, _ := importedDevice(t, deviceFlowCase{})
			l := w.source.library
			r := w.list.generation
			raw := ownerURL
			id := flowMachineID
			switch test {
			case "foreign":
				raw = "http://two.example.test/sub/b"
			case "bad_id":
				id = "bad id"
			case "invalid_revision":
				r = 0
			case "ambiguous":
				l.identity = func(int64, int64, string) http.Header { t.Fatal("consulted second authority"); return nil }
			case "replaced":
				replacement := *l.peer.source
				l.peer.source = &replacement
				if w.currentPeerLaunch() {
					t.Fatal("new authority inherited previous receipt")
				}
				return
			case "changed_facts":
				l.peer.source.facts.machineID = ""
				if w.currentPeerLaunch() {
					t.Fatal("missing source inherited previous receipt")
				}
				return
			case "stand":
				l.options.allowPlan = localRelayPlan
			case "pin":
				l.peer.pin = [32]byte{}
			}
			if s, h := l.authorizedDevice(r, 1, raw, id); s != nil || h != "" {
				t.Fatal("outside authorized scope")
			}
		})
	}
}

func TestDeviceFlowPortChange(t *testing.T) {
	w := linkedDeviceWindow(t)
	l := w.source.library
	const next = "http://one.example.test:8080/sub/b"
	ownerReply(w, flowMachineID, next, libA)
	l.identity = nil
	l.options.AllowURL = func(raw string) bool { return raw == ownerURL || raw == next }
	l.peer = refusingPeer()
	l.peer.source = &subscriptionDevice{facts: deviceFacts{platform: "linux", machineID: flowMachineID}, allow: func(_, _ int64, raw, id string) bool { return raw == ownerURL && id == flowMachineID }}
	dial := l.options.Fetcher.DialContext
	var calls atomic.Int32
	l.options.Fetcher.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		calls.Add(1)
		return dial(ctx, network, addr)
	}
	rev := w.list.generation
	importText(t, w, ownerURL)
	if calls.Load() != 1 || rev != w.list.generation || len(w.list.requestIdentities) != 0 {
		t.Fatal("redirect to another port was allowed")
	}
}
