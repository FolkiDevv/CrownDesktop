//go:build linux && !android

package desktop

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestLinuxTunSlowExitAfterStopCancellation(t *testing.T) {
	if os.Getenv("CROWN_TEST_SLOW_EXIT") == "1" {
		// Simulate cleanup only after the coordinator drops IPC.
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1500 * time.Millisecond)
		return
	}

	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLinuxTunSlowExitAfterStopCancellation$")
	cmd.Env = []string{"CROWN_TEST_SLOW_EXIT=1"}
	cmd.Stdin = peer
	ch, err := start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	c := &core{child: ch, conn: local, plainTun: true}
	s := &proxySession{control: &control{conn: local}, child: c}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch.done:
		if ch.exitCode != 0 {
			t.Fatalf("slow child did not exit normally: code %d", ch.exitCode)
		}
	default:
		t.Fatal("Stop returned before Wait")
	}
}
