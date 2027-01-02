package desktop

import (
	"io"
	"net"
	"os/exec"
	"testing"
	"time"

	"ThroneCore/crown/api"
)

func watchChildFixture(t *testing.T, reports *int) *coreCrashWatch {
	t.Helper()
	now := func() time.Time { return time.Unix(100, 0) }
	w := newCoreCrashWatch(1, t.Context(), t.Context(), func(*api.TelemetryReportCrashRequest) { (*reports)++ }, now)
	if w == nil {
		t.Fatal("missing watch")
	}
	return w
}

// Exercise command configuration as a value only. Never start a child.
func TestStandWatchChildStderr(t *testing.T) {
	var reports int
	cmd := &exec.Cmd{}
	if attachCoreWatch(cmd, nil) != nil || cmd.Stderr != nil || cmd.WaitDelay != 0 {
		t.Fatal("ordinary command changed")
	}
	busy := &exec.Cmd{Stderr: io.Discard, WaitDelay: time.Second}
	skipped := watchChildFixture(t, &reports)
	if attachCoreWatch(busy, skipped) != nil || busy.Stderr != io.Discard || busy.WaitDelay != time.Second {
		t.Fatal("replaced existing stderr")
	}
	skipped.arm()
	_, _ = skipped.Write([]byte("panic: synthetic\n"))
	skipped.finish(2)
	if reports != 0 {
		t.Fatal("unused watch not retired")
	}

	w := watchChildFixture(t, &reports)
	if attachCoreWatch(cmd, w) != w || cmd.Stderr != w || cmd.WaitDelay != 250*time.Millisecond {
		t.Fatal("missing bounded pipe")
	}
	w.arm()
	_, _ = cmd.Stderr.Write([]byte("panic: synthetic\n"))
	w.finish(2)
	if reports != 1 {
		t.Fatal("unexpected exit not delivered")
	}
}

// Simulate the exit synchronously inside a refused Stop write or the
// close itself. Marking a shutdown after either operation would be late.
type watchChildConn struct {
	net.Conn
	watch         *coreCrashWatch
	wrote, closed bool
}

func (c *watchChildConn) Write([]byte) (int, error) {
	c.wrote = true
	c.watch.finish(2)
	return 0, net.ErrClosed
}

func (c *watchChildConn) Close() error {
	c.closed = true
	c.watch.finish(2)
	return c.Conn.Close()
}

func TestStandWatchChildIntentionalStop(t *testing.T) {
	for _, mode := range []string{"stop", "close", "child", "no child"} {
		t.Run(mode, func(t *testing.T) {
			var reports int
			w := watchChildFixture(t, &reports)
			w.arm()
			_, _ = w.Write([]byte("panic: synthetic\n"))
			local, peer := net.Pipe()
			defer local.Close()
			defer peer.Close()
			conn := &watchChildConn{Conn: local, watch: w}
			done := make(chan struct{})
			close(done)
			c := &core{child: &child{watch: w, done: done}, conn: conn}
			switch mode {
			case "child":
				c.stop()
				w.finish(2)
			case "close":
				c.close()
			default:
				s := &proxySession{control: &control{conn: conn}, child: c}
				if mode == "no child" {
					s.child = nil
					conn.watch = nil
					w.stop()
				}
				if err := s.Stop(t.Context()); err != nil || !conn.wrote {
					t.Fatal("missing Stop", err)
				}
			}
			if reports != 0 || mode != "child" && !conn.closed {
				t.Fatal("shutdown published a crash or leaked the stream")
			}
		})
	}
}
