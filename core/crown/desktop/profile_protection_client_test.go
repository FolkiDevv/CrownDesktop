package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ThroneCore/crown/desktop/connection"
)

func TestClientProtectionUnavailable(t *testing.T) {
	f := newProtectionFixture(t)
	src := &f.source
	src.systemDir = t.TempDir()
	src.protection = src.clientProtection()
	if src.protection != nil || src.openProtection(t.Context()) != nil {
		t.Fatal("an unqualified installation must still open for proxy use")
	}
	if v := f.protectionView(); v.Grant != connection.GrantUnsupported || v.TunAvailable || v.KillAvailable || v.CanRequest {
		t.Fatal("advertised unavailable protection")
	}
	list, err := src.load(t.Context(), nil)
	if err != nil || list.system || list.protection.Tun || list.port == 0 {
		t.Fatal("lost proxy choice", err)
	}
	f.list = list
	routePlan(t, f.profileWindow)

	path := filepath.Join(src.systemDir, protectionRecord)
	if err := os.WriteFile(path, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := src.openProtection(t.Context()); !errors.Is(err, errProxyRestore) {
		t.Fatal("pending recovery did not block startup", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "pending" {
		t.Fatal("changed the pending record")
	}
}

func TestClientProtectionSavedTunUnavailable(t *testing.T) {
	f := newProtectionFixture(t)
	f.save(t, `"tun":true`)
	src := &f.source
	src.systemDir = t.TempDir()
	src.protection = src.clientProtection()
	if err := src.openProtection(t.Context()); err != nil {
		t.Fatal(err)
	}
	list, err := src.load(t.Context(), nil)
	if err != nil || !list.protection.Tun || list.system {
		t.Fatal("lost saved TUN", err)
	}
	if err := src.run(t.Context(), list, nil); !errors.Is(err, connection.ErrTunUnavailable) {
		t.Fatal("unavailable TUN did not refuse connection", err)
	}
	after, err := src.load(t.Context(), nil)
	if err != nil || !after.protection.Tun || after.generation != list.generation || f.starts != 0 {
		t.Fatal("changed the saved method after refusal", err)
	}
}
