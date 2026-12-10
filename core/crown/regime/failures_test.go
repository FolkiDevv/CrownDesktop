package regime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"runtime"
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

// The errno sets of Linux (Android) and Windows, each checked as the core built for that OS sees it.
func TestNetworkGoneErrnosOfLinuxAndWindows(t *testing.T) {
	for _, c := range []struct {
		goos  string
		name  string
		errno syscall.Errno
		want  bool
	}{
		{"linux", "ENETUNREACH", 101, true},
		{"linux", "ENETDOWN", 100, true},
		{"linux", "ECONNABORTED", 103, true},
		{"linux", "EADDRNOTAVAIL", 99, true},
		{"linux", "ENONET", 64, true},
		{"android", "ENONET", 64, true},
		{"windows", "WSAENETUNREACH", wsaeNetUnreach, true},
		{"windows", "WSAENETDOWN", wsaeNetDown, true},
		{"windows", "WSAECONNABORTED", wsaeConnAborted, true},
		{"windows", "WSAEADDRNOTAVAIL", wsaeAddrNotAvail, true},
		{"linux", "ECONNREFUSED", 111, false},
		{"linux", "ETIMEDOUT", 110, false},
		{"linux", "ECONNRESET", 104, false},
		{"windows", "WSAECONNREFUSED", wsaeConnRefused, false},
		{"windows", "WSAETIMEDOUT", wsaeTimedOut, false},
	} {
		if got := networkGone(dialError(c.errno), 0, c.goos); got != c.want {
			t.Errorf("%s %s (%d) wrapped in *net.OpError: network gone = %v, want %v", c.goos, c.name, c.errno, got, c.want)
		}
		if got := networkGone(c.errno, 0, c.goos); got != c.want {
			t.Errorf("bare %s %s (%d): network gone = %v, want %v", c.goos, c.name, c.errno, got, c.want)
		}
	}
	// A number of one OS means something else on another: 64 is ENONET on Linux, EHOSTDOWN (one host) on macOS.
	// Its text on a Linux host still reads as ENONET, so this only holds off Linux.
	if runtime.GOOS != "linux" && runtime.GOOS != "android" && networkGone(syscall.Errno(64), 0, "darwin") {
		t.Error("errno 64 is network gone on darwin")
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
	var err error = syscall.ENETUNREACH
	for range 7 {
		err = wrapped{err}
	}
	if !IsNetworkGone(err) {
		t.Error("errno at depth 8 not found")
	}
	if IsNetworkGone(wrapped{err}) {
		t.Error("errno at depth 9 found")
	}
	if !IsNetworkGone(errors.Join(errors.New("other"), dialError(syscall.ENETUNREACH))) {
		t.Error("errno inside errors.Join not found")
	}
}

// wrapped hides the text of the error it wraps, so only the walk down the chain can find it.
type wrapped struct{ err error }

func (w wrapped) Error() string { return "wrapped" }
func (w wrapped) Unwrap() error { return w.err }
