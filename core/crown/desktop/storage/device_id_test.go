package storage

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	upgradeDeviceID = "A1B2c3D4e5F60789AbCdEf0123456789"
	upgradeOtherID  = "F0e1D2c3B4a59687FEED0123456789ab"
)

// A nil value means Qt never created the file. An empty file is different.
func writeUpgradeDevice(t *testing.T, dir string, raw []byte) {
	t.Helper()
	path := filepath.Join(dir, "hwid")
	if raw == nil {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func upgradeDeviceFixture(t *testing.T, raw []byte) (*Session, *ReturnPoint) {
	t.Helper()
	dir := makeProfile(t, t.TempDir(), "subscriptions")
	writeUpgradeDevice(t, dir, raw)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	rp, _, err := s.Begin(testSupport())
	if err != nil || rp.Reference() == "" {
		t.Fatal("could not pin synthetic Qt profile")
	}
	return s, rp
}

func rejectUpgradeDevice(t *testing.T, s *Session, rp *ReturnPoint) {
	t.Helper()
	before := treeHash(t, s.ConfigDir)
	got, err := s.PersistedDeviceID(rp)
	if err == nil || got != "" {
		t.Fatal("untrusted device accepted or returned with an error")
	}
	for _, id := range []string{upgradeDeviceID, upgradeOtherID} {
		if strings.Contains(strings.ToLower(err.Error()), strings.ToLower(id[:12])) {
			t.Fatal("device data in diagnostics")
		}
	}
	if treeHash(t, s.ConfigDir) != before {
		t.Fatal("device rejection modified the profile")
	}
}

func TestUpgradeDeviceRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  []byte
		want string
	}{
		{"existing", []byte(upgradeDeviceID), upgradeDeviceID},
		{"whitespace", []byte(" \t" + upgradeDeviceID + "\r\n"), upgradeDeviceID},
		{"absent", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, rp := upgradeDeviceFixture(t, tc.raw)
			before := treeHash(t, s.ConfigDir)
			got, err := s.PersistedDeviceID(rp)
			if err != nil || got != tc.want {
				t.Fatal("did not preserve Qt's device identity")
			}
			if treeHash(t, s.ConfigDir) != before {
				t.Fatal("reading device data modified the profile")
			}
			if tc.raw == nil {
				for _, dir := range []string{s.ConfigDir, filepath.Join(rp.Dir, "files")} {
					if _, err := os.Lstat(filepath.Join(dir, "hwid")); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("missing device ID was generated")
					}
				}
			}
		})
	}
}

func TestUpgradeDeviceChanged(t *testing.T) {
	for _, tc := range []struct {
		name        string
		saved, live []byte
	}{
		{"replaced", []byte(upgradeDeviceID), []byte(upgradeOtherID)},
		{"case", []byte(upgradeDeviceID), []byte(strings.ToLower(upgradeDeviceID))},
		{"inserted", nil, []byte(upgradeOtherID)},
		{"lost", []byte(upgradeDeviceID), nil},
		{"damaged", []byte(upgradeDeviceID), []byte(upgradeDeviceID + "!")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, rp := upgradeDeviceFixture(t, tc.saved)
			writeUpgradeDevice(t, s.ConfigDir, tc.live)
			rejectUpgradeDevice(t, s, rp)
		})
	}
}

func TestUpgradeDeviceMalformed(t *testing.T) {
	// Equal files must still pass format and size checks independently of the pin.
	for _, tc := range []struct{ name, raw string }{
		{"empty", ""},
		{"blank", " \r\n"},
		{"short", upgradeDeviceID[:31]},
		{"long", upgradeDeviceID + "0"},
		{"nonhex", upgradeDeviceID[:31] + "G"},
		{"embedded", upgradeDeviceID[:16] + "\n" + upgradeDeviceID[16:]},
		{"nul", upgradeDeviceID + "\x00"},
		{"oversize", upgradeDeviceID + strings.Repeat(" ", 1<<16)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, rp := upgradeDeviceFixture(t, []byte(tc.raw))
			rejectUpgradeDevice(t, s, rp)
		})
	}
}

func TestUpgradeDeviceTrust(t *testing.T) {
	s, rp := upgradeDeviceFixture(t, []byte(upgradeDeviceID))
	rejectUpgradeDevice(t, s, nil)
	altered := *rp
	altered.Created++
	rejectUpgradeDevice(t, s, &altered)
	_, foreign := upgradeDeviceFixture(t, []byte(upgradeDeviceID))
	rejectUpgradeDevice(t, s, foreign)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rejectUpgradeDevice(t, s, rp)
}

func TestUpgradeDeviceHardLinks(t *testing.T) {
	for _, which := range []string{"live", "pinned"} {
		t.Run(which, func(t *testing.T) {
			s, rp := upgradeDeviceFixture(t, []byte(upgradeDeviceID))
			dir := s.ConfigDir
			if which == "pinned" {
				dir = filepath.Join(rp.Dir, "files")
			}
			if err := os.Link(filepath.Join(dir, "hwid"), filepath.Join(t.TempDir(), "alias")); err != nil {
				t.Fatal(err)
			}
			rejectUpgradeDevice(t, s, rp)
		})
	}
}

func TestUpgradeDeviceRestore(t *testing.T) {
	s, rp := upgradeDeviceFixture(t, []byte(upgradeDeviceID))
	ref := rp.Reference()
	writeUpgradeDevice(t, s.ConfigDir, []byte(upgradeOtherID))
	setLive(t, s.ConfigDir, "CREATE TABLE crown_go_only (x)")
	rejectUpgradeDevice(t, s, rp)
	choice, err := s.ExportForReturn(filepath.Join(t.TempDir(), "portable.thrn"))
	if err != nil {
		t.Fatal("export failed")
	}
	data, err := os.ReadFile(choice.ExportPath)
	if err != nil || bytes.Contains(data, []byte(upgradeDeviceID)) || bytes.Contains(data, []byte(upgradeOtherID)) {
		t.Fatal("unreadable export or device data in portable archive")
	}
	choice.Confirmed = true
	if err := s.RestoreReturnPoint(rp, choice); err != nil {
		t.Fatal("explicit portable restore failed")
	}
	if qtRead(t, s.ConfigDir, "SELECT COUNT(*) FROM sqlite_master WHERE name='crown_go_only'") != "0" {
		t.Fatal("portable data not restored")
	}
	got, err := os.ReadFile(filepath.Join(s.ConfigDir, "hwid"))
	if err != nil || string(got) != upgradeOtherID {
		t.Fatal("portable restore rewound the local device")
	}
	// The original pin remains intact but cannot authorize a different device.
	point, err := s.LoadReturnPoint(ref)
	if err != nil {
		t.Fatal("original return point damaged")
	}
	rejectUpgradeDevice(t, s, point)
}
