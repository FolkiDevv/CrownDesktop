package desktop

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

type syntheticDeviceKey struct {
	raw               []byte
	kind              uint32
	readErr, closeErr error
	reads, closes     int
}

func (k *syntheticDeviceKey) GetValue(name string, buf []byte) (int, uint32, error) {
	k.reads++
	if name != "MachineGuid" {
		return 0, 0, errors.New("unexpected registry value")
	}
	if len(buf) < len(k.raw) {
		return len(k.raw), k.kind, registry.ErrShortBuffer
	}
	return copy(buf, k.raw), k.kind, k.readErr
}

func (k *syntheticDeviceKey) Close() error {
	k.closes++
	return k.closeErr
}

func syntheticDeviceString(s string) []byte {
	b := make([]byte, (len(s)+1)*2)
	for i := 0; i < len(s); i++ {
		b[2*i] = s[i]
	}
	return b
}

func TestSystemWindowsMachineGuid(t *testing.T) {
	for _, id := range []string{"{F0fABb01-CCcc-1234-aa00-abCD12345678}", "Synthetic-Device-01-Aa", strings.Repeat("a", 999)} {
		key := &syntheticDeviceKey{raw: syntheticDeviceString(id), kind: registry.SZ}
		f, err := windowsDeviceFacts(key, nil, func() (string, error) {
			t.Fatal("looked up a host despite an existing identity")
			return "", nil
		})
		if err != nil || f != (deviceFacts{platform: "windows", uniqueID: id}) || f.hardwareID() != id {
			t.Fatal("registry identity was lost or reformatted")
		}
		if key.reads != 1 || key.closes != 1 {
			t.Fatal("unexpected registry access")
		}
	}
}

func TestSystemWindowsAbsent(t *testing.T) {
	for _, name := range []string{"key", "value"} {
		t.Run(name, func(t *testing.T) {
			key := &syntheticDeviceKey{readErr: registry.ErrNotExist}
			var openErr error
			wantReads := 1
			if name == "key" {
				openErr = registry.ErrNotExist
				wantReads = 0
			}
			calls := 0
			f, err := windowsDeviceFacts(key, openErr, func() (string, error) {
				calls++
				if key.closes != wantReads {
					t.Fatal("registry still open at fallback")
				}
				return "Fixture-DnsName", nil
			})
			if err != nil || calls != 1 || key.reads != wantReads || f.hardwareID() != "Fixture-DnsName-windows" || f.uniqueID != "" {
				t.Fatal("wrong fallback for missing MachineGuid")
			}
		})
	}
}

func TestSystemWindowsAmbiguous(t *testing.T) {
	denied := errors.New("sensitive source details")
	valid := syntheticDeviceString("Fixture")
	wide := syntheticDeviceString("Fixture")
	wide[1] = 1
	for _, tc := range []struct {
		name    string
		openErr error
		key     syntheticDeviceKey
	}{
		{"open", denied, syntheticDeviceKey{}},
		{"read", nil, syntheticDeviceKey{raw: valid, kind: registry.SZ, readErr: denied}},
		{"close", nil, syntheticDeviceKey{raw: valid, kind: registry.SZ, closeErr: denied}},
		{"missing-close", nil, syntheticDeviceKey{readErr: registry.ErrNotExist, closeErr: denied}},
		{"binary", nil, syntheticDeviceKey{raw: valid, kind: registry.BINARY}},
		{"expandable", nil, syntheticDeviceKey{raw: valid, kind: registry.EXPAND_SZ}},
		{"empty", nil, syntheticDeviceKey{raw: syntheticDeviceString(""), kind: registry.SZ}},
		{"odd", nil, syntheticDeviceKey{raw: valid[:len(valid)-1], kind: registry.SZ}},
		{"unterminated", nil, syntheticDeviceKey{raw: valid[:len(valid)-2], kind: registry.SZ}},
		{"embedded", nil, syntheticDeviceKey{raw: syntheticDeviceString("Fixture\x00suffix"), kind: registry.SZ}},
		{"wide", nil, syntheticDeviceKey{raw: wide, kind: registry.SZ}},
		{"padded", nil, syntheticDeviceKey{raw: syntheticDeviceString("Fixture "), kind: registry.SZ}},
		{"control", nil, syntheticDeviceKey{raw: syntheticDeviceString("Fixture\nother"), kind: registry.SZ}},
		{"overflow", nil, syntheticDeviceKey{raw: syntheticDeviceString(strings.Repeat("a", 1000)), kind: registry.SZ}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := windowsDeviceFacts(&tc.key, tc.openErr, func() (string, error) {
				t.Fatal("ambiguous registry result triggered fallback")
				return "", nil
			})
			if err != errProfileData || f != (deviceFacts{}) {
				t.Fatal("registry failure disclosed details or supplied an identity")
			}
			want := 1
			if tc.openErr != nil {
				want = 0
			}
			if tc.key.reads != want || tc.key.closes != want {
				t.Fatal("unexpected registry access on error")
			}
		})
	}
}

func TestSystemWindowsInvalidHost(t *testing.T) {
	for _, tc := range []struct {
		host string
		err  error
	}{
		{"Fixture", errors.New("sensitive host details")},
		{"", nil},
		{" padded", nil},
		{"Fixture\x00hidden", nil},
		{"Fïxture", nil},
		{strings.Repeat("a", 992), nil},
	} {
		f, err := windowsDeviceFacts(nil, registry.ErrNotExist, func() (string, error) {
			return tc.host, tc.err
		})
		if err != errProfileData || f != (deviceFacts{}) {
			t.Fatal("invalid host disclosed details or supplied an identity")
		}
	}
}
