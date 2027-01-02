package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const (
	linuxTestMachine = "0123456789abcdefABCDEF0123456789"
	linuxTestBus     = "FEDCBA9876543210fedcba9876543210"
	linuxTestEtcFile = "etc/machine-id"
	linuxTestBusFile = "var/lib/dbus/machine-id"
)

func writeLinuxTestID(t *testing.T, root, name, value string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSystemLinuxOrder(t *testing.T) {
	machine := deviceFacts{platform: "linux", machineID: linuxTestMachine}
	bus := deviceFacts{platform: "linux", dbusID: linuxTestBus}
	empty := deviceFacts{platform: "linux"}
	for _, tc := range []struct {
		name, primary, secondary string
		want                     deviceFacts
	}{
		{"priority", "\t" + linuxTestMachine + "\r\n", linuxTestBus, machine},
		{"boundary", linuxTestMachine + strings.Repeat(" ", 224), linuxTestBus, machine},
		{"unused_oversize", linuxTestMachine, strings.Repeat("a", 257), machine},
		{"uninitialized", "uninitialized\n", " " + linuxTestBus + "\n", bus},
		{"empty", "", linuxTestBus, bus},
		{"invalid_hex", linuxTestMachine[1:] + "z", linuxTestBus, bus},
		{"multiple", linuxTestMachine + "\n" + linuxTestBus, linuxTestBus, bus},
		{"no_usable_id", "unknown", "", empty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeLinuxTestID(t, root, linuxTestEtcFile, tc.primary)
			writeLinuxTestID(t, root, linuxTestBusFile, tc.secondary)
			got, err := linuxDeviceFacts(root)
			if err != nil || got != tc.want {
				t.Fatal("wrong Linux source or spelling")
			}
		})
	}
}

func TestSystemLinuxAbsent(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"", "etc", "var/lib/dbus"} {
		if name != "" {
			if err := os.MkdirAll(filepath.Join(root, name), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		got, err := linuxDeviceFacts(root)
		if err != nil || got != (deviceFacts{platform: "linux"}) {
			t.Fatal("missing source blocked the verified fallback")
		}
		got.persistedID = linuxTestMachine
		if got.hardwareID() != linuxTestMachine {
			t.Fatal("verified fallback lost")
		}
	}
	writeLinuxTestID(t, root, linuxTestBusFile, linuxTestBus)
	got, err := linuxDeviceFacts(root)
	if err != nil || got != (deviceFacts{platform: "linux", dbusID: linuxTestBus}) {
		t.Fatal("missing first source blocked D-Bus")
	}
}

func TestSystemLinuxRejectAmbiguous(t *testing.T) {
	for _, name := range []string{linuxTestEtcFile, linuxTestBusFile} {
		for _, kind := range []string{"oversize", "fifo", "directory", "symlink", "dangling", "hardlink", "parent_link", "parent_file"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				root := t.TempDir()
				if name == linuxTestEtcFile {
					writeLinuxTestID(t, root, linuxTestBusFile, linuxTestBus)
				} else {
					writeLinuxTestID(t, root, linuxTestEtcFile, "uninitialized")
				}
				path := filepath.Join(root, name)
				parent := filepath.Dir(path)
				other := t.TempDir()
				writeLinuxTestID(t, other, "machine-id", linuxTestMachine)
				if err := os.MkdirAll(filepath.Dir(parent), 0o700); err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(kind, "parent_") {
					if err := os.Mkdir(parent, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				var err error
				switch kind {
				case "oversize":
					writeLinuxTestID(t, root, name, linuxTestMachine+strings.Repeat(" ", 225))
				case "fifo":
					err = unix.Mkfifo(path, 0o600)
				case "directory":
					err = os.Mkdir(path, 0o700)
				case "symlink":
					err = os.Symlink(filepath.Join(other, "machine-id"), path)
				case "dangling":
					err = os.Symlink(filepath.Join(other, "missing"), path)
				case "hardlink":
					err = os.Link(filepath.Join(other, "machine-id"), path)
				case "parent_link":
					err = os.Symlink(other, parent)
				case "parent_file":
					err = os.WriteFile(parent, nil, 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
				got, err := linuxDeviceFacts(root)
				if err != errProfileData || got != (deviceFacts{}) {
					t.Fatal("unsafe or ambiguous source allowed an identity or fallback")
				}
			})
		}
	}
}
