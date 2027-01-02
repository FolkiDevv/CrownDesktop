package desktop

import (
	"strings"
	"testing"
)

func TestDeviceSourceOpaque(t *testing.T) {
	const opaque = "{Synthetic-Device-01-Aa}"
	for _, platform := range []string{"windows", "darwin"} {
		f := deviceFacts{platform: platform, uniqueID: opaque, host: "Fixture", productType: "Test", persistedID: strings.Repeat("a", 32)}
		if f.hardwareID() != opaque {
			t.Fatal("opaque identity was reformatted", platform)
		}
		f.uniqueID = strings.Repeat("x", 999)
		if f.hardwareID() != f.uniqueID {
			t.Fatal("valid value was truncated", platform)
		}
		for _, bad := range []string{" ", " leading", "trailing ", "line\r\nother", "a\x00b", "a\x7fb", "a\tb", "synthetic-é", strings.Repeat("x", 1000)} {
			f.uniqueID = bad
			if f.hardwareID() != "" {
				t.Fatal("unsafe identity accepted or silently replaced", platform)
			}
		}
	}
}

func TestDeviceSourceFallback(t *testing.T) {
	f := deviceFacts{platform: "windows", host: "Synthetic-Node", productType: "TestOS"}
	if f.hardwareID() != "Synthetic-Node-TestOS" {
		t.Fatal("wrong Windows fallback")
	}
	for _, bad := range []string{"", " ", " leading", "trailing ", "x\ny", "x\x00", "é", strings.Repeat("x", 998)} {
		broken := f
		broken.host = bad
		if broken.hardwareID() != "" {
			t.Fatal("invalid fallback host")
		}
		broken = f
		broken.productType = bad
		if broken.hardwareID() != "" {
			t.Fatal("invalid fallback product")
		}
	}
	f.persistedID = strings.Repeat("b", 32)
	f.machineID = f.persistedID
	f.platform = "darwin"
	if f.hardwareID() != "" {
		t.Fatal("macOS used a fallback")
	}
	f.uniqueID = "Synthetic"
	for _, unknown := range []string{"", "Windows", "darwin ", "other"} {
		f.platform = unknown
		if f.hardwareID() != "" {
			t.Fatal("unknown platform admitted")
		}
	}
}

func TestDeviceSourceLinux(t *testing.T) {
	const machine = "0123456789abcdefABCDEF0123456789"
	dbus, persisted := strings.Repeat("B", 32), strings.Repeat("c", 32)
	f := deviceFacts{platform: "linux", uniqueID: "Synthetic", machineID: " \t" + machine + "\r\n", dbusID: dbus + "\n", persistedID: persisted + "\n"}
	if f.hardwareID() != machine {
		t.Fatal("machine identity lost priority or case")
	}
	for _, bad := range []string{"", "uninitialized\n", machine[1:], machine + "0", machine[:31] + "g", machine[:31] + "-", machine[:31] + "\x00", machine + "\n" + dbus, machine[:30] + "é"} {
		f.machineID = bad
		if f.hardwareID() != dbus {
			t.Fatal("invalid machine ID blocked D-Bus fallback")
		}
	}
	f.dbusID = "not hex"
	if f.hardwareID() != persisted {
		t.Fatal("persisted identity was replaced")
	}
	f.persistedID = "not hex"
	if f.hardwareID() != "" {
		t.Fatal("created or borrowed an identity")
	}
}

func TestDeviceSourceLinuxBound(t *testing.T) {
	exact := strings.Repeat("d", 32)
	limit := exact + strings.Repeat(" ", 224)
	over := limit + "\n"
	f := deviceFacts{platform: "linux", machineID: limit, dbusID: over, persistedID: strings.Repeat("f", 32)}
	if f.hardwareID() != exact {
		t.Fatal("256-byte source or priority rejected")
	}
	f.machineID = over
	f.dbusID = exact
	if f.hardwareID() != "" {
		t.Fatal("ambiguous first source changed identity")
	}
	f.machineID = "uninitialized"
	f.dbusID = over
	if f.hardwareID() != "" {
		t.Fatal("ambiguous D-Bus source changed identity")
	}
	f.dbusID = ""
	f.persistedID = over
	if f.hardwareID() != "" {
		t.Fatal("ambiguous persisted source truncated")
	}
}
