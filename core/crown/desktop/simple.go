package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"ThroneCore/crown/desktop/shortcuts"
	"ThroneCore/crown/subscription"
)

// StandServer is the selected synthetic record. No command from the renderer
// can set its fields directly, and only display names and opaque ids go back.
type StandServer subscription.Server

type StandServices struct {
	Shortcuts map[string]string
	Preview   func(string) (string, error)
	Fetch     func(context.Context, string) (subscription.StandList, error)
	Config    func(StandServer, uint16) ([]byte, error)
}

// snapshotV1 is exactly State of protocol version 1: a UI that says hello 1
// receives these fields and no others.
type snapshotV1 struct {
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

// snapshot is State of protocol version 2 (desktop/ui/schema).
type snapshot struct {
	snapshotV1
	Listen  string       `json:"listen"`
	Scope   string       `json:"scope"`
	Servers []serverView `json:"servers"`
}

type serverView struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Availability string `json:"availability"`
	Selected     bool   `json:"selected"`
	Selectable   bool   `json:"selectable"`
}

type command struct {
	ID      uint64 `json:"id"`
	Action  string `json:"action"`
	Version int    `json:"version,omitempty"`
	URL     string `json:"url,omitempty"`
	Server  string `json:"server,omitempty"`
}

// The protocol versions, values and actions Go speaks. A test compares them
// with desktop/ui/schema/ui-protocol.schema.json.
const protocolVersion = 2

var (
	compatibleVersions = []int{1}
	protocolActions    = []string{"hello", "import", "confirm", "cancel", "connect", "disconnect", "show", "hide", "quit", "select"}
	protocolPhases     = []string{"empty", "ready", "importing", "connecting", "connected", "stopping", "failed"}
	availabilities     = []string{available, "unsupported", "unreachable", "restricted", "invalid"}
	scopes             = []string{scopeProxy}
)

const (
	available  = "available"
	scopeProxy = "proxy"
	listenAddr = "127.0.0.1"
	// The list goes to the UI in one line of at most jsonLimit bytes.
	maxServers  = 48
	maxNameSize = 96
)

// standEntry is one line of the stored subscription. Server is kept only for
// an available line; an unusable one keeps its name and the reason.
type standEntry struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Availability string       `json:"availability"`
	Server       *StandServer `json:"server,omitempty"`
}

type standRecord struct {
	Version  int          `json:"version"`
	Group    string       `json:"group"`
	Selected string       `json:"selected"`
	Servers  []standEntry `json:"servers"`
}

type result struct {
	record standRecord
	err    error
}

type simple struct {
	state    snapshot
	bin, dir string
	pending  string
	record   standRecord
	selected StandServer
	services StandServices
	tunnel   func(context.Context, string, string, []byte, chan<- sample) error
	keys     <-chan shortcuts.Action

	// One operation at a time. Never reuse channels: a delayed update from
	// a previous generation cannot become a result of a new connection.
	cancel   context.CancelFunc
	finished <-chan result
	updates  <-chan sample
}

const (
	listFile = "servers.json"
	// legacyFile is the single selection of the first stand build (#300).
	legacyFile = "selected.json"
	fileLimit  = 1 << 18
)

func newSimple(bin, dir string, services StandServices) (*simple, error) {
	s := &simple{
		state: snapshot{
			snapshotV1: snapshotV1{Version: protocolVersion, Phase: "empty", Visible: true, Port: standPort},
			Listen:     listenAddr, Scope: scopeProxy, Servers: []serverView{},
		},
		bin: bin, dir: dir, services: services, tunnel: runTunnel,
	}
	b, err := readPrivate(filepath.Join(dir, listFile))
	if errors.Is(err, os.ErrNotExist) {
		return s, s.loadLegacy()
	}
	if err != nil {
		return nil, err
	}
	var r standRecord
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || !r.valid() {
		return nil, errors.New("invalid stand server list")
	}
	s.apply(r)
	s.idle()
	return s, nil
}

func readPrivate(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > fileLimit {
		return nil, errors.New("invalid stand file")
	}
	return os.ReadFile(path)
}

func (s *simple) loadLegacy() error {
	b, err := readPrivate(filepath.Join(s.dir, legacyFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var p StandServer
	if err != nil || json.Unmarshal(b, &p) != nil || !p.valid() {
		return errors.New("invalid stand selection")
	}
	id := serverID(p.Name, 0)
	s.apply(standRecord{Version: 1, Group: p.Group, Selected: id,
		Servers: []standEntry{{ID: id, Name: p.Name, Availability: available, Server: &p}}})
	s.idle()
	return nil
}

func (s *simple) apply(r standRecord) {
	s.record = r
	s.selected = StandServer{}
	for _, e := range r.Servers {
		if e.ID == r.Selected {
			s.selected = *e.Server
		}
	}
}

// serverID is stable while a subscription keeps a name: a refresh that moves
// a server to another port keeps it chosen. Hash the whole source name
// before shortening the label for the UI.
func serverID(name string, occurrence int) string {
	sum := sha256.Sum256([]byte(name + "\x00" + strconv.Itoa(occurrence)))
	return hex.EncodeToString(sum[:8])
}

func displayText(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

// displayName drops control characters and cuts a name on a rune boundary.
func displayName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.TrimSpace(s)
	for len(s) > maxNameSize {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

func (r standRecord) valid() bool {
	if r.Version != 1 || len(r.Servers) == 0 || len(r.Servers) > maxServers || !displayText(r.Group) {
		return false
	}
	seen := map[string]bool{}
	selected := false
	for _, e := range r.Servers {
		if len(e.ID) != 16 || seen[e.ID] || len(e.Name) > maxNameSize || !displayText(e.Name) ||
			!slices.Contains(availabilities, e.Availability) {
			return false
		}
		seen[e.ID] = true
		if (e.Availability == available) != (e.Server != nil) {
			return false
		}
		if e.Server != nil && (!e.Server.valid() || e.Server.Name != e.Name || e.Server.Group != r.Group) {
			return false
		}
		selected = selected || (e.ID == r.Selected && e.Server != nil)
	}
	return selected
}

func (p StandServer) valid() bool {
	display := func(s string) bool {
		return len(s) > 0 && len(s) <= 512 && displayText(s)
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

func unavailableReason(reason string) string {
	switch reason {
	case subscription.ReasonPlaceholder, subscription.ReasonUnroutable:
		return "unreachable"
	case subscription.ReasonMalformed, subscription.ReasonBadLink:
		return "invalid"
	default:
		return "unsupported"
	}
}

// classify turns a fetched subscription into the stored list. Only a server
// of the local stand (this machine, the stand's ports and cipher) is
// available; every other line stays visible with its reason. The previous
// choice survives refresh. An ambiguous update needs a fresh choice.
func classify(list subscription.StandList, previous standRecord) (standRecord, error) {
	// Refuse a partial replacement. A truncated update could silently
	// switch away from the previous selection or discard unknown records.
	if len(list.Entries) > maxServers {
		return standRecord{}, errors.New("stand subscription exceeds display limit")
	}
	r := standRecord{Version: 1, Group: displayName(list.Group)}
	seen := map[string]int{}
	sourceNames := make([]string, 0, len(list.Entries))
	for _, e := range list.Entries {
		name := e.Name
		if e.Server != nil && e.Server.Name != "" {
			name = e.Server.Name
		}
		sourceNames = append(sourceNames, name)
		label := displayName(name)
		entry := standEntry{ID: serverID(name, seen[label]), Name: label}
		name = label
		seen[name]++
		if e.Usable() {
			p := StandServer(*e.Server)
			p.Name, p.Group = name, r.Group
			if p.valid() && p.local() {
				entry.Availability, entry.Server = available, &p
			} else {
				entry.Availability = "restricted"
			}
		} else {
			entry.Availability = unavailableReason(e.Reason)
		}
		r.Servers = append(r.Servers, entry)
	}
	var selected *StandServer
	for _, e := range previous.Servers {
		if e.ID == previous.Selected {
			selected = e.Server
		}
	}
	oldNames, occurrence := 0, 0
	if selected != nil {
		for _, e := range previous.Servers {
			if e.Name == selected.Name {
				if e.ID == previous.Selected {
					occurrence = oldNames
				}
				oldNames++
			}
		}
	}
	for i, e := range r.Servers {
		if e.Server == nil {
			continue
		}
		if selected == nil {
			r.Selected = e.ID
			break
		}
		if e.Name != selected.Name || serverID(sourceNames[i], occurrence) != previous.Selected {
			continue
		}
		// With repeated names an occurrence index changes when the
		// provider sorts its list. Match the actual endpoint instead.
		if (oldNames > 1 || seen[e.Name] > 1) && (e.Server.Host != selected.Host || e.Server.Port != selected.Port) {
			continue
		}
		if r.Selected != "" {
			return standRecord{}, errors.New("ambiguous stand selection")
		}
		r.Selected = e.ID
	}
	if !r.valid() {
		return standRecord{}, errors.New("no stand server")
	}
	return r, nil
}

// save writes the list with owner-only permissions. The stand's randomly
// generated credentials are never written to Qt files.
func (s *simple) save(r standRecord) error {
	if !r.valid() {
		return errors.New("invalid stand list")
	}
	for _, e := range r.Servers {
		if e.ID == r.Selected && !e.Server.local() {
			return errors.New("invalid stand profile")
		}
	}
	f, err := os.CreateTemp(s.dir, ".servers-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(r)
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
	if err = os.Rename(f.Name(), filepath.Join(s.dir, listFile)); err != nil {
		return err
	}
	s.apply(r)
	return nil
}

// busy is any operation or confirmation in progress: the choice is locked.
func (s *simple) busy() bool { return s.cancel != nil || s.pending != "" }

func (s *simple) views() []serverView {
	out := make([]serverView, 0, len(s.record.Servers))
	for _, e := range s.record.Servers {
		out = append(out, serverView{ID: e.ID, Name: e.Name, Availability: e.Availability,
			Selected:   e.ID == s.record.Selected,
			Selectable: e.Server != nil && !s.busy() && e.ID != s.record.Selected})
	}
	return out
}

func (s *simple) choose(id string) {
	if s.busy() || id == s.record.Selected {
		return
	}
	r := s.record
	r.Servers = slices.Clone(r.Servers)
	for _, e := range r.Servers {
		if e.ID == id && e.Server != nil {
			r.Selected = id
			if err := s.save(r); err != nil {
				s.fail("Не удалось сохранить выбор сервера. Прежний выбор сохранён.")
				return
			}
			s.idle()
			return
		}
	}
}

// checkStandConfig refuses any plan but the stand's: one mixed listener on
// 127.0.0.1:standPort, the chosen server as the only outbound and the final,
// no rules and no other section that could send traffic around it.
func checkStandConfig(config []byte, p StandServer) error {
	var top map[string]json.RawMessage
	if json.Unmarshal(config, &top) != nil {
		return errors.New("invalid plan")
	}
	for k := range top {
		switch k {
		case "log", "dns", "inbounds", "outbounds", "route", "experimental":
		default:
			return errors.New("unexpected plan section")
		}
	}
	var c struct {
		Inbounds []struct {
			Type       string `json:"type"`
			Listen     string `json:"listen"`
			ListenPort uint16 `json:"listen_port"`
		} `json:"inbounds"`
		Outbounds []struct {
			Type       string `json:"type"`
			Tag        string `json:"tag"`
			Server     string `json:"server"`
			ServerPort uint16 `json:"server_port"`
			Detour     string `json:"detour"`
		} `json:"outbounds"`
		Route map[string]json.RawMessage `json:"route"`
	}
	if json.Unmarshal(config, &c) != nil || len(c.Inbounds) != 1 || len(c.Outbounds) != 1 {
		return errors.New("plan is not proxy-only")
	}
	in, out := c.Inbounds[0], c.Outbounds[0]
	if in.Type != "mixed" || in.Listen != listenAddr || in.ListenPort != standPort {
		return errors.New("plan listens outside the stand port")
	}
	if out.Type != "shadowsocks" || out.Server != p.Host || out.ServerPort != p.Port || out.Detour != "" || out.Tag == "" {
		return errors.New("plan leaves through another server")
	}
	var final string
	if json.Unmarshal(c.Route["final"], &final) != nil || final != out.Tag {
		return errors.New("plan has a direct fallback")
	}
	for k := range c.Route {
		if k != "final" && k != "default_domain_resolver" {
			return errors.New("plan has route rules")
		}
	}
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
	if routeLink(raw) {
		s.fail(ErrRouteRetired.Error())
		return
	}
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
	plan := subscription.Classify(action, subscription.SourceLink)
	if plan.Kind == subscription.PlanSubscription {
		s.preview(plan.URL)
	} else if plan.Kind == subscription.PlanRoute && !s.busy() {
		s.fail(ErrRouteRetired.Error())
	}
}

func (s *simple) shortcut(a shortcuts.Action) {
	switch a {
	case shortcuts.ShowMainWindow:
		s.handle(command{Action: "show"})
	case shortcuts.ToggleConnection:
		if s.pending != "" {
			return
		}
		switch s.state.Phase {
		case "ready", "failed":
			s.handle(command{Action: "connect"})
		case "connected", "connecting":
			s.handle(command{Action: "disconnect"})
		}
	}
}

func (s *simple) shortcutsUnavailable() {
	s.state.Visible = true
	if s.state.Error == "" {
		s.state.Error = "Не удалось назначить сочетание. Выберите другое или откройте Трей."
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
		previous := s.record
		go func() {
			list, err := s.services.Fetch(ctx, raw)
			var r standRecord
			if err == nil {
				r, err = classify(list, previous)
			}
			if err == nil {
				err = ctx.Err()
			}
			done <- result{r, err}
		}()
	case "cancel", "disconnect":
		if s.pending != "" {
			s.pending, s.state.Pending = "", ""
			s.idle()
		} else if s.cancel != nil {
			s.state.Phase = "stopping"
			s.cancel()
		}
	case "select":
		s.choose(cmd.Server)
	case "connect":
		if s.busy() || s.selected.Port == 0 {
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
				err = checkStandConfig(config, p)
			}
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
		if r.err != nil || s.save(r.record) != nil {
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

// parseCommand checks one line of a UI that negotiated version proto; the
// first line (last == 0) is hello and picks the version.
func parseCommand(line string, last uint64, proto int) (command, error) {
	var cmd command
	d := json.NewDecoder(strings.NewReader(line))
	d.DisallowUnknownFields()
	if !utf8.ValidString(line) || len(line) >= jsonLimit || d.Decode(&cmd) != nil || d.Decode(new(any)) != io.EOF || cmd.ID <= last {
		return command{}, errors.New("invalid UI command")
	}
	if last == 0 {
		if cmd.ID != 1 || cmd.Action != "hello" || cmd.URL != "" || cmd.Server != "" ||
			(cmd.Version != protocolVersion && !slices.Contains(compatibleVersions, cmd.Version)) {
			return command{}, errors.New("incompatible UI")
		}
		return cmd, nil
	}
	if cmd.Version != 0 || (cmd.Action != "import" && cmd.URL != "") || (cmd.Action != "select" && cmd.Server != "") {
		return command{}, errors.New("invalid command fields")
	}
	switch cmd.Action {
	case "quit", "show", "hide", "import", "confirm", "cancel", "connect", "disconnect":
	case "select":
		if proto < 2 || len(cmd.Server) != 16 {
			return command{}, errors.New("invalid selection")
		}
	default:
		return command{}, errors.New("unsupported UI command")
	}
	return cmd, nil
}
