package crash

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// The desktop client crash record (#102 writes it, the format is #99's): JSON of at most 64 KiB,
//
//	{"v": 1, "id": "<UUID of the process>", "t": <unix ms>, "uptime_s": 3600, "vn": "1.0.0-pre.3",
//	 "win_exception": "0xC0000005", "signal": 11, "abort": true,
//	 "frames": [{"module": "Crown.exe", "rel_pc": "0x4d5e6f", "build_id": "0c0871ff8f8d4745be11eb19fd931f421"}]}
//
// win_exception on Windows only, signal on POSIX only, abort for qFatal, std::terminate and abort; at most 30 frames,
// the module a file name without its path, build_id the identity of the client's binary on its own frames (contract
// 1.5.0). The record carries no exception text and no path. Fields it does not know
// are dropped; a record against the format is rejected whole.
// The Go desktop event loop can mark a panic with coordinator_panic:true.
// That record carries only the common metadata and no native evidence.

// MaxRecordBytes is the record's size limit.
const MaxRecordBytes = 64 << 10

// recordVersion is the record's v.
const recordVersion = 1

var (
	// ErrRecordTooBig: the record is over MaxRecordBytes.
	ErrRecordTooBig = errors.New("crash: the record is over 64 KiB")
	// ErrBadRecord: the record is not JSON of the format.
	ErrBadRecord = errors.New("crash: the record is broken")
)

var (
	uuidRe         = regexp.MustCompile(`^(?i)[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}$`)
	winExceptionRe = regexp.MustCompile(`^0x[0-9A-F]{8}$`)
	relPCRe        = regexp.MustCompile(`^0x[0-9a-f]{1,16}$`)
	// frameBuildIDRe is NativeFrame.build_id.
	frameBuildIDRe = regexp.MustCompile(`^[0-9a-f]{16,64}$`)
	// moduleRe and versionRe keep free text out of the event: a file name, a version such as 1.0.0-pre.3.
	moduleRe  = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)
	versionRe = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,64}$`)
)

type nativeRecord struct {
	V                *int           `json:"v"`
	ID               *string        `json:"id"`
	T                *int64         `json:"t"`
	UptimeS          *int64         `json:"uptime_s"`
	VN               *string        `json:"vn"`
	WinException     *string        `json:"win_exception"`
	Signal           *int           `json:"signal"`
	Abort            *bool          `json:"abort"`
	Frames           *[]nativeFrame `json:"frames"`
	CoordinatorPanic bool           `json:"coordinator_panic"`
}

type nativeFrame struct {
	Module  *string `json:"module"`
	RelPC   *string `json:"rel_pc"`
	BuildID *string `json:"build_id,omitempty"`
}

// FromNativeRecord builds the client's UI crash event. Its id depends only
// on the recorded process id and time, including for a coordinator panic.
func FromNativeRecord(record []byte) (Crash, error) {
	if len(record) > MaxRecordBytes {
		return Crash{}, ErrRecordTooBig
	}
	var r nativeRecord
	if err := decodeObject(record, &r); err != nil {
		return Crash{}, ErrBadRecord
	}
	if r.V == nil || *r.V != recordVersion || r.ID == nil || !uuidRe.MatchString(*r.ID) || r.T == nil || *r.T <= 0 ||
		r.VN == nil || !versionRe.MatchString(*r.VN) || (r.UptimeS != nil && *r.UptimeS < 0) {
		return Crash{}, ErrBadRecord
	}
	fields := Fields{
		ExitProcess: ProcessUI,
		ExitT:       *r.T,
		ABI:         abi(),
		Kind:        KindNative,
	}
	if r.CoordinatorPanic {
		if r.Frames != nil || r.Signal != nil || r.WinException != nil || r.Abort != nil {
			return Crash{}, ErrBadRecord
		}
		fields.Kind = KindGoPanic
	}
	if r.UptimeS != nil {
		fields.UptimeS = *r.UptimeS
	}
	if r.WinException != nil {
		code := "0x" + strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(*r.WinException, "0x"), "0X"))
		if !winExceptionRe.MatchString(code) {
			return Crash{}, ErrBadRecord
		}
		fields.WinException = code
	}
	if r.Signal != nil {
		if *r.Signal < 1 || *r.Signal > 64 {
			return Crash{}, ErrBadRecord
		}
		fields.Signal = SignalName(*r.Signal)
	}
	if r.Abort != nil && *r.Abort {
		// The contract's abort is the abort message; the client sends none (no text in the record), only the mark.
		fields.Abort = "abort"
	}
	if r.Frames != nil {
		if len(*r.Frames) > MaxFrames {
			return Crash{}, ErrBadRecord
		}
		for _, f := range *r.Frames {
			if f.Module == nil || f.RelPC == nil {
				return Crash{}, ErrBadRecord
			}
			// A module name with a path or free text is hidden, the frame kept (Kotlin's "?" for none).
			module := *f.Module
			if !moduleName(module) {
				module = "?"
			}
			pc := strings.ToLower(*f.RelPC)
			if !relPCRe.MatchString(pc) {
				return Crash{}, ErrBadRecord
			}
			frame := Frame{Module: module, RelPC: canonicalPC(pc)}
			if f.BuildID != nil {
				if !frameBuildIDRe.MatchString(*f.BuildID) {
					return Crash{}, ErrBadRecord
				}
				if clientModule(module) {
					frame.BuildID = *f.BuildID
				}
			}
			fields.Frames = append(fields.Frames, frame)
		}
	}
	happened := time.UnixMilli(*r.T)
	id := exitID(ProcessUI, strings.ToLower(strings.ReplaceAll(*r.ID, "-", "")), strconv.FormatInt(*r.T, 10))
	return Crash{ID: id, Process: ProcessUI, Happened: happened, Version: *r.VN, Fields: fields}, nil
}

// decodeObject decodes a JSON object strictly by type: a field of a wrong type or trailing data is an error.
func decodeObject(data []byte, into any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return ErrBadRecord
	}
	return json.Unmarshal(trimmed, into)
}

// Only the desktop client's own frames carry an image identity.
func clientModule(name string) bool {
	switch strings.ToLower(name) {
	case "crown", "crown.exe", "crownui", "crownui.exe", "crowndesktop", "crowndesktop.exe":
		return true
	}
	return false
}

// moduleName: a file name without a path, as the record has it.
func moduleName(name string) bool {
	return len(name) <= maxModule && moduleRe.MatchString(name) && name != "." && name != ".."
}

// canonicalPC drops the leading zeros: "0x0004d5e6f" → "0x4d5e6f".
func canonicalPC(pc string) string {
	value, _ := strconv.ParseUint(pc[2:], 16, 64)
	return hexPC(value)
}

// SignalName is the POSIX signal's name (TelemetryExits.signalName), with the numbers of Linux and macOS that differ;
// "SIG<n>" for another number.
func SignalName(number int) string {
	switch number {
	case 4:
		return "SIGILL"
	case 5:
		return "SIGTRAP"
	case 6:
		return "SIGABRT"
	case 8:
		return "SIGFPE"
	case 9:
		return "SIGKILL"
	case 11:
		return "SIGSEGV"
	}
	if name, ok := platformSignals()[number]; ok {
		return name
	}
	return "SIG" + strconv.Itoa(number)
}

// platformSignals are the numbers that differ between the systems: the record is read on the system that wrote it.
func platformSignals() map[int]string {
	if runtime.GOOS == "darwin" {
		return map[int]string{10: "SIGBUS", 12: "SIGSYS"}
	}
	return map[int]string{7: "SIGBUS", 31: "SIGSYS"}
}
