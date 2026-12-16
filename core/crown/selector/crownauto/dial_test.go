package crownauto

import (
	"context"
	"io"
	"net"
	"os"
	"syscall"
	"testing"

	E "github.com/sagernet/sing/common/exceptions"
)

// A dial that ran out of time may be a stall of the whole path (#219); a refused or reset one is the server's.
func TestDialTimedOut(t *testing.T) {
	timeout := &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"connect timeout", timeout, true},
		{"wrapped by the outbound", E.Cause(timeout, "dial server"), true},
		{"context deadline", E.Cause(context.DeadlineExceeded, "handshake"), true},
		{"refused", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, false},
		{"reset", E.Cause(syscall.ECONNRESET, "read"), false},
		{"closed by the server", io.EOF, false},
		{"other", E.New("unexpected status"), false},
	} {
		if got := dialTimedOut(c.err); got != c.want {
			t.Errorf("%s: dialTimedOut(%v) = %v, want %v", c.name, c.err, got, c.want)
		}
	}
}
