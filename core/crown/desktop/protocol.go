package desktop

import (
	"bufio"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const frameLimit = 512

func frame(r *bufio.Reader) (string, error) {
	b, err := r.ReadSlice('\n')
	if err != nil {
		return "", err
	}
	if len(b) > frameLimit || len(b) == 1 {
		return "", errors.New("bad frame size")
	}
	for _, ch := range b[:len(b)-1] {
		if ch < 0x20 || ch > 0x7e {
			return "", errors.New("bad frame encoding")
		}
	}
	return string(b[:len(b)-1]), nil
}

type state struct {
	revision, links uint64
	ready, visible  bool
}

func (s *state) activate(action string) {
	if action == "TRAY" {
		return
	}
	s.visible = true
	if action != "SHOW" {
		s.links++
	}
	s.revision++
}

// Requests are scoped to one pair of pipes. A high-water mark prevents old
// commands from becoming executable again when a bounded reply cache expires.
type session struct {
	*state
	name          string
	negotiated    bool
	snapshotSent  bool
	last, waiting uint64
}

func (s *session) image(kind string, id uint64) string {
	return fmt.Sprintf("%s %d %s %d %t %t %d", kind, id, s.name, s.revision, s.ready, s.visible, s.links)
}

func (s *session) change() []string {
	out := []string{s.image("EVENT", 0)}
	if s.waiting != 0 {
		out = append(out, fmt.Sprintf("OK %d", s.waiting))
		s.waiting = 0
	}
	return out
}

func (s *session) handle(line string) []string {
	if !s.negotiated {
		if line != "HELLO 1 events,cancel" {
			return []string{"ERROR 0 incompatible"}
		}
		s.negotiated = true
		return []string{"WELCOME 1 events,cancel", s.image("SNAPSHOT", 0)}
	}
	parts := strings.Split(line, " ")
	if len(parts) < 3 || parts[0] != "CMD" {
		return []string{"ERROR 0 malformed"}
	}
	id, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil || id == 0 {
		return []string{"ERROR 0 malformed"}
	}
	fail := func(code string) []string { return []string{fmt.Sprintf("ERROR %d %s", id, code)} }
	if id <= s.last {
		return fail("duplicate")
	}
	s.last = id
	if (parts[2] == "CANCEL" && len(parts) != 4) || (parts[2] != "CANCEL" && len(parts) != 3) {
		return fail("malformed")
	}
	ok := fmt.Sprintf("OK %d", id)
	switch parts[2] {
	case "SNAPSHOT":
		s.snapshotSent = true
		return []string{s.image("SNAPSHOT", id)}
	case "WAIT":
		if s.waiting != 0 {
			return fail("busy")
		}
		s.waiting = id
		return nil
	case "CANCEL":
		target, err := strconv.ParseUint(parts[3], 10, 64)
		if err != nil || target == 0 || target != s.waiting {
			return fail("not_found")
		}
		s.waiting = 0
		return []string{fmt.Sprintf("ERROR %d cancelled", target), ok}
	case "SHOW", "HIDE":
		visible := parts[2] == "SHOW"
		if s.visible == visible {
			return []string{ok}
		}
		s.visible = visible
		s.revision++
		return append(s.change(), ok)
	default:
		return fail("unknown")
	}
}
