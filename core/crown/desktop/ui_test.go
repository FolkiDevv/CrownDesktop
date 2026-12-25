package desktop

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// Simulate a reader that consumes a single byte then stops, even though
// the pipe remains open. Use an explicit deadline rather than a sleep.
func TestBlockedUIWrite(t *testing.T) {
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	deadline := make(chan time.Time)
	done := make(chan error, 1)
	go func() { done <- writeFrames(w, deadline, "PING") }()
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil || b[0] != 'P' {
		t.Fatal("writer did not start")
	}
	close(deadline)
	select {
	case err := <-done:
		if err != os.ErrDeadlineExceeded {
			t.Fatalf("expected deadline, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked writer held the coordinator")
	}
}

func TestOutboundFrames(t *testing.T) {
	var buf bytes.Buffer
	if err := writeFrames(&buf, nil, "PING", "OK 1"); err != nil || buf.String() != "PING\nOK 1\n" {
		t.Fatal("outbound frames")
	}
	for _, msg := range []string{"", strings.Repeat("x", frameLimit)} {
		buf.Reset()
		if err := writeFrames(&buf, nil, msg); err == nil || buf.Len() > 0 {
			t.Fatal("invalid outbound frame")
		}
	}
}

func TestStartupTimeoutAndReady(t *testing.T) {
	start := time.Now()
	newSession := func() *ui {
		return &ui{heartbeat: start, session: session{state: &state{revision: 1}, name: "demo", negotiated: true}}
	}
	if newSession().receive("READY", start) {
		t.Fatal("accepted READY without a requested snapshot")
	}
	u := newSession()
	if !u.receive("PONG", start.Add(time.Second)) || u.receive("PONG", start.Add(timeout)) {
		t.Fatal("PONG renewed an incomplete handshake")
	}
	u = newSession()
	u.handle("CMD 1 SNAPSHOT")
	if !u.receive("READY", start.Add(2*time.Second)) {
		t.Fatal("refused READY after snapshot")
	}
	if u.receive("READY", start.Add(3*time.Second)) {
		t.Fatal("repeated READY")
	}
	if !u.receive("PONG", start.Add(timeout)) {
		t.Fatal("heartbeat did not renew a confirmed session")
	}
	if u.receive("PONG", start.Add(2*timeout)) {
		t.Fatal("late heartbeat revived expired session")
	}
}

func TestRestartBudget(t *testing.T) {
	for _, test := range []struct {
		action   string
		launches int
	}{
		{"TRAY", 3},
		{"SHOW", 4},
		{"crown://test/fixture", 4},
	} {
		t.Run(test.action, func(t *testing.T) {
			// No real processes are started in this test, even on a failed launch.
			n := 0
			launch := func() (*ui, error) {
				n++
				if n > test.launches {
					t.Fatal("unbounded UI launch")
				}
				return nil, os.ErrNotExist
			}
			actions := make(chan activation, 2)
			actions <- activation{test.action, make(chan struct{})}
			actions <- activation{"QUIT", make(chan struct{})}
			if err := serve(launch, false, &state{}, nil, actions, nil); err != nil {
				t.Fatal(err)
			}
			if n != test.launches {
				t.Fatalf("got %d launches, want %d", n, test.launches)
			}
		})
	}
}
