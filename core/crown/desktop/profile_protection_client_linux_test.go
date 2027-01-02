//go:build linux && !android

package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/internal/capcheck"
)

func TestLinuxClientProtectionRegistration(t *testing.T) {
	f := newProtectionFixture(t)
	src := &f.source
	src.systemDir = t.TempDir()
	src.protection = nil
	f.grant = connection.GrantMissing
	recovers := f.recovers
	var owner *linuxRecovery
	src.protection = src.linuxClientProtection(func(root string, recovery protectionRecovery) (*protectionPlatform, error) {
		r, ok := recovery.(*linuxRecovery)
		if root != src.systemDir || !ok || r == nil || owner != nil {
			t.Fatal("expected one Linux recovery owner for the library root")
		}
		owner = r
		return f.b, nil
	})
	if src.protection != f.b || owner == nil || f.recovers != recovers {
		t.Fatal("registration did not preserve the provider for startup")
	}
	if err := src.openProtection(t.Context()); err != nil || f.recovers != recovers+1 || f.asks != 0 || !f.protectionView().CanRequest {
		t.Fatal("provider not recovered and checked at startup", err)
	}
	f.save(t, `"grant":true`, `"tun":true`)
	cancel, updates, done := f.connect(t)
	if sample := protectionReceive(t, updates); sample.latency == 0 || f.requestConfig.Mode != connection.ModeTun {
		t.Fatal("missing verified TUN session")
	}
	cancel()
	if !errors.Is(protectionReceive(t, done), context.Canceled) || f.restores != 1 {
		t.Fatal("session did not restore")
	}
}

func TestLinuxClientProtectionRefusal(t *testing.T) {
	src := ProfileSource{systemDir: t.TempDir(), library: &profileLibrary{}}
	calls := 0
	refuse := func(string, protectionRecovery) (*protectionPlatform, error) {
		calls++
		return &protectionPlatform{}, connection.ErrUnsupported
	}
	if src.linuxClientProtection(refuse) != nil || calls != 1 {
		t.Fatal("accepted a failed constructor")
	}
	src.library.options = freshOptions(true)
	if src.linuxClientProtection(refuse) != nil || calls != 1 {
		t.Fatal("stand reached the Linux constructor")
	}
	src.library = nil
	if src.linuxClientProtection(refuse) != nil || calls != 1 {
		t.Fatal("detached source reached the Linux constructor")
	}
}

func TestLinuxGrantReportMissing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "library")
	src, err := freshSource(t.Context(), dir, freshOptions(false))
	if err != nil {
		t.Fatal(err)
	}
	defer src.DB.Close()
	src.systemDir = dir
	before, err := src.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	src.protection = linuxGrantReport(func(context.Context) (capcheck.Check, error) {
		calls++
		device, admin := true, false
		return capcheck.Check{Euid: 1000, Ruid: 1000, Result: capcheck.Result{TunDevice: &device, NetAdmin: &admin}}, nil
	})
	if err := src.openProtection(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b := src.protection; b.ready() || b.grant != nil || b.launch != nil || b.recovery != nil || b.guard != nil || b.journal != nil {
		t.Fatal("diagnostics acquired control of protection")
	}
	w := &profileWindow{source: src, list: before}
	w.state.Visible = true
	v := w.protectionView()
	if !v.Editable || v.Grant != connection.GrantMissing || v.CanRequest || v.TunAvailable || v.KillAvailable || v.Error != "" {
		t.Fatal("expected a read-only missing permission on an empty library")
	}
	for _, field := range []string{"grant", "tun"} {
		raw := `{"revision":"` + v.Revision + `","` + field + `":true}`
		if _, _, issue := v.edit([]byte(raw)); issue != "unsupported" {
			t.Fatal("accepted", field)
		}
	}
	saved := before
	saved.protection.Tun = true
	if err := src.run(t.Context(), saved, nil); !errors.Is(err, connection.ErrTunUnavailable) {
		t.Fatal("a saved TUN choice must fail closed", err)
	}
	if after, err := src.load(t.Context(), nil); err != nil || after.settings != before.settings || after.generation != before.generation {
		t.Fatal("diagnostics changed the profile", err)
	}
	path := filepath.Join(dir, protectionRecord)
	if err := os.WriteFile(path, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := src.openProtection(t.Context()); !errors.Is(err, errProxyRestore) || calls != 1 {
		t.Fatal("pending recovery must precede diagnostics", err, calls)
	}
}

func TestLinuxGrantReportUnverified(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name          string
		device, admin *bool
		euid          int
		err           error
	}{
		{"device unavailable", &no, &no, 1000, nil},
		{"device unknown", nil, &no, 1000, nil},
		{"admin unknown", &yes, nil, 1000, nil},
		{"partial capabilities", &yes, &yes, 1000, nil},
		{"root", &yes, &yes, 0, nil},
		{"wrong identity", &yes, &no, 1001, nil},
		{"check failed", &yes, &no, 1000, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := linuxGrantReport(func(context.Context) (capcheck.Check, error) {
				return capcheck.Check{Euid: tc.euid, Ruid: 1000, Nftables: &yes,
					Result: capcheck.Result{TunDevice: tc.device, NetAdmin: tc.admin}}, tc.err
			})
			if got := b.diagnose(t.Context()); got != connection.GrantUnsupported {
				t.Fatal(got)
			}
		})
	}
}
