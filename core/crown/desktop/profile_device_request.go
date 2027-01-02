package desktop

import (
	"net/http"

	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

// The private package supplies a fixed set of facts and an independent
// authorization for the request. Neither a URL nor a stored override is
// permission to send a device id. The callback must also be safe on the
// fetch worker and must not perform I/O in the commit transaction.
type subscriptionDevice struct {
	facts     deviceFacts
	system    *systemDeviceBinding
	checkFile func() bool // Optional Qt-file check on the fetch worker only.
	allow     func(revision, group int64, raw, hwid string) bool
}

func (l *profileLibrary) hasIdentity() bool {
	if l == nil {
		return false
	}
	source := l.peer != nil && l.peer.source != nil
	// Do not guess which provider owns a request.
	return source != (l.identity != nil)
}

func (l *profileLibrary) deviceScope(rev, id int64, raw string) *subscriptionDevice {
	if rev <= 0 || id <= 0 || l == nil || l.peer == nil || l.peer.source == nil || l.peer.source.allow == nil ||
		l.telemetryStand != nil || l.options.allowPlan != nil || l.identity != nil || l.options.AllowURL == nil || !l.options.AllowURL(raw) {
		return nil
	}
	cfg := telemetry.Std().Config()
	if !l.peer.permits(cfg) || !telemetry.IsOwn(raw, cfg.DomainHashes) {
		return nil
	}
	return l.peer.source
}

func (l *profileLibrary) authorizedDevice(rev, id int64, raw, override string) (*subscriptionDevice, string) {
	source := l.deviceScope(rev, id, raw)
	if source == nil {
		return nil, ""
	}
	value := override
	if value == "" {
		if source.system != nil {
			return nil, ""
		}
		value = source.facts.hardwareID()
	}
	if !telemetry.ValidHWID(value) || !source.allow(rev, id, raw, value) {
		return nil, ""
	}
	return source, value
}

func (l *profileLibrary) requestHeaders(rev int64, g subscription.Group, settings requestSettings, a *acceptedRequestIdentity) http.Header {
	if !l.hasIdentity() {
		return nil
	}
	if l.identity != nil {
		return settings.headers(a, l.identity(rev, g.ID, g.URL), g)
	}
	candidate := l.deviceScope(rev, g.ID, g.URL)
	if candidate == nil {
		return nil
	}
	value := settings.hwid
	if value == "" && candidate.system != nil {
		// Only an eligible fetch can trigger a system read. A custom HWID
		// skips it altogether, even when the OS provider would fail.
		if candidate.checkFile == nil || !candidate.checkFile() || !candidate.system.permitted(rev, g.ID, g.URL) {
			return nil
		}
		value = candidate.system.value()
		if value == "" || !candidate.system.permitted(rev, g.ID, g.URL) {
			return nil
		}
	}
	source, hwid := l.authorizedDevice(rev, g.ID, g.URL, value)
	if source != candidate || (source.checkFile != nil && !source.checkFile()) {
		return nil
	}
	headers := settings.headers(a, http.Header{"X-Hwid": {hwid}}, g)
	if headers != nil {
		a.source = source
		a.custom = settings.hwid != ""
	}
	return headers
}

// Reject provider replacement even when it happens to return the same
// value. The settings fingerprint is checked against the database separately.
func (a *acceptedRequestIdentity) stillAllowed(l *profileLibrary, revision int64) bool {
	if a.source == nil {
		return l != nil && (l.peer == nil || l.peer.source == nil)
	}
	if l == nil || l.peer == nil || l.peer.source != a.source {
		return false
	}
	var override string
	if a.custom {
		override = a.request.HWID
	} else if system := a.source.system; system != nil {
		// A receipt only exists after a successful lookup. Recheck consent
		// for the new revision without doing I/O on the owner loop.
		id := system.resolved.Load()
		if id == nil || *id != a.request.HWID || !system.permitted(revision, a.group, a.request.URL) {
			return false
		}
		override = a.request.HWID
	}
	source, hwid := l.authorizedDevice(revision, a.group, a.request.URL, override)
	return source == a.source && hwid == a.request.HWID
}
