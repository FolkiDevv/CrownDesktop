package desktop

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"ThroneCore/crown/desktop/storage"
)

func upgradeBindingOptions(t *testing.T, w *profileWindow) (LibraryOptions, string) {
	t.Helper()
	root, c := transitionFixture(t)
	qtClientWrite(t, c.dir, "hwid", []byte(upgradeFlowID+"\n"))
	opts := freshOptions(false)
	opts.AllowURL = w.source.library.options.AllowURL
	opts.upgrade = upgradeFlowOpen(t, root, "")
	opts.peer = refusingPeer()
	opts.peer.source = &subscriptionDevice{facts: deviceFacts{platform: "linux"}, allow: func(r, id int64, raw, value string) bool {
		return r > 0 && id == 1 && raw == ownerURL && value == upgradeFlowID
	}}
	return opts, filepath.Join(c.dir, "hwid")
}

func TestUpgradeBindingLibrary(t *testing.T) {
	w := linkedDeviceWindow(t)
	opts, _ := upgradeBindingOptions(t, w)
	src, err := NewLibrarySource(t.Context(), w.source.DB, nil, opts)
	qtClientOK(t, err)
	l := src.library
	if l.peer == nil || l.peer == opts.peer || l.options.upgrade != nil || l.options.peer != nil || opts.peer.source.facts.persistedID != "" {
		t.Fatal("private binding escaped into options or publisher")
	}
	w.source.library = l
	ownerReply(w, upgradeFlowID, "", libA)
	l.identity = nil
	importText(t, w, ownerURL)
	binding := w.list.requestIdentities[1]
	if binding.source != l.peer.source || binding.request.HWID != upgradeFlowID || binding.revision != w.list.generation {
		t.Fatal("missing upgrade evidence")
	}
	opts.peer.decision = func(int64, int64, string) (peerDecision, string) { return peerGranted, upgradeFlowID }
	if d, _ := l.peer.decision(w.list.generation, 1, ownerURL); d != peerGranted {
		t.Fatal("missing independent grant")
	}
	opts.peer.decision = func(int64, int64, string) (peerDecision, string) { return peerRevoked, "" }
	if d, _ := l.peer.decision(w.list.generation, 1, ownerURL); d != peerRevoked {
		t.Fatal("old grant survived withdrawal")
	}
	opts.peer.pin = [32]byte{}
	if binding.stillAllowed(l, w.list.generation) {
		t.Fatal("removed pin did not revoke identity")
	}
}

func TestUpgradeBindingGates(t *testing.T) {
	w := linkedDeviceWindow(t)
	opts, _ := upgradeBindingOptions(t, w)
	for _, name := range []string{"relay", "absent", "invalid", "unapproved", "unknown", "already_bound"} {
		t.Run(name, func(t *testing.T) {
			copy := opts
			p := *opts.peer
			source := *p.source
			p.source = &source
			copy.peer = &p
			switch name {
			case "relay":
				copy.allowPlan = localRelayPlan
			case "absent":
				copy.peer = nil
			case "invalid":
				p.seal = nil
			case "unapproved":
				source.allow = nil
			case "unknown":
				source.facts.platform = "other"
			case "already_bound":
				source.checkFile = func() bool { return true }
			}
			if src, err := NewLibrarySource(t.Context(), w.source.DB, nil, copy); err == nil || src.library != nil {
				t.Fatal("unexpected upgrade authorization")
			}
		})
	}
}

func TestUpgradeBindingFileChange(t *testing.T) {
	for _, when := range []string{"before", "during"} {
		t.Run(when, func(t *testing.T) {
			w := linkedDeviceWindow(t)
			opts, path := upgradeBindingOptions(t, w)
			src, err := NewLibrarySource(t.Context(), w.source.DB, nil, opts)
			qtClientOK(t, err)
			l := src.library
			w.source.library = l
			rev := w.list.generation
			var changed atomic.Bool
			replace := func() error {
				if err := os.WriteFile(path, []byte(flowMachineID+"\n"), 0600); err != nil {
					return err
				}
				changed.Store(true)
				return nil
			}
			if when == "before" {
				qtClientOK(t, replace())
				ownerReply(w, "", "", libA)
			} else {
				ownerReply(w, upgradeFlowID, "", libA)
				dial := l.options.Fetcher.DialContext
				l.options.Fetcher.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					if err := replace(); err != nil {
						return nil, err
					}
					return dial(ctx, network, addr)
				}
			}
			l.identity = nil
			importText(t, w, ownerURL)
			if !changed.Load() || len(w.list.requestIdentities) != 0 || (when == "during" && w.list.generation != rev) || (when == "before" && w.list.generation != rev+1) {
				t.Fatal("changed device accepted or unsigned request mishandled")
			}
			qtClientOK(t, os.WriteFile(path, []byte(upgradeFlowID+"\n"), 0600))
			if l.peer.source.checkFile() || l.peer.source.allow(rev, 1, ownerURL, upgradeFlowID) {
				t.Fatal("restoring bytes revived the old permission")
			}
		})
	}
}

func TestUpgradeBindingExport(t *testing.T) {
	w := linkedDeviceWindow(t)
	opts, _ := upgradeBindingOptions(t, w)
	q := opts.upgrade
	path := filepath.Join(t.TempDir(), "copy.thrn")
	qtClientOK(t, q.Export(t.Context(), path))
	raw, err := os.ReadFile(path)
	qtClientOK(t, err)
	archive, err := storage.ReadArchive(bytes.NewReader(raw))
	qtClientOK(t, err)
	if len(archive.Files) == 0 || archive.Parts() != storage.AllParts {
		t.Fatal("incomplete portable archive")
	}
	for path, data := range archive.Files {
		if filepath.Base(path) == "hwid" || bytes.Contains(bytes.ToLower(data), bytes.ToLower([]byte(upgradeFlowID))) {
			t.Fatal("device in portable archive")
		}
	}
	if !q.session.MatchesDeviceID(q.point) {
		t.Fatal("export modified the pinned identity")
	}
}
