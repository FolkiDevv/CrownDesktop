package connection

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ThroneCore/internal/guard"
)

// GuardProcess is a started `ThroneCore --guard`: its stdin stays open for as long as the block must hold.
type GuardProcess interface {
	Stdin() io.WriteCloser
	Stdout() io.Reader
	// Wait returns once the process exited.
	Wait() error
}

// GuardLauncher starts the guard with the privileges the kill switch needs (the grant's task on Windows, the setuid
// core elsewhere). The caller wires the real launcher; tests inject a fake.
type GuardLauncher interface {
	Launch(ctx context.Context) (GuardProcess, error)
}

// GuardError is an ERROR or FAIL line of the guard protocol.
type GuardError struct {
	Code    string
	Message string
}

func (e *GuardError) Error() string { return "kill switch: " + e.Code + ": " + e.Message }

// guardSession is one armed guard.
type guardSession struct {
	proc   GuardProcess
	config guard.Config
	// failed receives a FAIL line: the guard disarmed itself and exits.
	failed chan *GuardError
	exited chan struct{}
	once   sync.Once
	fail   atomic.Bool
}

const guardReadyTimeout = 30 * time.Second

// armGuard writes the configuration line and waits for READY. On any other outcome the process is told to disarm
// (stdin closed) and nothing is left armed.
func armGuard(ctx context.Context, launcher GuardLauncher, cfg guard.Config) (*guardSession, error) {
	line, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	proc, err := launcher.Launch(ctx)
	if err != nil {
		return nil, &GuardError{Code: guard.CodePrivilege, Message: err.Error()}
	}
	s := &guardSession{proc: proc, config: cfg, failed: make(chan *GuardError, 1), exited: make(chan struct{})}
	go func() {
		_ = proc.Wait()
		close(s.exited)
	}()
	if _, err := proc.Stdin().Write(append(line, '\n')); err != nil {
		s.disarm(timeout)
		return nil, &GuardError{Code: guard.CodeInternal, Message: "cannot write the configuration"}
	}
	ready := make(chan error, 1)
	go s.read(ready)
	timer := time.NewTimer(guardReadyTimeout)
	defer timer.Stop()
	select {
	case err := <-ready:
		if err != nil {
			s.disarm(timeout)
			return nil, err
		}
		return s, nil
	case <-s.exited:
		return nil, &GuardError{Code: guard.CodeInternal, Message: "the guard exited before READY"}
	case <-timer.C:
		s.disarm(timeout)
		return nil, &GuardError{Code: guard.CodeInternal, Message: "no READY in time"}
	case <-ctx.Done():
		s.disarm(timeout)
		return nil, ctx.Err()
	}
}

func parseGuardLine(line string) (kind, code, message string) {
	kind, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
	switch kind {
	case "ERROR", "FAIL":
		code, message, _ = strings.Cut(rest, " ")
	default:
		message = rest
	}
	return
}

func (s *guardSession) read(ready chan<- error) {
	scanner := bufio.NewScanner(s.proc.Stdout())
	armed := false
	for scanner.Scan() {
		kind, code, message := parseGuardLine(scanner.Text())
		switch kind {
		case "READY":
			if !armed {
				armed = true
				ready <- nil
			}
		case "ERROR":
			if !armed {
				armed = true
				ready <- &GuardError{Code: code, Message: message}
			}
		case "FAIL":
			s.fail.Store(true)
			select {
			case s.failed <- &GuardError{Code: code, Message: message}:
			default:
			}
		}
	}
	if !armed {
		ready <- &GuardError{Code: guard.CodeInternal, Message: "the guard closed its output before READY"}
	}
}

// disarm closes stdin, the guard's signal to remove its rules, and waits for it. It never kills the process: on
// macOS pf keeps the rules until the guard removes them itself.
func (s *guardSession) disarm(wait time.Duration) bool {
	s.once.Do(func() { _ = s.proc.Stdin().Close() })
	select {
	case <-s.exited:
		return true
	case <-time.After(wait):
		return false
	}
}

func guardConfig(r *Request, apiPort uint16) guard.Config {
	cfg := guard.Config{AllowLAN: r.Listener.AllowLAN, APIPort: apiPort}
	if r.Mode == ModeTun {
		cfg.TunName = r.TunName
		cfg.TunCIDRs = append([]string(nil), r.TunCIDRs...)
	}
	return cfg
}

// lost reports whether the guard failed or exited on its own.
func (s *guardSession) lost() bool {
	if s.fail.Load() {
		return true
	}
	select {
	case <-s.exited:
		return true
	default:
		return false
	}
}

func guardConfigEqual(a, b guard.Config) bool {
	a.KeepStates, b.KeepStates = false, false
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
