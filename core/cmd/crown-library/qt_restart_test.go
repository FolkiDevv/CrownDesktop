package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"testing"
	"time"

	"ThroneCore/crown/desktop"
)

func TestQtRestart(t *testing.T) {
	pid := 12345
	if pid == os.Getpid() {
		pid++
	}
	flag := "-wait_pid=" + strconv.Itoa(pid)
	for _, tc := range []struct {
		args, want []string
	}{
		{[]string{flag}, nil},
		{[]string{"-tray", flag}, []string{"-tray"}},
		{[]string{flag, "-tray"}, []string{"-tray"}},
	} {
		original := slices.Clone(tc.args)
		calls := 0
		got, err := prepareLaunch(tc.args, "off", func(id int, limit time.Duration) error {
			calls++
			if id != pid || limit != 60*time.Second {
				t.Fatal("wrong PID or deadline")
			}
			return nil
		})
		if err != nil || calls != 1 || !slices.Equal(got, tc.want) || !slices.Equal(tc.args, original) {
			t.Fatalf("restart %v: got %v, %v, calls %d", original, got, err, calls)
		}
		for _, cause := range []error{context.DeadlineExceeded, os.ErrPermission, errors.New("private")} {
			got, err := prepareLaunch(tc.args, "", func(int, time.Duration) error { return cause })
			if err != errQtOwner || got != nil {
				t.Fatal("unconfirmed exit allowed launch or leaked the underlying error")
			}
		}
	}
}

func TestQtRestartValidation(t *testing.T) {
	noWait := func(int, time.Duration) error {
		t.Fatal("unexpected process probe")
		return nil
	}
	const link = "crown://addsub?url=https%3A%2F%2Fexample.invalid%2F-wait_pid=42"
	for _, args := range [][]string{
		nil, {"-tray"}, {"-quit"}, {link}, {"--version"},
		{"--qt-check"}, {"--quit-owner", "42"}, {"--restore-library-proxy"},
	} {
		got, err := prepareLaunch(args, "", noWait)
		if err != nil || !slices.Equal(got, args) {
			t.Fatalf("changed regular invocation %v", args)
		}
	}
	reject := func(want error, headless string, args ...string) {
		t.Helper()
		if got, err := prepareLaunch(args, headless, noWait); got != nil || err != want {
			t.Fatalf("got %v, %v for %v, want %v", got, err, args, want)
		}
	}
	const flag = "-wait_pid=2147483647"
	reject(desktop.ErrAutomationRetired, "yes", flag)
	reject(desktop.ErrAutomationRetired, "", flag, "--headless=off")
	reject(desktop.ErrAutomationRetired, "", "--service", flag)
	reject(desktop.ErrMultipleRetired, "", flag, "-many")
	reject(desktop.ErrDumpRetired, "", "--dump-configs", flag)
	reject(desktop.ErrRouteRetired, "", flag, "crown://route/abc")
	reject(errQtRestart, "", "-wait_pid")
	reject(errQtRestart, "", "--wait_pid=42")
	reject(errQtRestart, "", "-wait_pid", "42")
	for _, id := range []string{
		"", "0", "01", "-1", "+1", " 1", "1 ", "٢", "1.5", "0x12",
		"2147483648", "18446744073709551616", strconv.Itoa(os.Getpid()),
	} {
		reject(errQtRestart, "", "-wait_pid="+id)
	}
	for _, extra := range []string{
		flag, "-wait_pid=42", "-quit", "SHOW", "TRAY", link, "", "-appdata",
		"--help", "--version", "--unknown", "--qt-check", "--qt-return",
		"--qt-select", "--quit-owner", "--restore-library-proxy",
	} {
		reject(errQtRestart, "", flag, extra)
		reject(errQtRestart, "", extra, flag)
	}
	reject(errQtRestart, "", "-tray", flag, "-tray")
	reject(errQtRestart, "", flag, "-tray", "extra")
	reject(errQtRestart, "", "--qt-select", "1", "2", flag)
}

// The child owns no profile and exits on stdin EOF. Reap it concurrently:
// on Unix even a zombie still has a PID.
func TestQtRestartProcess(t *testing.T) {
	const helper = "CROWN_TEST_QT_RESTART_CHILD"
	if os.Getenv(helper) == "1" {
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestQtRestartProcess$")
	cmd.Env = append(os.Environ(), helper+"=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		input.Close()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	pid := cmd.Process.Pid
	if err := waitQtOwner(pid, 100*time.Millisecond); err != context.DeadlineExceeded {
		t.Errorf("live child: got %v, want timeout", err)
	}
	released := make(chan struct{})
	time.AfterFunc(100*time.Millisecond, func() {
		close(released)
		input.Close()
	})
	if err := waitQtOwner(pid, 10*time.Second); err != nil {
		t.Errorf("exiting child: %v", err)
	}
	select {
	case <-released:
	default:
		t.Error("wait returned before the child was released")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("child did not finish")
	}
}
