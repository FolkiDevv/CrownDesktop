package sysdns

import (
	"errors"
	"testing"
	"time"
)

func TestRunBounded(t *testing.T) {
	output, err := runBounded(5*time.Second, nil, "/bin/sh", "-c", "echo out; echo err >&2")
	if err != nil || output != "out" {
		t.Fatalf("got %q, %v", output, err)
	}
	_, err = runBounded(5*time.Second, nil, "/bin/sh", "-c", "echo why; exit 3")
	if err == nil || errors.Is(err, errCommandTimeout) {
		t.Fatalf("a failed command: %v", err)
	}
}

// networksetup waits for the lock of the network preferences without end (#271); its child holds the pipes too.
func TestRunBoundedStopsHungCommand(t *testing.T) {
	started := time.Now()
	_, err := runBounded(200*time.Millisecond, nil, "/bin/sh", "-c", "sleep 30; true")
	if !errors.Is(err, errCommandTimeout) {
		t.Fatalf("got %v", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("returned after %v", elapsed)
	}
}

// A command that hangs in another holder of mu must not keep the exiting core.
func TestReleaseForExitGivesUp(t *testing.T) {
	previous := exitReleaseTimeout
	exitReleaseTimeout = 200 * time.Millisecond
	defer func() { exitReleaseTimeout = previous }()
	mu.Lock()
	started := time.Now()
	ReleaseForExit()
	elapsed := time.Since(started)
	mu.Unlock()
	if elapsed < 200*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("returned after %v", elapsed)
	}
}
