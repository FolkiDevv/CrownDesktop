package crash

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSafeCoreTail(t *testing.T) {
	for _, test := range []struct{ line, kind, diagnostic string }{
		{"panic: RAWVALUE", "go_panic", "<redacted>"},
		{"panic: runtime error: token=RAWVALUE", "go_panic", "runtime error: <redacted>"},
		{"fatal error: panic while printing panic value: RAWVALUE", "go_fatal", "fatal error: <redacted>"},
		{"fatal error: concurrent map writes", "go_fatal", "fatal error: concurrent map writes"},
		{"panic: runtime error: invalid memory address or nil pointer dereference", "go_panic", "runtime error: invalid memory address or nil pointer dereference"},
	} {
		raw := []byte("panic: log only\r\n" + test.line + "\r\n/private/file\r\nRAWVALUE\r\n")
		old, ok := FromCoreStderr(raw, 2, 7*time.Second)
		if !ok {
			t.Fatal("fixture")
		}
		safe := SafeCoreTail(raw, 2, 7)
		if len(safe) == 0 || bytes.Contains(safe, []byte("RAWVALUE")) || bytes.Contains(safe, []byte("/private")) || !bytes.Equal(safe, SafeCoreTail(safe, 2, 7)) {
			t.Fatal("unsafe or unstable projection")
		}
		got, ok := FromCoreStderr(safe, 2, 7*time.Second)
		if !ok || old.ID == got.ID || got.Fields.LegacyID() != old.ID || got.Fields.Kind != test.kind || got.Fields.Panic != test.diagnostic {
			t.Fatal("identity or diagnostic")
		}
		data, err := json.Marshal(got.Fields)
		if err != nil || bytes.Contains(data, []byte(old.ID)) {
			t.Fatal("legacy id in event")
		}
	}
}

func TestSafeCoreStrict(t *testing.T) {
	raw := []byte("panic: hello")
	if SafeCoreTail(raw, 0, 1) != nil || SafeCoreTail(raw, 2, -1) != nil || SafeCoreTail([]byte("not a panic"), 2, 3) != nil || SafeCoreTail(append(raw, make([]byte, MaxRecordBytes)...), 2, 3) != nil {
		t.Fatal("bounds")
	}
	previous := strings.Repeat("a", 32)
	for _, line := range []string{"panic: secret\n", "panic: <redacted>\nsecret\n", "panic: <redacted>\n\n"} {
		tail := []byte(priorPrefix + previous + "\n" + line)
		c, ok := FromCoreStderr(tail, 2, time.Second)
		if !ok || c.Fields.LegacyID() != "" || c.ID == previous {
			t.Fatal("noncanonical prior reference")
		}
		if bytes.Contains(SafeCoreTail(tail, 2, 1), []byte("secret")) {
			t.Fatal("marker bypass")
		}
	}
}

func TestSafeCoreTrace(t *testing.T) {
	useImage(t, generatorImage)
	raw := readTestdata(t, "windows_nil.stderr")
	safe := SafeCoreTail(raw, 2, 321)
	if !bytes.Equal(safe, SafeCoreTail(safe, 2, 321)) {
		t.Fatal("unstable trace")
	}
	before, ok := FromCoreStderr(raw, 2, 321*time.Second)
	after, valid := FromCoreStderr(safe, 2, 321*time.Second)
	if !ok || !valid || before.Fields.FaultRelPC == "" || after.Fields.FaultRelPC != before.Fields.FaultRelPC || len(after.Fields.Frames) != len(before.Fields.Frames) || len(after.Fields.Frames) == 0 {
		t.Fatal("lost frame")
	}
	for n, f := range before.Fields.Frames {
		if after.Fields.Frames[n].RelPC != f.RelPC {
			t.Fatal("relative PC changed")
		}
	}
}
