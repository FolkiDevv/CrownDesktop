package subscription

import (
	"crypto/sha256"
	"encoding/hex"

	"ThroneCore/crown/launchplan"
)

// Reasons Check gives besides those of the parse.
const (
	// ReasonCheckedOnly: launchplan builds a checked plan for the type (LaunchChecked), but its launch is not approved.
	ReasonCheckedOnly = "checked-only"
	// ReasonStale: the stored record no longer matches its own raw text (a damaged file or a hand edit): what the list
	// shows is not what would run, so it does not run until an update or a new import rewrites it.
	ReasonStale = "stale-record"
)

// Availability says whether a record can be chosen and run now, and why not. It holds no secret.
type Availability struct {
	// Type is the launchplan registry row of the server; "" when the text did not parse into one.
	Type string
	// Reason is "" for a server that runs; otherwise the reason code, as Entry.Reason.
	Reason string
	// Detail names the option or check behind Reason, never a value.
	Detail string
	// Key is the fingerprint of the server's plan: two records with the same Key run the same server. "" when the
	// record cannot run.
	Key string
}

// Available says whether the record runs.
func (a Availability) Available() bool { return a.Reason == "" && a.Key != "" }

// UnavailableError is a record that cannot be chosen or run. It holds the reason and the option's name only.
type UnavailableError struct {
	Reason string
	Detail string
}

func (e *UnavailableError) Error() string {
	if e.Detail == "" {
		return "subscription: the server cannot run: " + e.Reason
	}
	return "subscription: the server cannot run: " + e.Reason + " (" + e.Detail + ")"
}

// Is makes an unavailable record ErrNoServer for callers that only ask whether a server can run.
func (e *UnavailableError) Is(target error) bool { return target == ErrNoServer }

func (a Availability) err() error {
	if a.Available() {
		return nil
	}
	reason := a.Reason
	if reason == "" {
		reason = ReasonMalformed
	}
	return &UnavailableError{Reason: reason, Detail: a.Detail}
}

// Check says whether the entry can run now. It trusts only the raw text: the text is parsed again, the stored fields
// must agree with it, and launchplan.Plan must build the «Только прокси» plan of the server, so a type whose launch is
// not approved (LaunchChecked, LaunchPending, LaunchRefused such as direct), a rejected field, a placeholder and an
// address that is never routed all refuse it. The plan has one proxy outbound as its final and no direct outbound.
func (e Entry) Check() Availability {
	_, a := resolve(e)
	return a
}

// Plan builds the plan of a runnable entry with launchplan.Plan, after the checks of Check. A record read back from disk
// gives the same plan as the entry that was parsed.
func (e Entry) Plan(settings launchplan.Settings) ([]byte, error) {
	server, a := resolve(e)
	if !a.Available() {
		return nil, a.err()
	}
	return launchplan.Plan(server, settings)
}

// reparse parses the raw text of a stored entry again, as ParseBody did.
func reparse(e Entry) (Entry, launchplan.Server) {
	switch e.Scheme {
	case "clash", "sing-box":
		return documentEntryServer(e.Scheme, e.Raw)
	case "document":
		return Entry{Raw: e.Raw, Scheme: e.Scheme, Reason: ReasonFormat}, nil
	}
	return parseLinkServer(e.Raw)
}

// resolve is Check with the server it built the plan for.
func resolve(e Entry) (launchplan.Server, Availability) {
	if e.Raw == "" || len(e.Raw) > MaxTextBytes {
		return nil, Availability{Reason: ReasonMalformed}
	}
	fresh, server := reparse(e)
	if stale(e, fresh) {
		return nil, Availability{Type: e.Type, Reason: ReasonStale}
	}
	a := Availability{Type: fresh.Type, Reason: fresh.Reason, Detail: fresh.Detail}
	if a.Reason != "" {
		return nil, a
	}
	if server == nil {
		a.Reason = ReasonMalformed
		return nil, a
	}
	plan, err := launchplan.Plan(server, launchplan.Settings{LocalPort: checkPort})
	if err != nil {
		a.Reason, a.Detail = planReason(server.TypeID(), err)
		return nil, a
	}
	sum := sha256.Sum256(plan)
	a.Key = hex.EncodeToString(sum[:12])
	return server, a
}

// stale says whether the stored entry claims to run another server than its raw text gives. An entry that was not
// runnable when stored (an older version, a type ported since) is not stale: the text decides.
func stale(stored, fresh Entry) bool {
	if stored.Scheme != fresh.Scheme {
		return true
	}
	if !stored.Launchable() {
		return false
	}
	if stored.Type != "" && stored.Type != fresh.Type {
		return true
	}
	return contentKey(stored) != contentKey(fresh) || identityKey(stored) != identityKey(fresh)
}
