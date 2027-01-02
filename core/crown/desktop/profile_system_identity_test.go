package desktop

import (
	"context"
	"errors"
	"net"
	"runtime"
	"sync/atomic"
	"testing"

	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

const systemTestUUID = "AbCdEf01-2345-6789-ABCD-EF0123456789"

func systemTestFacts() deviceFacts {
	if runtime.GOOS == "linux" {
		return deviceFacts{platform: "linux", machineID: flowMachineID}
	}
	return deviceFacts{platform: runtime.GOOS, uniqueID: systemTestUUID}
}

// The read callback is always injected, including on refusal paths.
// Neither a real platform identifier nor an external service is needed.
func systemTestOwner(t *testing.T, w *profileWindow, read func() (deviceFacts, error), grant func(int64, int64, string) bool) LibraryOptions {
	t.Helper()
	opts, _ := upgradeBindingOptions(t, w)
	opts.peer.source = &subscriptionDevice{allow: func(rev, id int64, raw, value string) bool {
		return rev > 0 && id == 1 && raw == ownerURL && (value == systemTestFacts().hardwareID() || value == upgradeFlowID || value == ownerNext)
	}}
	opts.system = &systemDevicePolicy{permit: grant, read: read}
	return opts
}

func TestSystemIdentityLibrary(t *testing.T) {
	w := linkedDeviceWindow(t)
	var calls atomic.Int32
	var granted atomic.Bool
	granted.Store(true)
	opts := systemTestOwner(t, w, func() (deviceFacts, error) { calls.Add(1); return systemTestFacts(), nil }, func(rev, id int64, raw string) bool {
		return granted.Load() && rev > 0 && id == 1 && raw == ownerURL
	})
	expected := systemTestFacts().hardwareID()
	for round := int32(1); round <= 2; round++ {
		src, err := NewLibrarySource(t.Context(), w.source.DB, nil, opts)
		qtClientOK(t, err)
		w.source.library = src.library
		if calls.Load() != round-1 || src.library.options.system != nil {
			t.Fatal("eager read or retained reader in options")
		}
		for _, body := range []string{libA, libB} {
			rev := w.list.generation
			ownerReply(w, expected, "", body)
			src.library.identity = nil
			importText(t, w, ownerURL)
			a := w.list.requestIdentities[1]
			if w.list.generation != rev+1 || a.custom || a.request.HWID != expected || a.source != src.library.peer.source || calls.Load() != round {
				t.Fatal("session identity not preserved")
			}
			ownerDecision(t, w, peerGranted, expected, true)
			// Another independently admissible value cannot replace the one read.
			a.request.HWID = ownerNext
			if a.stillAllowed(src.library, w.list.generation) {
				t.Fatal("unobserved device accepted")
			}
			if calls.Load() != round {
				t.Fatal("roster consulted operating system")
			}
		}
		granted.Store(false)
		ownerDecision(t, w, peerGranted, expected, false)
		granted.Store(true)
		ownerDecision(t, w, peerGranted, expected, false)
		if len(w.list.requestIdentities) != 0 {
			t.Fatal("withdrawal retained evidence")
		}
	}
}

func TestSystemIdentityScope(t *testing.T) {
	w := linkedDeviceWindow(t)
	var calls atomic.Int32
	var granted atomic.Bool
	opts := systemTestOwner(t, w, func() (deviceFacts, error) { calls.Add(1); return systemTestFacts(), nil }, func(int64, int64, string) bool { return granted.Load() })
	src, err := NewLibrarySource(t.Context(), w.source.DB, nil, opts)
	qtClientOK(t, err)
	l := src.library
	r := w.list.generation
	group := subscription.Group{ID: 1, URL: ownerURL}
	forged := acceptedRequestIdentity{group: 1, source: l.peer.source, request: telemetry.Subscription{URL: ownerURL, HWID: ownerNext}}
	granted.Store(true)
	if forged.stillAllowed(l, r) || calls.Load() != 0 {
		t.Fatal("owner initialized or accepted an unread identity")
	}
	granted.Store(false)
	var a acceptedRequestIdentity
	if l.requestHeaders(r, group, requestSettings{}, &a) != nil {
		t.Fatal("missing approval")
	}
	granted.Store(true)
	foreign := subscription.Group{ID: 1, URL: "http://two.example.test/sub/b"}
	if l.requestHeaders(r, foreign, requestSettings{}, &a) != nil || l.requestHeaders(0, group, requestSettings{}, &a) != nil {
		t.Fatal("invalid scope")
	}
	// A group or global override cannot trigger a hardware lookup.
	if got := l.requestHeaders(r, group, requestSettings{hwid: ownerNext}, &a); got.Get("X-Hwid") != ownerNext || !a.custom || !a.stillAllowed(l, r) {
		t.Fatal("override rejected")
	}
	if calls.Load() != 0 {
		t.Fatal("unnecessary system read")
	}
	qtClientOK(t, opts.upgrade.session.Close())
	var next acceptedRequestIdentity
	if l.requestHeaders(r, group, requestSettings{}, &next) != nil || calls.Load() != 0 {
		t.Fatal("read after session close")
	}
}

func TestSystemIdentityFailure(t *testing.T) {
	w := linkedDeviceWindow(t)
	var calls atomic.Int32
	for _, reason := range []string{"error", "wrong_platform", "persisted_override", "unusable", "denied_value", "withdrawn_during_read", "absent"} {
		t.Run(reason, func(t *testing.T) {
			var granted atomic.Bool
			granted.Store(true)
			calls.Store(0)
			opts := systemTestOwner(t, w, func() (deviceFacts, error) {
				calls.Add(1)
				facts := systemTestFacts()
				switch reason {
				case "error":
					return facts, errors.New("private synthetic error")
				case "wrong_platform":
					facts.platform = "different"
				case "persisted_override":
					facts.persistedID = flowMachineID
				case "unusable":
					facts.machineID = string(make([]byte, 257))
					facts.uniqueID = "bad"
				case "withdrawn_during_read":
					granted.Store(false)
				case "absent":
					facts = deviceFacts{platform: runtime.GOOS}
				}
				return facts, nil
			}, func(int64, int64, string) bool { return granted.Load() })
			if reason == "denied_value" {
				opts.peer.source.allow = func(int64, int64, string, string) bool { return false }
			}
			src, err := NewLibrarySource(t.Context(), w.source.DB, nil, opts)
			qtClientOK(t, err)
			l := src.library
			var want string
			if reason == "absent" && runtime.GOOS == "linux" {
				want = upgradeFlowID
			}
			for range 2 {
				var a acceptedRequestIdentity
				got := l.requestHeaders(w.list.generation, subscription.Group{ID: 1, URL: ownerURL}, requestSettings{}, &a)
				if got.Get("X-Hwid") != want || (a.source != nil) != (want != "") || calls.Load() != 1 {
					t.Fatal("partial result, unexpected fallback or repeated read")
				}
			}
		})
	}
}

func TestSystemIdentityCommit(t *testing.T) {
	w := linkedDeviceWindow(t)
	var granted atomic.Bool
	granted.Store(true)
	opts := systemTestOwner(t, w, func() (deviceFacts, error) { return systemTestFacts(), nil }, func(int64, int64, string) bool { return granted.Load() })
	src, err := NewLibrarySource(t.Context(), w.source.DB, nil, opts)
	qtClientOK(t, err)
	l := src.library
	w.source.library = l
	expected := systemTestFacts().hardwareID()
	ownerReply(w, expected, "", libA)
	l.identity = nil
	rev := w.list.generation
	dial := l.options.Fetcher.DialContext
	l.options.Fetcher.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		granted.Store(false)
		return dial(ctx, network, addr)
	}
	importText(t, w, ownerURL)
	if granted.Load() || w.list.generation != rev || len(w.list.requestIdentities) != 0 {
		t.Fatal("withdrawn read reached commit")
	}
}

func TestSystemIdentityPolicy(t *testing.T) {
	w := linkedDeviceWindow(t)
	opts, _ := upgradeBindingOptions(t, w)
	for _, reason := range []string{"mixed", "no_grant", "no_upgrade", "no_pin", "stand"} {
		t.Run(reason, func(t *testing.T) {
			o := opts
			p := *opts.peer
			o.peer = &p
			p.source = &subscriptionDevice{allow: opts.peer.source.allow}
			o.system = &systemDevicePolicy{permit: func(int64, int64, string) bool { return true }, read: func() (deviceFacts, error) { t.Fatal("system reader consulted"); return deviceFacts{}, nil }}
			switch reason {
			case "mixed":
				p.source.facts = systemTestFacts()
			case "no_grant":
				o.system.permit = nil
			case "no_upgrade":
				o.upgrade = nil
			case "no_pin":
				p.pin = [32]byte{}
			case "stand":
				o.allowPlan = localRelayPlan
			}
			if p, err := o.libraryPeer(t.Context()); err == nil || p != nil {
				t.Fatal("invalid system policy accepted")
			}
		})
	}
	if !telemetry.IsOwn(ownerURL, telemetry.Std().Config().DomainHashes) {
		t.Fatal("invalid test configuration")
	}
}

func TestSystemIdentityConcurrent(t *testing.T) {
	var calls atomic.Int32
	begin := make(chan struct{})
	ready := make(chan struct{})
	policy := systemDevicePolicy{permit: func(int64, int64, string) bool { return true }, read: func() (deviceFacts, error) {
		if calls.Add(1) == 1 {
			close(ready)
		}
		<-begin
		return systemTestFacts(), nil
	}}
	s := policy.bind("", func() bool { return true })
	const workers = 16
	answers := make(chan string, workers)
	for range workers {
		go func() { answers <- s.value() }()
	}
	<-ready
	if s.resolved.Load() != nil {
		t.Error("published incomplete lookup")
	}
	close(begin)
	for range workers {
		if <-answers != systemTestFacts().hardwareID() {
			t.Error("unstable result")
		}
	}
	if calls.Load() != 1 || s.resolved.Load() == nil {
		t.Fatal("lookup count or publication")
	}
}
