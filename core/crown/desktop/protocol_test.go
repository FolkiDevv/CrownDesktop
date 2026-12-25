package desktop

import (
	"bufio"
	"reflect"
	"strings"
	"testing"
)

func TestExchange(t *testing.T) {
	s := session{state: &state{revision: 1, ready: true}, name: "demo"}
	exchange := func(line string, want ...string) {
		t.Helper()
		if got := s.handle(line); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: got %q; want %q", line, got, want)
		}
	}
	exchange("HELLO 2 events,cancel", "ERROR 0 incompatible")
	exchange("HELLO 1 events", "ERROR 0 incompatible")
	exchange("HELLO 1 events,cancel", "WELCOME 1 events,cancel", "SNAPSHOT 0 demo 1 true false 0")
	exchange("CMD 1 WAIT")
	exchange("CMD 2 WAIT", "ERROR 2 busy")
	exchange("CMD 3 CANCEL 2", "ERROR 3 not_found")
	exchange("CMD 4 CANCEL 1", "ERROR 1 cancelled", "OK 4")
	exchange("CMD 5 WAIT")
	exchange("CMD 6 SHOW", "EVENT 0 demo 2 true true 0", "OK 5", "OK 6")
	exchange("CMD 7 HIDE", "EVENT 0 demo 3 true false 0", "OK 7")
	exchange("CMD 6 SHOW", "ERROR 6 duplicate")
	exchange("CMD 8 SNAPSHOT", "SNAPSHOT 8 demo 3 true false 0")
	exchange("CMD 9 Start", "ERROR 9 unknown")
	exchange("CMD 10 SHOW extra", "ERROR 10 malformed")
	exchange("CMD 0 SHOW", "ERROR 0 malformed")
}

func TestFrames(t *testing.T) {
	for _, line := range []string{"", "HELLO 1 events,cancel", "\n", "PING\r\n", "\x00\n", strings.Repeat("X", 512) + "\n"} {
		if _, err := frame(bufio.NewReaderSize(strings.NewReader(line), frameLimit)); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
	r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", 511)+"\nPING\n"), frameLimit)
	if line, err := frame(r); err != nil || len(line) != 511 {
		t.Fatalf("boundary: %d %v", len(line), err)
	}
	if line, err := frame(r); err != nil || line != "PING" {
		t.Fatalf("next: %s %v", line, err)
	}
}

func TestIsolation(t *testing.T) {
	for _, name := range []string{"THRONE_ELEVATION_TASK", "THRONE_CORE_SOCKET", "THRONE_GUARD", "CROWN_API_KEY", "THRONE_CORE_DEBUG"} {
		t.Setenv(name, "private-test-value")
	}
	for _, name := range []string{"CrownUI", "ThroneCore"} {
		cmd := sibling(t.TempDir(), name)
		if len(cmd.ExtraFiles) != 0 || strings.Contains(strings.Join(cmd.Environ(), "\n"), "private-test-value") {
			t.Fatal("unexpected inherited data")
		}
	}
	const link = "crown://test/private-test-value"
	s := session{state: &state{}, name: "demo"}
	if !validAction(link) {
		t.Fatal("valid activation rejected")
	}
	s.activate(link)
	if got := s.image("SNAPSHOT", 1); got != "SNAPSHOT 1 demo 1 false true 1" {
		t.Fatal("unexpected activation state")
	}
	for _, action := range []string{"crown://", "https://example.org", link + "\nQUIT", link + strings.Repeat("x", 4096)} {
		if validAction(action) {
			t.Fatal("invalid activation accepted")
		}
	}
}
