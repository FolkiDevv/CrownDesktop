package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// StandServer is the selected synthetic record. No command from the renderer
// can set its fields directly, and only the two display names go back.
type StandServer struct {
	Host, Method, Password, Name, Group string
	Port                                uint16
}

type StandServices struct {
	Preview func(string) (string, error)
	Fetch   func(context.Context, string) (StandServer, error)
	Config  func(StandServer, uint16) ([]byte, error)
}

type snapshot struct {
	Version  int    `json:"version"`
	Revision uint64 `json:"revision"`
	Visible  bool   `json:"visible"`
	Phase    string `json:"phase"`
	Server   string `json:"server"`
	Group    string `json:"group"`
	Pending  string `json:"pending"`
	Error    string `json:"error"`
	Seconds  uint64 `json:"seconds"`
	Rx       uint64 `json:"rx"`
	Tx       uint64 `json:"tx"`
	Port     uint16 `json:"port"`
}

type command struct {
	ID      uint64 `json:"id"`
	Action  string `json:"action"`
	Version int    `json:"version,omitempty"`
	URL     string `json:"url,omitempty"`
}

type result struct {
	server StandServer
	err    error
}

type simple struct {
	state    snapshot
	bin, dir string
	pending  string
	selected StandServer
	services StandServices
	tunnel   func(context.Context, string, string, []byte, chan<- sample) error

	// One operation at a time. Never reuse channels: a delayed update from
	// a previous generation cannot become a result of a new connection.
	cancel   context.CancelFunc
	finished <-chan result
	updates  <-chan sample
}

const profileFile = "selected.json"

func newSimple(bin, dir string, services StandServices) (*simple, error) {
	s := &simple{
		state: snapshot{Version: 1, Phase: "empty", Visible: true, Port: standPort},
		bin:   bin, dir: dir, services: services, tunnel: runTunnel,
	}
	path := filepath.Join(dir, profileFile)
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > 16384 {
		return nil, errors.New("invalid stand selection file")
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &s.selected) != nil || !s.selected.valid() {
		return nil, errors.New("invalid stand selection")
	}
	s.idle()
	return s, nil
}

func (p StandServer) valid() bool {
	display := func(s string) bool {
		return len(s) > 0 && len(s) <= 512 && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
	}
	ip, err := netip.ParseAddr(p.Host)
	return err == nil && ip.Is4() && p.Method == "aes-128-gcm" && p.Port >= 18400 && p.Port < 18432 &&
		len(p.Password) > 0 && len(p.Password) <= 512 && display(p.Name) && display(p.Group)
}

func (p StandServer) local() bool {
	ip, err := netip.ParseAddr(p.Host)
	if err != nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	interfaces, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range interfaces {
		if prefix, err := netip.ParsePrefix(addr.String()); err == nil && prefix.Addr().Unmap() == ip {
			return true
		}
	}
	return false
}

// Save one complete encrypted-transport profile with owner-only permissions.
// The stand's randomly generated credentials are never written to Qt files.
func (s *simple) save(p StandServer) error {
	if !p.valid() || !p.local() {
		return errors.New("invalid stand profile")
	}
	f, err := os.CreateTemp(s.dir, ".selection-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(p)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), filepath.Join(s.dir, profileFile)); err != nil {
		return err
	}
	s.selected = p
	return nil
}

func (s *simple) idle() {
	s.state.Phase = "empty"
	if s.selected.Port != 0 {
		s.state.Phase = "ready"
	}
	s.state.Server, s.state.Group = s.selected.Name, s.selected.Group
	s.state.Seconds, s.state.Rx, s.state.Tx = 0, 0, 0
	s.state.Error = ""
}

func (s *simple) fail(message string) {
	s.idle()
	s.state.Phase = "failed"
	s.state.Error = message
}

func (s *simple) preview(raw string) {
	if s.cancel != nil || s.pending != "" {
		return
	}
	// Only the documented loopback stand is in scope. No file, arbitrary
	// endpoint, query credentials or redirect may be smuggled in via a link.
	if raw != "http://127.0.0.1:18080/sub" {
		s.fail("Для проверки используйте локальную тестовую подписку.")
		return
	}
	host, err := s.services.Preview(raw)
	if err != nil || host == "" {
		s.fail("Не удалось проверить адрес подписки.")
		return
	}
	s.idle()
	s.pending, s.state.Pending = raw, host
}

func (s *simple) activate(action string) {
	if action == "TRAY" {
		return
	}
	s.state.Visible = true
	if action == "SHOW" {
		return
	}
	u, err := url.Parse(action)
	if err != nil || u.Scheme != "crown" || u.Host != "import" || u.Path != "" || u.User != nil || u.Fragment != "" {
		return
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err == nil && len(q) == 1 && len(q["url"]) == 1 {
		s.preview(q.Get("url"))
	}
}

func (s *simple) handle(cmd command) {
	switch cmd.Action {
	case "show":
		s.state.Visible = true
	case "hide":
		s.state.Visible = false
	case "import":
		s.preview(cmd.URL)
	case "confirm":
		if s.pending == "" || s.cancel != nil {
			return
		}
		raw := s.pending
		s.pending, s.state.Pending = "", ""
		s.state.Phase = "importing"
		ctx, cancel := context.WithTimeout(context.Background(), 2*timeout)
		done := make(chan result, 1)
		s.cancel, s.finished = cancel, done
		go func() {
			p, err := s.services.Fetch(ctx, raw)
			if err == nil {
				err = ctx.Err()
			}
			done <- result{p, err}
		}()
	case "cancel", "disconnect":
		if s.pending != "" {
			s.pending, s.state.Pending = "", ""
			s.idle()
		} else if s.cancel != nil {
			s.state.Phase = "stopping"
			s.cancel()
		}
	case "connect":
		if s.cancel != nil || s.pending != "" || s.selected.Port == 0 {
			return
		}
		if !s.selected.local() {
			s.fail("Адрес тестового сервера изменился. Обновите подписку.")
			return
		}
		s.idle()
		s.state.Phase = "connecting"
		ctx, cancel := context.WithCancel(context.Background())
		done, updates := make(chan result, 1), make(chan sample, 1)
		s.cancel, s.finished, s.updates = cancel, done, updates
		p := s.selected
		go func() {
			config, err := s.services.Config(p, standPort)
			if err == nil {
				err = s.tunnel(ctx, s.bin, s.dir, config, updates)
			}
			done <- result{err: err}
		}()
	}
}

func (s *simple) progress(value sample) {
	if s.state.Phase != "connecting" && s.state.Phase != "connected" {
		return
	}
	s.state.Phase = "connected"
	s.state.Seconds, s.state.Rx, s.state.Tx = value.seconds, value.rx, value.tx
}

func (s *simple) finish(r result) {
	s.cancel()
	s.cancel, s.finished, s.updates = nil, nil, nil
	phase := s.state.Phase
	s.idle()
	switch phase {
	case "stopping":
		return
	case "importing":
		if r.err != nil || s.save(r.server) != nil {
			s.fail("Не удалось загрузить тестовую подписку. Предыдущий выбор сохранён.")
			return
		}
		s.idle()
	default:
		s.fail("Нет ответа через прокси. Проверьте тестовый сервер и порт 2081.")
	}
}

func (s *simple) shutdown() {
	if s.cancel == nil {
		return
	}
	s.cancel()
	// Also covers a child stalled during startup and a stalled Stop RPC.
	select {
	case <-s.finished:
	case <-time.After(6 * timeout):
	}
}

const jsonLimit = 16384

func parseCommand(line string, last uint64) (command, error) {
	var cmd command
	d := json.NewDecoder(strings.NewReader(line))
	d.DisallowUnknownFields()
	if !utf8.ValidString(line) || len(line) >= jsonLimit || d.Decode(&cmd) != nil || d.Decode(new(any)) != io.EOF || cmd.ID <= last {
		return command{}, errors.New("invalid UI command")
	}
	if last == 0 {
		if cmd.Action != "hello" || cmd.Version != 1 || cmd.URL != "" {
			return command{}, errors.New("incompatible UI")
		}
	} else if cmd.Version != 0 || (cmd.Action != "import" && cmd.URL != "") {
		return command{}, errors.New("invalid command fields")
	} else {
		switch cmd.Action {
		case "quit", "show", "hide", "import", "confirm", "cancel", "connect", "disconnect":
		default:
			return command{}, errors.New("unsupported UI command")
		}
	}
	return cmd, nil
}
