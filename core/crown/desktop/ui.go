package desktop

import (
	"bufio"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

type ui struct {
	*child
	session
	input, output *os.File
	frames        chan string
	closed        chan struct{}
	heartbeat     time.Time
	confirmed     bool
	exitReport    bool
	stderr        *rendererStderr
}

func startUI(dir, mode string, s *state) (*ui, error) {
	u, err := launchUI(dir, mode)
	if err != nil {
		return nil, err
	}
	u.session = session{state: s, name: rand.Text()}
	go u.read(frameLimit, frame)
	return u, nil
}

func rendererEnvironment(env []string) []string {
	return rendererEnvironmentWithLanguage(env, "")
}

func catalogStreamMode(args []string) bool {
	return len(args) == 1 && args[0] == "--catalog-stream"
}

func rendererEnvironmentWithLanguage(env []string, lang string, args ...string) []string {
	// The renderer needs its display, accessibility and desktop bus, but
	// inherits neither network proxy settings nor core credentials.
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "XAUTHORITY", "XDG_SESSION_TYPE", "DBUS_SESSION_BUS_ADDRESS", "LANG", "LC_MESSAGES", "LC_ALL", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	env = slices.DeleteFunc(env, func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "CROWN_UI_LANG") || strings.EqualFold(key, "CROWN_UI_ACTIVATE")
	})
	if catalogStreamMode(args) {
		env = append(env, "CROWN_UI_ACTIVATE=1")
	}
	if lang != "ru" && lang != "en" {
		lang = os.Getenv("CROWN_UI_LANG")
	}
	if lang == "ru" || lang == "en" {
		env = append(env, "CROWN_UI_LANG="+lang)
	}
	return env
}

func launchUI(dir string, args ...string) (*ui, error) {
	return launchGuardedUI(dir, nil, args...)
}

func launchGuardedUI(dir string, guard *os.File, args ...string) (*ui, error) {
	return launchProfileUI(dir, guard, false, args...)
}

func launchProfileUI(dir string, guard *os.File, report bool, args ...string) (*ui, error) {
	return launchRenderer(dir, guard, report, "", args...)
}

func launchRenderer(dir string, guard *os.File, report bool, lang string, args ...string) (*ui, error) {
	stdin, output, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	input, stdout, err := os.Pipe()
	if err != nil {
		output.Close()
		return nil, err
	}
	defer stdout.Close()
	cmd := sibling(dir, "CrownUI")
	cmd.Env = rendererEnvironmentWithLanguage(cmd.Env, lang, args...)
	report = configureRenderer(cmd, guard, report, args)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, os.Stderr
	var stderr *rendererStderr
	var before os.FileInfo
	if report {
		stderr, before = captureRendererStderr(cmd)
	}
	ch, err := start(cmd)
	if err != nil {
		input.Close()
		output.Close()
		return nil, err
	}
	if stderr != nil && !sameRendererImage(cmd.Path, before) {
		stderr = nil
	}
	u := &ui{child: ch, exitReport: report, stderr: stderr, input: input, output: output,
		frames: make(chan string, 8), closed: make(chan struct{}), heartbeat: time.Now()}
	return u, nil
}

// A caller-supplied guard flag or additional mode cannot opt into the
// catalog renderer's exit contract. Only the owner adds the guard.
func configureRenderer(cmd *exec.Cmd, guard *os.File, report bool, args []string) bool {
	report = report && catalogStreamMode(args)
	if guard != nil {
		// A read-only, empty pipe. EOF revokes permission even if the
		// renderer still has old owner frames queued for presentation.
		cmd.ExtraFiles = []*os.File{guard}
		args = append(args, "--welcome-guard")
	}
	cmd.Args = append(cmd.Args, args...)
	// Never trust an inherited opt-in, including a Windows case variant.
	env := make([]string, 0, len(cmd.Env)+1)
	for _, entry := range cmd.Env {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "CROWN_UI_EXIT_REPORT") {
			env = append(env, entry)
		}
	}
	if report {
		env = append(env, "CROWN_UI_EXIT_REPORT=1")
	}
	cmd.Env = env
	return report
}

// Wait is the sole publisher of exitCode. A missing process state, an
// open stream or an ordinary UI exit never supplies a panic report.
func (u *ui) rendererPanicked() bool {
	if u == nil || u.child == nil || !u.exitReport {
		return false
	}
	select {
	case <-u.closed:
	default:
		return false
	}
	select {
	case <-u.done:
		return u.exitCode == 86
	default:
		return false
	}
}

func (u *ui) read(limit int, readFrame func(*bufio.Reader) (string, error)) {
	defer close(u.frames)
	r := bufio.NewReaderSize(u.input, limit)
	for {
		msg, err := readFrame(r)
		if err != nil {
			return
		}
		select {
		case u.frames <- msg:
		case <-u.closed:
			return
		}
	}
}

// Windows anonymous pipes need not support deadlines. Never Close a pipe
// under a stuck Write until killing its reader has released the syscall.
func (u *ui) send(messages ...string) bool {
	if len(messages) == 0 {
		return true
	}
	err := writeFrames(u.output, time.After(timeout), messages...)
	if err == os.ErrDeadlineExceeded {
		_ = u.process.Kill()
	}
	return err == nil
}

func writeFrames(w io.Writer, deadline <-chan time.Time, messages ...string) error {
	return writeBounded(w, deadline, frameLimit, messages...)
}

func writeBounded(w io.Writer, deadline <-chan time.Time, limit int, messages ...string) error {
	done := make(chan error, 1)
	go func() {
		for _, line := range messages {
			if len(line) == 0 || len(line) >= limit {
				done <- errors.New("bad outbound frame size")
				return
			}
			if _, err := io.WriteString(w, line+"\n"); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		return err
	case <-deadline:
		return os.ErrDeadlineExceeded
	}
}

// Until the client has fetched a snapshot and confirmed readiness the
// timeout runs from process start. PONG alone cannot complete startup.
func (u *ui) receive(line string, now time.Time) bool {
	if now.Sub(u.heartbeat) >= timeout {
		return false
	}
	if u.negotiated {
		switch line {
		case "PONG":
			if u.confirmed {
				u.heartbeat = now
			}
			return true
		case "READY":
			if !u.snapshotSent || u.confirmed {
				return false
			}
			u.confirmed = true
			u.heartbeat = now
			return true
		}
	}
	return u.send(u.handle(line)...) && u.negotiated
}

func (u *ui) close() {
	close(u.closed)
	u.output.Close()
	u.stop()
	u.input.Close()
}

var errUI = errors.New("ui unavailable")

// The coordinator owns all state. Losing either UI pipe does not stop or
// respawn the network process. Failed starts count against the same budget.
func serve(launch func() (*ui, error), once bool, s *state, coreDone <-chan struct{}, actions <-chan activation, stop <-chan os.Signal) error {
	var u *ui
	var frames <-chan string
	defer func() {
		if u != nil {
			u.close()
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	attempts := 0
	manual := false
	for {
		if u == nil && (attempts < 3 || manual) {
			manual = false
			attempts++
			var err error
			u, err = launch()
			if err != nil {
				log.Print("ui start failed")
				continue
			}
			log.Printf("ui started pid=%d attempt=%d", u.process.Pid, attempts)
			frames = u.frames
		}
		if u == nil && once {
			return errUI
		}
		healthy := true
		select {
		case <-stop:
			return nil
		case a, ok := <-actions:
			if !ok {
				return errors.New("activation listener closed")
			}
			if a.action == "QUIT" {
				close(a.ack)
				return nil
			}
			s.activate(a.action)
			close(a.ack)
			// A user activation permits one further launch, not another
			// cycle of automatic retries.
			manual = u == nil && a.action != "TRAY"
			if u != nil && u.negotiated && a.action != "TRAY" {
				healthy = u.send(u.change()...)
			}
		case <-coreDone:
			coreDone = nil
			s.ready = false
			s.revision++
			log.Print("core lost")
			if once {
				return errors.New("core lost")
			}
			if u != nil && u.negotiated {
				healthy = u.send(u.change()...)
			}
		case line, ok := <-frames:
			if !ok {
				healthy = false
				break
			}
			healthy = u.receive(line, time.Now())
			if healthy && line == "READY" {
				log.Print("ui ready")
				if once {
					select {
					case <-coreDone:
						return errors.New("core lost")
					default:
						return nil
					}
				}
			}
		case <-tick.C:
			if u != nil {
				healthy = time.Since(u.heartbeat) < timeout
				if healthy && u.negotiated {
					healthy = u.send("PING")
				}
			}
		}
		if !healthy {
			log.Print("ui lost")
			u.close()
			u = nil
			frames = nil
		}
	}
}
