// Package crash turns a crash of the desktop client or of its Go core into the fields of a crash event (telemetry
// design D8, D12; crown-telemetry contract 1.5.0, CrashEvent). It ports the Go panic part of TelemetryExits and
// TelemetryStability of S/telemetry/ of FolkiDevv/Crown (ADR 0003) to the desktop's two inputs of
// CrownTelemetryReportCrash (#99, recorded by the client in #102):
//   - core_stderr: the tail of a crashed core's stderr, the core run with GOTRACEBACK=crash (FromCoreStderr);
//   - native_record: the desktop client's JSON crash record (FromNativeRecord).
//
// Pure logic: no queue, no files, no network. The event's id is a hash of the record, so the same record sent again
// after a restart gives the same id and the queue keeps it once.
package crash

import (
	"crypto/sha256"
	"encoding/hex"
	"runtime"
	"time"
)

const (
	// ProcessCore is the process and exit_process of a crash of the Go core, ProcessUI of the desktop client.
	ProcessCore = "core"
	ProcessUI   = "ui"

	KindGoPanic = "go_panic"
	KindGoFatal = "go_fatal"
	KindNative  = "native"

	// MaxFrames is CrashEvent.frames' maxItems.
	MaxFrames = 30
	// maxPanicLine is CrashEvent.panic's maxLength (a runtime error or a fatal error whole); maxPanicValue is an own
	// panic value's length after the redaction (TelemetryExits.panicText).
	maxPanicLine  = 300
	maxPanicValue = 200
	maxFunction   = 300
	maxModule     = 200
)

// Frame is a NativeFrame of the contract: the module's file name, the pc relative to the module's base, for a frame of
// the client its binary's identity and, for a Go frame, the function and the offset in it (the core's build ID is the
// event's).
type Frame struct {
	Module   string `json:"module"`
	RelPC    string `json:"rel_pc"`
	BuildID  string `json:"build_id,omitempty"`
	Function string `json:"function,omitempty"`
	Offset   *int64 `json:"offset,omitempty"`
}

// Fields are the crash event's own fields and ExitCommon. VC and Core are the crashed build's: the caller fills them
// from Crash.Version (the client's version code formula lives in the telemetry package).
type Fields struct {
	legacyID     string  // Internal only, never part of the event.
	ExitProcess  string  `json:"exit_process"`
	ExitT        int64   `json:"exit_t"`
	VC           int64   `json:"vc"`
	Core         string  `json:"core"`
	UptimeS      int64   `json:"uptime_s,omitempty"`
	ABI          string  `json:"abi"`
	Kind         string  `json:"kind"`
	Panic        string  `json:"panic,omitempty"`
	FaultRelPC   string  `json:"fault_rel_pc,omitempty"`
	BuildID      string  `json:"build_id,omitempty"`
	Signal       string  `json:"signal,omitempty"`
	WinException string  `json:"win_exception,omitempty"`
	Abort        string  `json:"abort,omitempty"`
	Frames       []Frame `json:"frames,omitempty"`
}

// Crash is a crash event to queue: its stable id, the process that records it, when the crash happened, the version
// of the crashed build ("" for the running one) and the fields.
type Crash struct {
	ID       string
	Process  string
	Happened time.Time
	Version  string
	Fields   Fields
}

// now is the clock of a core crash, found when the client reports it.
var now = time.Now

// exitID is the event id of a crash record (TelemetryExits.exitId): 128 bits of a hash of the process and what
// identifies the record, in 32 lowercase hex digits like a random id. The same record always gives the same id.
func exitID(process string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte("crown-exit:" + process))
	for _, part := range parts {
		h.Write([]byte{0})
		h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// abi is ExitCommon.abi on the desktop: GOARCH (delta 1.3.0).
func abi() string { return runtime.GOARCH }

// cut keeps the first n characters of s.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
