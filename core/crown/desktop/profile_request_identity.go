package desktop

import (
	"crypto/sha256"
	"maps"
	"net/http"
	"strings"
	"time"

	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

// acceptedRequestIdentity is private evidence from the owner of the last
// applied subscription fetch. Its revision identifies the committed library
// snapshot attesting to that fetch. UpdatedAt alone is never evidence.
// Ordinary preview settings supply no identity.
type acceptedRequestIdentity struct {
	source          *subscriptionDevice
	custom          bool
	revision, group int64
	updatedAt       time.Time
	request         telemetry.Subscription
	settings        [sha256.Size]byte
}

// Only pass through a single existing HWID. No arbitrary request fields,
// ambiguous case variants, control bytes or HTTP whitespace normalization.
func (a *acceptedRequestIdentity) authorized(h http.Header, g subscription.Group) http.Header {
	if len(h) != 1 {
		return nil
	}
	for key, values := range h {
		if !strings.EqualFold(key, "X-Hwid") || len(values) != 1 {
			return nil
		}
		value := values[0]
		if !requestValue(value) {
			return nil
		}
		a.group = g.ID
		a.request = telemetry.Subscription{URL: g.URL, HWID: value}
	}
	return h.Clone()
}

// Carry evidence across this successful transaction only for unchanged,
// previously attested groups. A replacement without an identity clears it,
// even when two updates share a timestamp. TriedAt alone changes nothing.
func committedRequests(previous profileList, next subscription.State, report subscription.Report, request acceptedRequestIdentity) map[int64]acceptedRequestIdentity {
	var out map[int64]acceptedRequestIdentity
	for _, g := range next.Groups {
		if g.Own || len(g.Records) == 0 || g.UpdatedAt.IsZero() {
			continue
		}
		a := previous.requestIdentities[g.ID]
		if report.Applied && g.ID == report.GroupID {
			// A first import may store only placeholders or a device-limit notice.
			if report.Notice != "" {
				continue
			}
			a = request
			a.updatedAt = g.UpdatedAt
		} else if a.revision != previous.generation || !a.updatedAt.Equal(g.UpdatedAt) {
			continue
		}
		if a.group != g.ID || a.request.URL != g.URL || a.request.HWID == "" {
			continue
		}
		if out == nil {
			out = make(map[int64]acceptedRequestIdentity)
		}
		a.revision = previous.generation + 1
		out[g.ID] = a
	}
	return out
}

func (w *profileWindow) forgetRequest(id int64) {
	if _, ok := w.list.requestIdentities[id]; ok {
		w.list.requestIdentities = maps.Clone(w.list.requestIdentities)
		delete(w.list.requestIdentities, id)
	}
}

// requestHWID is a read-only join on the owner loop, after an independent
// positive consent decision. The caller must pass the exact URL from the
// validated, committed roster and the binding from the same read. A missing
// or revoked binding is unavailable. Only the consent owner can report an
// explicit denial. Never retain a previous result across roster changes.
func (w *profileWindow) requestHWID(revision, group int64, rawURL string, binding *acceptedRequestIdentity) (string, bool) {
	if binding == nil || revision <= 0 || revision != w.list.generation || revision != binding.revision ||
		group <= 0 || group != binding.group || rawURL == "" || rawURL != binding.request.URL ||
		binding.request.HWID == "" || binding.updatedAt.IsZero() {
		return "", false
	}
	b := &w.browser
	if b.unavailable || b.disabled == nil || b.disabled[group] || !w.source.supportsSelectors() {
		return "", false
	}
	library := w.source.library
	policy := &library.options
	if library.telemetryStand != nil || policy.allowPlan != nil || policy.AllowURL == nil || !policy.AllowURL(rawURL) {
		return "", false
	}
	host, err := subscription.Preview(rawURL)
	if err != nil {
		return "", false
	}
	found := false
	for _, source := range b.items {
		if source.group != group {
			continue
		}
		if found || source.host != host || source.records == 0 || !source.updated.Equal(binding.updatedAt) {
			return "", false
		}
		found = true
	}
	if !found || !binding.stillAllowed(library, revision) {
		return "", false
	}
	// The existing peer policy still enforces the domain and pair contract.
	return binding.request.HWID, true
}
