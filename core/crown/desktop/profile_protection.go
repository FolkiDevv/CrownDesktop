package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"runtime"
	"strconv"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
	"ThroneCore/crown/subscription"
)

// Only the private library writes this object. The method is also persisted
// in connection_method so older owners cannot open a TUN choice as a proxy.
type protectionSettings struct {
	Tun         bool   `json:"tun"`
	KillSwitch  bool   `json:"kill_switch"`
	MTU         uint16 `json:"mtu"`
	IPv6        bool   `json:"ipv6"`
	StrictRoute bool   `json:"strict_route"`
	RemoteDNS   string `json:"remote_dns"`
	DirectDNS   string `json:"direct_dns"`
	DNSCache    bool   `json:"dns_cache"`
}

const defaultRemoteDNS = "https://8.8.8.8/dns-query"

func protectionDefaults() protectionSettings {
	return protectionSettings{MTU: 1500, StrictRoute: runtime.GOOS == "windows", DirectDNS: "localhost", DNSCache: true}
}

func (s protectionSettings) defaults() protectionSettings {
	if s == (protectionSettings{}) {
		return protectionDefaults()
	}
	return s
}

func (s protectionSettings) valid() bool {
	if s.MTU < 1280 || s.MTU > 9000 || s.KillSwitch && !s.Tun {
		return false
	}
	switch s.DirectDNS {
	case "localhost", "8.8.8.8", "1.1.1.1", "9.9.9.9":
	default:
		return false
	}
	switch s.RemoteDNS {
	case "", defaultRemoteDNS, "https://1.1.1.1/dns-query", "https://9.9.9.9/dns-query":
		return true
	}
	return false
}

func (s protectionSettings) lockMethod() bool { return s.Tun || s.KillSwitch }
func (s protectionSettings) custom() bool {
	d := protectionDefaults()
	s = s.defaults()
	return s.lockMethod() || s.RemoteDNS != d.RemoteDNS || s.DirectDNS != d.DirectDNS || s.DNSCache != d.DNSCache
}

func readProtection(raw []byte) (connection.Mode, protectionSettings, error) {
	var p struct {
		Method   connection.Mode `json:"connection_method"`
		Settings json.RawMessage `json:"simple_protection"`
	}
	var s protectionSettings
	if jsonv2.Unmarshal(raw, &p) != nil {
		return "", s, errProfileData
	}
	if p.Settings != nil {
		// Missing or null false-valued switches would silently weaken a saved choice.
		var fields map[string]json.RawMessage
		if jsonv2.Unmarshal(p.Settings, &fields) != nil || len(fields) != 8 ||
			jsonv2.Unmarshal(p.Settings, &s, jsonv2.RejectUnknownMembers(true)) != nil || !s.valid() {
			return "", s, errProfileData
		}
		for _, raw := range fields {
			if string(raw) == "null" {
				return "", s, errProfileData
			}
		}
	}
	if (p.Method == connection.ModeTun) != s.Tun {
		return "", s, errProfileData
	}
	return p.Method, s, nil
}

func (src ProfileSource) protectionMethod(raw []byte) (bool, protectionSettings, error) {
	mode, s, err := readProtection(raw)
	if err != nil || s.custom() && (!src.supportsSelectors() || src.library.options.allowPlan != nil) {
		return false, s, errProfileData
	}
	if mode == connection.ModeTun {
		return false, s, nil
	}
	system, err := profileMethod(raw)
	return system, s, err
}

// This projection is for catalog authorization of the loopback listener
// only. The original snapshot remains authoritative for mode and routing.
func protectionListener(raw []byte) ([]byte, error) {
	_, s, err := readProtection(raw)
	if err != nil || !s.Tun {
		return raw, err
	}
	return storage.MergeCrownJSON(raw, []byte(`{"connection_method":"proxy_only"}`))
}

func (s protectionSettings) listener(raw []byte, protected bool) ([]byte, error) {
	_, current, err := readProtection(raw)
	if err != nil || current != s || protected != s.Tun {
		return nil, catalog.ErrChanged
	}
	return protectionListener(raw)
}

type protectionView struct {
	protectionSettings
	Revision      string                 `json:"revision"`
	Editable      bool                   `json:"editable"`
	TunAvailable  bool                   `json:"tun_available"`
	Grant         connection.GrantStatus `json:"grant"`
	CanRequest    bool                   `json:"can_request"`
	KillAvailable bool                   `json:"kill_available"`
	DNSAvailable  bool                   `json:"dns_available"`
	DNSSource     string                 `json:"dns_source"`
	Error         string                 `json:"error"`
}

type protectionClient struct {
	protectionPending bool
	protectionEpoch   uint64
	protectionIssue   string
	restorePending    bool
	restoring         bool
}

// Recovery outlives a presentation reset or a replacement renderer. The
// worker can also report a failed rollback before finish receives its error.
func (w *profileWindow) restoreRequired() bool {
	b := w.source.protection
	return w.restorePending || w.state.Error == "restore_required" || b != nil && b.failed.Load()
}

func (w *profileWindow) protectionView() protectionView {
	s := w.list.protection.defaults()
	p := protectionView{protectionSettings: s, Revision: strconv.FormatInt(w.list.generation, 10) + "-" + strconv.FormatUint(w.protectionEpoch, 10),
		Grant: connection.GrantUnsupported, DNSSource: "default", Error: w.protectionIssue}
	if !w.list.routes.plain() {
		p.DNSSource = "route"
	} else if s.custom() {
		p.DNSSource = "custom"
	}
	src := w.source
	if w.restoreRequired() {
		p.Error = "restore"
		return p
	}
	if !src.supportsSelectors() || src.library.options.allowPlan != nil || !w.list.routes.plain() {
		return p
	}
	p.Editable = w.state.Visible && !w.lockedRows() && w.choiceDone == nil && w.list.generation > 0 && w.routeJob == nil
	p.DNSAvailable = true
	// A user must still be able to explicitly turn off an obsolete choice.
	p.TunAvailable = s.Tun
	p.KillAvailable = s.KillSwitch
	if b := src.protection; b.ready() {
		p.Grant = b.status()
		p.CanRequest = p.Grant == connection.GrantMissing || p.Grant == connection.GrantStale
		p.TunAvailable = p.TunAvailable || p.Grant == connection.GrantGranted
		p.KillAvailable = p.KillAvailable || s.Tun && p.Grant == connection.GrantGranted && b.guardReady()
	} else if b != nil && b.diagnose != nil && b.status() == connection.GrantMissing {
		p.Grant = connection.GrantMissing
	}
	if s.Tun && p.Grant != connection.GrantGranted && p.Error == "" {
		p.Error = "unsupported"
	}
	return p
}

func (w *profileWindow) protectionPages(p *pagesView) {
	v := w.protectionView()
	if v.custom() && v.RemoteDNS == "" {
		v.RemoteDNS = defaultRemoteDNS
	}
	p.Protection = &v
}

// The renderer can change one complete typed setting per displayed revision.
// It never supplies a core path, guard configuration or DNS object.
func (v protectionView) edit(raw []byte) (next protectionSettings, grant bool, issue string) {
	var fields map[string]json.RawMessage
	var rev string
	if jsonv2.Unmarshal(raw, &fields) != nil || len(fields) != 2 || jsonv2.Unmarshal(fields["revision"], &rev) != nil || rev == "" {
		return next, false, "invalid"
	}
	if rev != v.Revision || !v.Editable {
		return next, false, "changed"
	}
	delete(fields, "revision")
	next = v.protectionSettings
	for name, value := range fields {
		if string(value) == "null" {
			return next, false, "invalid"
		}
		var dst any
		available := false
		switch name {
		case "grant":
			if string(value) != "true" || !v.CanRequest {
				return next, false, "unsupported"
			}
			return next, true, ""
		case "tun":
			dst, available = &next.Tun, v.TunAvailable && !v.KillSwitch
		case "kill_switch":
			dst, available = &next.KillSwitch, v.KillAvailable && v.Tun
		case "mtu":
			dst, available = &next.MTU, v.TunAvailable && v.Tun
		case "ipv6":
			dst, available = &next.IPv6, v.TunAvailable && v.Tun
		case "strict_route":
			dst, available = &next.StrictRoute, v.TunAvailable && v.Tun
		case "remote_dns":
			dst, available = &next.RemoteDNS, v.DNSAvailable
		case "direct_dns":
			dst, available = &next.DirectDNS, v.DNSAvailable
		case "dns_cache":
			dst, available = &next.DNSCache, v.DNSAvailable
		case "reset_dns":
			if string(value) != "true" || !v.DNSAvailable {
				return next, false, "unsupported"
			}
			d := protectionDefaults()
			next.DirectDNS, next.RemoteDNS, next.DNSCache = d.DirectDNS, d.RemoteDNS, d.DNSCache
			return next, false, ""
		default:
			return next, false, "invalid"
		}
		if !available {
			return next, false, "unsupported"
		}
		if jsonv2.Unmarshal(value, dst) != nil || name == "remote_dns" && next.RemoteDNS == "" || !next.valid() {
			return next, false, "invalid"
		}
	}
	return next, false, ""
}

func (w *profileWindow) protectionCommand(ctx context.Context, raw json.RawMessage) {
	v := w.protectionView()
	next, grant, issue := v.edit(raw)
	if w.cancel != nil || w.choiceDone != nil || !w.state.Visible || ctx.Err() != nil {
		return
	}
	w.protectionIssue = issue
	if issue != "" || !grant && next == v.protectionSettings {
		return
	}
	src, before := w.source, w.list
	op, cancel := context.WithCancel(ctx)
	done := make(chan choiceResult, 1)
	w.choiceDone, w.cancelChoice, w.protectionPending = done, cancel, true
	go func() {
		list, err := src.saveProtection(op, before, next, grant)
		done <- choiceResult{list: list, err: err}
	}()
}

func (w *profileWindow) protectionSaved(err error) {
	if !w.protectionPending {
		return
	}
	w.protectionPending = false
	w.protectionEpoch++
	switch {
	case err == nil:
		w.protectionIssue = ""
	case errors.Is(err, connection.ErrGrantDenied):
		w.protectionIssue = "denied"
	case errors.Is(err, catalog.ErrChanged):
		w.protectionIssue = "changed"
	case errors.Is(err, catalog.ErrUnsupported), errors.Is(err, connection.ErrTunUnavailable):
		w.protectionIssue = "unsupported"
	default:
		w.protectionIssue = "save"
	}
}

func (src ProfileSource) saveProtection(ctx context.Context, before profileList, next protectionSettings, grant bool) (profileList, error) {
	if !src.canEditProtection(before, next, false) {
		return before, catalog.ErrUnsupported
	}
	tx, err := src.DB.BeginTx(ctx, nil)
	if err != nil {
		return before, errProfileData
	}
	defer tx.Rollback()
	if grant {
		if _, _, err := src.protectionBase(ctx, tx, before); err != nil {
			return before, err
		}
		if next != before.protection.defaults() || !src.protection.ready() {
			return before, catalog.ErrUnsupported
		}
		// Never hold the SQL connection open across a system prompt.
		if tx.Rollback() != nil {
			return before, errProfileData
		}
		return before, src.protection.request(ctx)
	}
	saved, err := src.writeProtection(ctx, tx, before, next, false)
	if err != nil {
		return before, err
	}
	if ctx.Err() != nil || tx.Commit() != nil {
		return before, errProfileData
	}
	return saved, nil
}

func (src ProfileSource) canEditProtection(before profileList, next protectionSettings, remoteEdit bool) bool {
	if !src.supportsSelectors() || src.DB == nil || !before.routes.plain() || !next.valid() ||
		before.protection.KillSwitch && !next.Tun {
		return false
	}
	l := src.library
	if !remoteEdit {
		return l.options.allowPlan == nil
	}
	// The disconnected lab may persist two inactive TUN preferences.
	// Compare the entire object so adding a field never expands this grant.
	allowed := before.protection.defaults()
	allowed.MTU, allowed.IPv6 = next.MTU, next.IPv6
	return next == allowed && !next.custom() && l.options.allowPlan != nil && l.options.AllowURL != nil &&
		l.peer == nil && l.identity == nil && before.port != 0 && before.routes.vm && !before.routes.group &&
		!before.routes.dns && before.routes.saved == nil && before.view.Selection.Lost == ""
}

func (src ProfileSource) protectionBase(ctx context.Context, tx *sql.Tx, before profileList) ([]byte, *routeSettings, error) {
	var rev int64
	var prefs []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &prefs) != nil || rev != before.generation || sha256.Sum256(prefs) != before.settings {
		return nil, nil, catalog.ErrChanged
	}
	current, err := routeFrom(ctx, tx, before.view, prefs, src.library.options.allowPlan != nil)
	if err != nil || !current.plain() {
		return nil, nil, catalog.ErrChanged
	}
	system, s, err := src.protectionMethod(prefs)
	if err != nil || system != before.system || s != before.protection {
		return nil, nil, catalog.ErrChanged
	}
	return prefs, current, nil
}

// The caller owns the transaction, including the stand's consent and group
// checks. Publish the returned list only after a successful commit.
func (src ProfileSource) writeProtection(ctx context.Context, tx *sql.Tx, before profileList, next protectionSettings, remoteEdit bool) (profileList, error) {
	if tx == nil || !src.canEditProtection(before, next, remoteEdit) {
		return before, catalog.ErrUnsupported
	}
	prefs, current, err := src.protectionBase(ctx, tx, before)
	if err != nil {
		return before, err
	}
	if remoteEdit {
		var records []byte
		var state subscription.State
		if !current.vm || !current.same(before.routes.routePolicy) ||
			tx.QueryRowContext(ctx, `SELECT records FROM crown_records WHERE id=1
 AND NOT EXISTS(SELECT 1 FROM sqlite_temp_schema WHERE type='trigger')`).Scan(&records) != nil ||
			jsonv2.Unmarshal(records, &state) != nil || !validLibrary(state) || !independentLibrary(ctx, tx, &state, prefs) {
			return before, catalog.ErrChanged
		}
	} else if next.Tun && !(before.protection.KillSwitch && !next.KillSwitch) {
		if !src.protection.ready() || next.KillSwitch && !src.protection.guardReady() || src.protection.check(ctx) != connection.GrantGranted {
			return before, connection.ErrTunUnavailable
		}
	}
	mode := connection.ModeProxyOnly
	if next.Tun {
		mode = connection.ModeTun
	} else if before.system {
		mode = connection.ModeSystemProxy
	}
	fields := map[string]any{"simple_protection": next}
	if !remoteEdit {
		fields["connection_method"] = mode
	}
	delta, _ := json.Marshal(fields)
	merged, err := storage.MergeCrownJSON(prefs, delta)
	if err != nil {
		return before, errProfileData
	}
	if before.port != 0 {
		// Build only the local request. The launch guard can resolve names
		// and remains exclusively part of starting an actual connection.
		c := ProfileConnector{routes: current, protection: next, protected: next.Tun, system: mode == connection.ModeSystemProxy}
		if before.view.Selection.Effective.Kind != routing.ChoiceServer {
			c.selectorURL = profileCheckURL
			if remoteEdit {
				c.selectorURL = relayHealthURL
			}
		}
		r, e := c.verifiedRequest(ctx, tx, before.view, merged)
		if e != nil || r.Listener.Port != before.port {
			return before, catalog.ErrUnsupported
		}
	}
	if remoteEdit && next == before.protection.defaults() {
		return before, ctx.Err()
	}
	if err = updateLibrarySettings(ctx, tx, before.generation, prefs, merged); err != nil {
		return before, err
	}
	if err = ctx.Err(); err != nil {
		return before, err
	}
	before.system, before.protection = mode == connection.ModeSystemProxy, next
	before.generation++
	before.settings = sha256.Sum256(merged)
	return before, nil
}
