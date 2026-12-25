package desktop

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"ThroneCore/crown/desktop/shortcuts"
)

func readJSON(r *bufio.Reader) (string, error) {
	b, err := r.ReadSlice('\n')
	if err != nil || len(b) < 2 || len(b) > jsonLimit {
		return "", errors.New("invalid UI frame")
	}
	return string(b[:len(b)-1]), nil
}

// frame is a complete snapshot, including the last row when it is selected.
// This is a private JSON pipe, so HTML escaping would only inflate names
// containing '&' or '<' beyond the negotiated line limit.
func (s *simple) frame(proto int) ([]byte, error) {
	if proto < 2 {
		v := s.state.snapshotV1
		v.Version = proto
		return json.Marshal(v)
	}
	st := s.state
	st.Version = protocolVersion
	st.Servers = s.views()
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(st); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

func (s *simple) send(u *ui, proto int) bool {
	s.state.Revision++
	b, err := s.frame(proto)
	if err != nil {
		return false
	}
	err = writeBounded(u.output, time.After(timeout), jsonLimit, string(b))
	if err == os.ErrDeadlineExceeded {
		_ = u.process.Kill()
	}
	return err == nil
}

// Every frame is a complete image. A replacement UI must negotiate on its
// own pipes and receives the latest state even if it missed every event.
func (s *simple) sessionUI(u *ui, actions <-chan activation, stop <-chan os.Signal) bool {
	defer u.close()
	go u.read(jsonLimit, readJSON)
	var last uint64
	proto := 0
	greeting := time.NewTimer(2 * timeout)
	defer greeting.Stop()
	for {
		select {
		case <-stop:
			return false
		case <-greeting.C:
			return true
		case key, ok := <-s.keys:
			if !ok {
				s.keys = nil
				s.shortcutsUnavailable()
			} else {
				s.shortcut(key)
			}
		case a, ok := <-actions:
			if !ok {
				return false
			}
			if a.action == "QUIT" {
				close(a.ack)
				return false
			}
			s.activate(a.action)
			close(a.ack)
		case line, ok := <-u.frames:
			if !ok {
				return true
			}
			cmd, err := parseCommand(line, last, proto)
			if err != nil {
				return true
			}
			if last == 0 {
				greeting.Stop()
				proto = cmd.Version
			}
			last = cmd.ID
			if cmd.Action == "quit" {
				return false
			}
			s.handle(cmd)
		case value := <-s.updates:
			s.progress(value)
		case r := <-s.finished:
			s.finish(r)
		}
		if last != 0 && !s.send(u, proto) {
			return true
		}
	}
}

// RunStand is deliberately separate from both Qt's data root and the IPC
// experiment. There is no flag or fallback to open an installed profile.
func RunStand(action string, services StandServices) error {
	if !validAction(action) {
		return errors.New("invalid activation")
	}
	dir, err := privateDirFor("crown-simple-stand")
	if err != nil {
		return err
	}
	o, err := claim(dir, action)
	if err != nil || o == nil {
		return err
	}
	defer o.close()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	s, err := newSimple(filepath.Dir(exe), dir, services)
	if err != nil {
		return err
	}
	defer s.shutdown()
	s.state.Visible = action != "TRAY"
	s.activate(action)
	keys, failures := shortcuts.Start(services.Shortcuts)
	defer keys.Close()
	s.keys = keys.Actions()
	if len(failures) > 0 {
		s.shortcutsUnavailable()
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	actions := make(chan activation)
	go o.accept(actions)
	for attempt := 0; attempt < 3; attempt++ {
		u, err := launchUI(s.bin)
		if err != nil {
			return errUI
		}
		if !s.sessionUI(u, actions, stop) {
			return nil
		}
		log.Print("UI lost, restoring window")
		s.state.Visible = true
	}
	return errUI
}
