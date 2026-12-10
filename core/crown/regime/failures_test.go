package regime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"syscall"
	"testing"

	"ThroneCore/internal/scan"
)

// The Windows codes are spelled out, so the test runs the same on any OS.
const (
	wsaeAddrNotAvail syscall.Errno = 10049
	wsaeNetDown      syscall.Errno = 10050
	wsaeNetUnreach   syscall.Errno = 10051
	wsaeConnAborted  syscall.Errno = 10053
	wsaeTimedOut     syscall.Errno = 10060
	wsaeConnRefused  syscall.Errno = 10061
)

// As net.Dialer reports a failed connect: *net.OpError around *os.SyscallError around the errno, wrapped once more by
// the prober.
func dialError(errno syscall.Errno) error {
	op := &net.OpError{
		Op:   "dial",
		Net:  "tcp",
		Addr: net.TCPAddrFromAddrPort(netip.MustParseAddrPort("1.2.3.4:443")),
		Err:  os.NewSyscallError("connect", errno),
	}
	return fmt.Errorf("probe https://ya.ru: %w", op)
}

func TestNetworkGoneErrnosOfLinuxAndWindows(t *testing.T) {
	for _, c := range []struct {
		name  string
		errno syscall.Errno
		want  bool
	}{
		{"ENETUNREACH", 101, true},
		{"ENETDOWN", 100, true},
		{"ECONNABORTED", 103, true},
		{"EADDRNOTAVAIL", 99, true},
		{"ENONET", 64, true},
		{"WSAENETUNREACH", wsaeNetUnreach, true},
		{"WSAENETDOWN", wsaeNetDown, true},
		{"WSAECONNABORTED", wsaeConnAborted, true},
		{"WSAEADDRNOTAVAIL", wsaeAddrNotAvail, true},
		{"ECONNREFUSED", 111, false},
		{"ETIMEDOUT", 110, false},
		{"ECONNRESET", 104, false},
		{"WSAECONNREFUSED", wsaeConnRefused, false},
		{"WSAETIMEDOUT", wsaeTimedOut, false},
	} {
		if got := IsNetworkGone(dialError(c.errno)); got != c.want {
			t.Errorf("%s (%d) wrapped in *net.OpError: IsNetworkGone = %v, want %v", c.name, c.errno, got, c.want)
		}
		if got := IsNetworkGone(c.errno); got != c.want {
			t.Errorf("bare %s (%d): IsNetworkGone = %v, want %v", c.name, c.errno, got, c.want)
		}
	}
	// The constants of the OS the core is built for.
	for _, errno := range []syscall.Errno{syscall.ENETUNREACH, syscall.ENETDOWN, syscall.ECONNABORTED, syscall.EADDRNOTAVAIL} {
		if !IsNetworkGone(dialError(errno)) {
			t.Errorf("native %v: not network gone", errno)
		}
	}
}

// Ports networkGoneErrorsAreToldFromAddressErrors of RegimeClassifierTest.kt: the texts of Android's exceptions.
func TestNetworkGoneErrorsAreToldFromAddressErrors(t *testing.T) {
	for _, err := range []error{
		errors.New("failed to connect to /1.2.3.4 (port 443): connect failed: ENETUNREACH (Network is unreachable)"),
		errors.New("Software caused connection abort"),
		errors.New("Binding socket to network 101 failed: EPERM (Operation not permitted)"),
		fmt.Errorf("ya.ru: %w", errors.New("sendto failed: ENONET (Machine is not on the network)")),
	} {
		if !IsNetworkGone(err) {
			t.Errorf("%q: not network gone", err)
		}
	}
	for _, err := range []error{
		errors.New("timeout"),
		context.DeadlineExceeded,
		errors.New("failed to connect: ECONNREFUSED (Connection refused)"),
		errors.New("Connection reset by peer"),
		errors.New("ya.ru"),
		&net.DNSError{Err: "no such host", Name: "ya.ru", IsNotFound: true},
		nil,
	} {
		if IsNetworkGone(err) {
			t.Errorf("%v: network gone", err)
		}
	}
}

func TestBindingToAVanishedInterfaceIsNetworkGone(t *testing.T) {
	for _, err := range []error{
		scan.ErrNoEgress,
		fmt.Errorf("probe: %w", scan.ErrEgressLost),
		// sing's control.BindToInterface when the interface is gone.
		&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("interface not found: Ethernet 2")},
		&net.OpError{Op: "route", Net: "ip+net", Err: errors.New("no such network interface")},
	} {
		if !IsNetworkGone(err) {
			t.Errorf("%v: not network gone", err)
		}
	}
}

func TestTheChainIsWalkedEightLevelsDeep(t *testing.T) {
	var err error = syscall.Errno(101)
	for range 7 {
		err = wrapped{err}
	}
	if !IsNetworkGone(err) {
		t.Error("errno at depth 8 not found")
	}
	if IsNetworkGone(wrapped{err}) {
		t.Error("errno at depth 9 found")
	}
	if !IsNetworkGone(errors.Join(errors.New("other"), dialError(wsaeNetUnreach))) {
		t.Error("errno inside errors.Join not found")
	}
}

// wrapped hides the text of the error it wraps, so only the walk down the chain can find it.
type wrapped struct{ err error }

func (w wrapped) Error() string { return "wrapped" }
func (w wrapped) Unwrap() error { return w.err }
