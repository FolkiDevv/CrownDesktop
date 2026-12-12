package connection

import (
	"encoding/json"
	"strings"
)

// The type fields of the connection events (Crown S/telemetry/ConnectionEvents.kt; contract ConnectAttemptEvent,
// SessionEndEvent, AutoSwitchEvent, AutoRebuildEvent, RegimeChangeEvent). Pure: the envelope (id, t, net…) is the
// telemetry package's. A foreign server gives nothing but {"foreign": true}: no name, no error text, no measurements.

// The event types of this package.
const (
	ConnectAttemptType = "connect_attempt"
	SessionEndType     = "session_end"
	AutoSwitchType     = "auto_switch"
	AutoRebuildType    = "auto_rebuild"
	RegimeChangeType   = "regime_change"
)

const (
	// MaxName bounds the name of an own server (contract ServerRef.name, in characters).
	MaxName = 200
	// FirstOKWindowMs: first_ok_ms is null when no check succeeded this long after Connected.
	FirstOKWindowMs = 60_000
	// MaxRegime bounds the regimes of regime_change.
	MaxRegime = 32
)

// Server is a server as the events name it (GLOSSARY «Свой сервер», contract ServerRef): an own server by its name as
// its subscription gave it, any other server only as {"foreign": true}.
type Server struct {
	Own bool
	// Name is set only for an own server.
	Name string
}

// Foreign is any server that is not own.
var Foreign = Server{}

// OwnServer is the own server called name, cut to MaxName characters.
func OwnServer(name string) Server { return Server{Own: true, Name: truncate(name, MaxName)} }

// MarshalJSON is the server's ServerRef.
func (s Server) MarshalJSON() ([]byte, error) {
	if s.Own {
		return json.Marshal(map[string]string{"name": s.Name})
	}
	return []byte(`{"foreign":true}`), nil
}

// truncate cuts text to n characters.
func truncate(text string, n int) string {
	count := 0
	for i := range text {
		if count == n {
			return text[:i]
		}
		count++
	}
	return text
}

// Why a session ended (session_end.reason). The desktop core tells user, start_failed and app (see Tracker); the
// others are the Android ones, kept for the contract.
const (
	EndUser           = "user"
	EndApp            = "app"
	EndRevoked        = "revoked"
	EndStartFailed    = "start_failed"
	EndNoProfile      = "no_profile"
	EndConsentMissing = "consent_missing"
	EndFarewell       = "farewell"
)

// EndReasons are the reasons of session_end, in the contract's order.
var EndReasons = []string{EndUser, EndApp, EndRevoked, EndStartFailed, EndNoProfile, EndConsentMissing, EndFarewell}

// The kinds of a failed start (connect_attempt.error_kind).
const (
	ErrorInvalidServer = "invalid_server"
	ErrorLocalDNS      = "local_dns"
	ErrorRuleSet       = "rule_set"
	ErrorGeoDownload   = "geo_download"
	ErrorGeoOther      = "geo_other"
	ErrorCore          = "core"
	ErrorRestartFailed = "restart_failed"
	ErrorOther         = "other"
)

// StartErrorKind is the kind of a failed Start of the desktop core (Crown takes it from the branch of
// BaseService.startProxy that failed; the core has one Start, so it reads the error). The text itself, which carries
// hosts, addresses and ports, is never sent.
func StartErrorKind(err error) string {
	if err == nil {
		return ErrorOther
	}
	text := strings.ToLower(err.Error())
	has := func(parts ...string) bool {
		for _, part := range parts {
			if strings.Contains(text, part) {
				return true
			}
		}
		return false
	}
	switch {
	// sing-box wraps a server's error first, and its text may name a host such as geosite.example.net.
	case has("initialize outbound[", "initialize endpoint["):
		return ErrorInvalidServer
	// sysdns of core/internal/rpc: "set up the system DNS", "set the system DNS".
	case has("system dns"):
		return ErrorLocalDNS
	case has("rule-set", "rule set", "ruleset"):
		return ErrorRuleSet
	case has("geoip", "geosite"):
		if has("download") {
			return ErrorGeoDownload
		}
		return ErrorGeoOther
	// sing-box: "parse outbound", an endpoint (WireGuard, Tailscale) of the profile.
	case has("outbound", "endpoint"):
		return ErrorInvalidServer
	default:
		return ErrorCore
	}
}

// The causes of an «Авто» rebuild (auto_rebuild.trigger).
const (
	RebuildExhausted    = "exhausted"
	RebuildGroupChanged = "group_changed"
	RebuildFinishEarly  = "finish_early"
	RebuildRecheck      = "recheck"
	RebuildPin          = "pin"
)

// RebuildTriggers are the triggers the contract knows.
var RebuildTriggers = map[string]bool{
	RebuildExhausted: true, RebuildGroupChanged: true, RebuildFinishEarly: true, RebuildRecheck: true, RebuildPin: true,
}

// NodeStats are the statistics of the member «Авто» left (auto_switch.from_stats), only for an own server.
type NodeStats struct {
	AvgMs    int `json:"avg_ms"`
	MinMs    int `json:"min_ms"`
	MaxMs    int `json:"max_ms"`
	Failures int `json:"failures"`
	DialFail int `json:"dial_fail"`
}

// Fields are the type fields of one event.
type Fields = map[string]any

// ConnectAttempt is one start (the user's, an autostart's): connectMs and firstOKMs only when it connected (firstOKMs
// nil is first_ok_ms null); a failed one by its errorKind only.
func ConnectAttempt(connected bool, connectMs, firstOKMs *int64, errorKind string, auto bool, server Server,
	restore bool) Fields {
	fields := Fields{"outcome": "failed", "mode": "manual", "server": server, "restore": restore}
	if auto {
		fields["mode"] = "auto"
	}
	if connected {
		fields["outcome"] = "connected"
		if connectMs != nil {
			fields["connect_ms"] = max(*connectMs, 0)
		}
		if firstOKMs != nil {
			fields["first_ok_ms"] = max(*firstOKMs, 0)
		} else {
			fields["first_ok_ms"] = nil
		}
	} else {
		if errorKind == "" {
			errorKind = ErrorOther
		}
		fields["error_kind"] = errorKind
	}
	return fields
}

// NewProbes are the probes an «Авто» member made between two polls, as successes and failures: delta new probes (the
// core's counter; negative after a new core), whether its last success (okMoved) and last failure (failMoved) times
// moved, and its successes in a row since the last failure (streak). The core's failures counts a sliding window, not
// probes, so it cannot tell. With both times moved, the streak is the successes after the last failure and the rest
// count as failures.
func NewProbes(delta int, okMoved, failMoved bool, streak int) (successes, failures int) {
	if delta <= 0 {
		return 0, 0
	}
	switch {
	case okMoved && failMoved:
		ok := min(max(streak, 0), delta-1)
		return ok, delta - ok
	case okMoved:
		return delta, 0
	case failMoved:
		return 0, delta
	default:
		return 0, 0
	}
}

// SessionEnd is the end of a session that lasted durationS; restarts nil leaves them out.
func SessionEnd(durationS int64, reason string, restarts *int) Fields {
	fields := Fields{"duration_s": max(durationS, 0), "reason": reason}
	if restarts != nil {
		fields["restarts"] = *restarts
	}
	return fields
}

// SwitchReasons are the fixed reasons the pinned core gives its selector's switch (sing-box
// protocol/group/autoselector*.go); any other text goes as "other", since a later core could build one from an error
// with a URL or an address.
var SwitchReasons = map[string]bool{
	"initial": true, "pinned by user": true, "fallback: no qualified member": true,
	"fallback: every member is cooling down": true, "faster member": true, "best available": true,
	"back to a higher priority": true, "balance rotation": true, "failover succeeded": true,
}

// AutoSwitch: the core's selector moved from one member to another. The core's reason (one of SwitchReasons, else
// "other") goes only when both are own servers, the left member's statistics only when it is own.
func AutoSwitch(from, to Server, reason string, fromStats *NodeStats) Fields {
	fields := Fields{"from": from, "to": to}
	if from.Own && to.Own {
		if text := strings.TrimSpace(reason); text != "" {
			if !SwitchReasons[text] {
				text = "other"
			}
			fields["reason"] = text
		}
	}
	if from.Own && fromStats != nil {
		fields["from_stats"] = *fromStats
	}
	return fields
}

// RebuildCounts are the members of an exhausted pool: probed, alive and qualified.
type RebuildCounts struct{ Probed, Alive, Qualified int }

// AutoRebuild: a rebuild of the running «Авто» was decided. counts and hasNetwork go only for RebuildExhausted.
func AutoRebuild(trigger string, counts *RebuildCounts, hasNetwork *bool) Fields {
	fields := Fields{"trigger": trigger}
	if trigger == RebuildExhausted {
		if counts != nil {
			fields["members_probed"], fields["alive"], fields["qualified"] = counts.Probed, counts.Alive, counts.Qualified
		}
		if hasNetwork != nil {
			fields["has_network"] = *hasNetwork
		}
	}
	return fields
}

// RegimeChange: a check changed the Network verdict (Вердикт сети) the traffic mode follows.
func RegimeChange(from, to string) Fields {
	return Fields{"from": truncate(from, MaxRegime), "to": truncate(to, MaxRegime)}
}

// FirstOK is first_ok_ms of a connection made at connectedAtMs: the first success okAtMs within the window, else nil.
func FirstOK(connectedAtMs int64, okAtMs *int64) *int64 {
	if okAtMs == nil {
		return nil
	}
	ms := *okAtMs - connectedAtMs
	if ms < 0 || ms > FirstOKWindowMs {
		return nil
	}
	return &ms
}
