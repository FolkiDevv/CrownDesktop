package desktop

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"

	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/redact"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

const standSubscription = "http://127.0.0.1:18080/sub"
const standReceiptFile = "support.json"

type standReceipt struct {
	Revision int64
	Group    int64
	Log      telemetryclient.Receipt
}

type profileStand struct {
	crashes       *standCrashFolder
	pipe          *telemetryPipe
	files         store.Dir
	registered    bool
	group         int64
	saved         standReceipt
	snapshot      snapshotSchedule
	requests      chan standRequest
	signedChanges bool
	bindings      standChangeBindings
	// Separate opt-in for the in-package lab. The support button grants
	// no authority to collect even a synthetic log on a remote request.
	remoteLog bool
	// Opt into the synthetic disconnected repair fixture only.
	remoteRepair bool
	// Optional in-package synthetic transport. No launcher supplies a network dialer.
	refreshDial func(context.Context, string, string) (net.Conn, error)
}

// A signed lab requires an independently supplied expectation from the
// launcher. A build key alone never enables changes. The ordinary stand
// continues to accept only a build without keys.
func standKeyMatches(keys []telemetry.Key, expected *telemetry.Key) bool {
	if expected == nil {
		return len(keys) == 0
	}
	return len(keys) == 1 && expected.Kid != "" && len(expected.Key) == 32 &&
		keys[0].Kid == expected.Kid && bytes.Equal(keys[0].Key, expected.Key)
}

// Only the in-package lab harness can supply the one-shot private launcher.
// Reject a mismatched build before asking it to allocate a child. The
// verifier must also check the disposable peer and its matching build.
func (w *profileWindow) openTelemetryStand(ctx context.Context) {
	l := w.source.library
	if l.telemetryStand == nil || l.options.allowPlan == nil || ctx.Err() != nil {
		return
	}
	cfg := telemetry.Std().Config()
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || !standKeyMatches(cfg.Keys, l.standChangeKey) || len(cfg.DomainHashes) != 1 || !telemetry.IsOwn(standSubscription, cfg.DomainHashes) {
		return
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsLoopback() {
		return
	}
	signed := l.standChangeKey != nil
	binding, err := l.telemetryStand(ctx)
	if err != nil || binding == nil {
		return
	}
	pipe, err := binding.bind(ctx)
	if err == nil {
		w.attachTelemetryStand(pipe)
		if w.stand != nil && w.stand.pipe == pipe {
			w.stand.signedChanges = signed
		}
	}
}

// Wait for scheduleRefresh to read the first complete, committed roster.
// Registering an empty roster before that read would revoke a restored user.
func (w *profileWindow) attachTelemetryStand(pipe *telemetryPipe) {
	dir := filepath.Join(w.source.systemDir, "telemetry-lab")
	if !privateStandDir(dir) {
		pipe.close()
		return
	}
	w.stand = &profileStand{pipe: pipe, files: store.Dir(dir)}
}

// The harness supplies a disposable private library. Apply its ownership
// and link checks to the lab subdirectory before restoring any bytes.
func privateStandDir(dir string) bool {
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return false
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !privateLibraryEntry(dir, info) {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || !privateLibraryEntry(path, st) {
			return false
		}
	}
	return true
}

func (w *profileWindow) closeTelemetryStand() {
	if w.stand != nil {
		w.stand.pipe.close()
		if q := w.stand.crashes; q != nil && q.done != nil {
			<-q.done
			if q.clientDone != nil {
				<-q.clientDone
			}
		}
		w.stand = nil
	}
}

const standDeviceVersion = "1.0.0-pre.3"

func (w *profileWindow) standSubscriptions(groups []subscription.Group) {
	s := w.stand
	var group int64
	var subs []telemetry.Subscription
	for _, g := range groups {
		if !g.Own && g.ID > 0 && !w.browser.disabled[g.ID] && g.URL == standSubscription && w.source.library.options.AllowURL(g.URL) {
			group = g.ID
			subs = []telemetry.Subscription{{URL: standSubscription, HWID: "SYNTHETIC00001"}}
			break
		}
	}
	if s.registered {
		if s.group != group {
			// A previous batch may not start on the next consent, even
			// if the replacement has the same group and generation.
			if s.crashes != nil {
				s.crashes.withdrawn = true
			}
			s.group = group
			w.telemetry.SubscriptionsChanged(subs)
			w.saveStandReceipt()
		}
		return
	}
	s.registered, s.group = true, group
	if epoch := w.source.library.standCrashEpoch; epoch != 0 && group > 0 && s.crashes == nil && w.source.library.options.allowPlan != nil {
		s.crashes = &standCrashFolder{files: s.files, epoch: epoch, group: group, revision: w.list.generation}
	}
	var last telemetryclient.Receipt
	if data, err := s.files.Load(standReceiptFile); err == nil && len(data) <= 1024 && json.Unmarshal(data, &s.saved, json.RejectUnknownMembers(true)) == nil &&
		group != 0 && s.saved.Group == group && s.saved.Revision == w.list.generation && s.saved.Log.At > 0 {
		last = s.saved.Log
	}
	w.telemetry.Close()
	opts := telemetryclient.Options{
		IsolatedStand: true, Call: s.pipe.call, Files: s.files, Subscriptions: subs, LastLog: last,
		Device:  telemetry.Device{AppVersion: standDeviceVersion, OSVersion: "lab", Model: "synthetic"},
		Collect: collectStandLog,
	}
	if s.crashes != nil && group != 0 {
		opts.Crash = s.pipe.callCrash
	}
	if s.signedChanges {
		s.bindings = make(standChangeBindings)
		opts.Remote = &telemetryclient.RemoteOptions{Call: s.pipe.callRemote, Bind: s.bindings.bind}
	}
	w.telemetry = telemetryclient.New(s.pipe.ctx, opts)
}

// Only the synthetic diagnostic and its complete empty configuration set
// are eligible. No host files, library contents or renderer input.
func collectStandLog(ctx context.Context) ([]byte, []string, error) {
	clean := redact.LogRedactor{HideDestinations: true}.RedactText("stand source " + standSubscription)
	return []byte(clean), []string{`{"outbounds":[]}`}, ctx.Err()
}

// Pair both settings in one atomic save. Also bind them to the committed
// revision, so a crash after archive cannot resurrect a previous receipt.
func (w *profileWindow) saveStandReceipt() {
	s := w.stand
	if s == nil || !s.registered {
		return
	}
	var next standReceipt
	if s.group != 0 {
		log, ok := w.telemetry.Receipt()
		if !ok {
			return
		}
		if log.Number != "" {
			next = standReceipt{w.list.generation, s.group, log}
		}
	}
	if next == s.saved {
		return
	}
	if data, err := json.Marshal(next); err == nil && s.files.Save(standReceiptFile, data) == nil {
		s.saved = next
	}
}
