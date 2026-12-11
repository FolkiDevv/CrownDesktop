package sender

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"ThroneCore/crown/redact"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/logs"
)

// The Пакет журнала for support (spec «Пакет журнала», SupportLog.kt and TelemetryLogs.kt of FolkiDevv/Crown): the core
// packs the client's log (#98), cleans every text of it with the report editor (#86) of the servers, subscriptions and
// secrets it knows (the configurations of the core that started last, the client's SetDevice), makes it the one
// pending bundle and sends it with the next attempt, which starts now. Without cleaning nothing leaves.

const (
	// MaxLogWait caps how long SendLog waits for the backend's answer.
	MaxLogWait = 100 * time.Second
	// logStep is how often a waiting SendLog looks at the bundle's outcome.
	logStep = 200 * time.Millisecond
)

// The outcomes of CrownTelemetrySendLog.
const (
	LogSent        = "sent"
	LogQueued      = "queued"
	LogRejected    = "rejected"
	LogUnavailable = "unavailable"
)

// LogRequest is CrownTelemetrySendLog.
type LogRequest struct {
	Reason         string
	Log            []byte
	CrashID        string
	RemoteChangeID string
	RepairArchive  []byte
	// Profiles are the client's profiles as configurations: cleaned too, with the configurations the core started.
	Profiles []string
	Wait     time.Duration
}

// LogResult is its answer: ID is the Crown-Log-Id, Number the backend's short number of a sent bundle.
type LogResult struct {
	ID      string
	Number  string
	Outcome string
}

var errLogReason = errors.New("telemetry: the reason of a log is button, crash, repair or remote")

// SendLog answers CrownTelemetrySendLog.
func (s *Sender) SendLog(ctx context.Context, request LogRequest) (LogResult, error) {
	reason := logs.Reason(request.Reason)
	if !reason.Valid() {
		return LogResult{}, errLogReason
	}
	// Before the first SetDevice the cleaning does not know the subscriptions and their HWIDs yet.
	if !s.t.Enabled() || !s.t.DeviceSet() {
		return LogResult{Outcome: LogUnavailable}, nil
	}
	device := s.t.Device()
	meta := logs.Meta{
		ID: newUUID(), Reason: reason, VC: telemetry.VersionCode(device.AppVersion), VN: device.AppVersion,
		Core: device.AppVersion, Process: telemetry.ProcessUI, RemoteChangeID: request.RemoteChangeID, CrashID: request.CrashID,
	}
	for _, pair := range s.t.Pairs() {
		meta.Identities = append(meta.Identities, logs.Identity{Sub: pair.Sub, HWID: pair.HWID})
	}
	cleaning := s.redactor(request.Profiles)
	var bundle []byte
	var err error
	if reason == logs.ReasonRepair {
		bundle, err = logs.FromRepairArchive(request.RepairArchive, meta, cleaning)
	} else {
		bundle, err = logs.Build(meta, request.Log, nil, nil, cleaning)
	}
	switch {
	case errors.Is(err, logs.ErrArchive):
		return LogResult{}, err
	case err != nil:
		// No pair the backend takes, no cleaning, or too large without the log.
		log.Printf("telemetry: log bundle (%s) not made: %v", reason, err)
		return LogResult{Outcome: LogUnavailable}, nil
	}
	pressed := s.now()
	replaced, err := s.logs.Put(bundle, pressed)
	if err != nil {
		log.Printf("telemetry: log bundle (%s) not stored: %v", reason, err)
		return LogResult{Outcome: LogUnavailable}, nil
	}
	if replaced != nil {
		// One bundle waits at a time: a remote change whose log this one replaced asks for it again.
		s.dropRemoteLog(replaced.ID)
	}
	if reason == logs.ReasonRemote {
		s.takeRemoteLog(request.RemoteChangeID, meta.ID)
	}
	s.changed()
	log.Printf("telemetry: log bundle (%s) pending: %d bytes", reason, len(bundle))
	result := LogResult{ID: meta.ID, Outcome: LogQueued}
	if s.mustWait(pressed) {
		// The backend asked to wait: it goes after the pause.
		return result, nil
	}
	s.Start()
	s.schedule.kick(kickDue, "log")
	wait := min(request.Wait, MaxLogWait)
	if wait <= 0 {
		return result, nil
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	ticker := time.NewTicker(logStep)
	defer ticker.Stop()
	for {
		outcome := s.logs.Outcome(meta.ID, pressed)
		switch outcome.Kind {
		case logs.Sent:
			result.Outcome, result.Number = LogSent, outcome.LogID
			return result, nil
		case logs.Refused:
			result.Outcome = LogRejected
			return result, nil
		case logs.Later:
			return result, nil
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			return result, nil
		case <-ctx.Done():
			return result, nil
		}
	}
}

// redactor is the cleaning of a bundle: the report editor of the servers, ports and secrets of the client's profiles
// and of the configurations the core was started with in this process, and of the client's subscription links with
// their HWIDs. Every server is numbered: the core does not know which belong to the own subscriptions. A profile's name
// (its outbound's tag) leaves only as its server's label.
func (s *Sender) redactor(profiles []string) logs.Redact {
	s.access.Lock()
	subs := append([]telemetry.Subscription(nil), s.subs...)
	configs := append(slices.Clone(profiles), s.configs...)
	s.access.Unlock()
	var servers, links, secrets []string
	others := map[string]string{}
	for _, config := range configs {
		if config == "" {
			continue
		}
		// Wrapped as a string value, the configuration is walked as an embedded one: its DNS servers, route rules,
		// inbounds and log are left out of the server names (redact.ServerNames).
		wrapped, err := json.Marshal(map[string]string{"config": config})
		if err != nil {
			continue
		}
		servers = append(servers, redact.ServerNames("", string(wrapped))...)
		profileNames(config, others)
		secrets = append(secrets, redact.SecretValues(string(wrapped))...)
		for _, port := range redact.ServerPorts(string(wrapped)) {
			if secret := redact.PortSecret(port); secret != "" {
				secrets = append(secrets, secret)
			}
		}
	}
	for _, sub := range subs {
		if sub.URL != "" {
			links = append(links, sub.URL)
		}
		if sub.HWID != "" {
			secrets = append(secrets, sub.HWID)
		}
	}
	// One redactor for the whole bundle: a name has one label in every file of it.
	var redactor *redact.Redactor
	return func(text []byte) (out []byte, err error) {
		defer func() {
			if r := recover(); r != nil {
				out, err = nil, fmt.Errorf("the cleaning failed: %v", r)
			}
		}()
		if redactor == nil {
			redactor = redact.New(servers, links, secrets, nil, others)
		}
		return []byte(redactor.RedactText(string(text))), nil
	}
}

// newUUID is a random UUID (version 4), the Crown-Log-Id of a bundle.
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand never fails on the supported systems
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// profileNames adds the tag of every outbound and endpoint of config that has a server, mapped to that server: the
// tag is the profile's name, and redact.New's others turn it into the server's label.
func profileNames(config string, into map[string]string) {
	var parsed struct {
		Outbounds []json.RawMessage `json:"outbounds"`
		Endpoints []json.RawMessage `json:"endpoints"`
	}
	if json.Unmarshal([]byte(config), &parsed) != nil {
		return
	}
	for _, raw := range append(parsed.Outbounds, parsed.Endpoints...) {
		var head struct {
			Tag string `json:"tag"`
		}
		if json.Unmarshal(raw, &head) != nil || head.Tag == "" {
			continue
		}
		if names := redact.ServerNames("", string(raw)); len(names) > 0 {
			into[head.Tag] = names[0]
		}
	}
}
