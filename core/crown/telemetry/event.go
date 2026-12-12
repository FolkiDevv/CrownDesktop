package telemetry

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"runtime"
	"strconv"
)

// The envelope of an event and the header of a batch (contract 1.2.0 with the desktop delta 1.3.0 of #96): the common
// fields every event has and the type's own fields.

const (
	// ProcessCore marks the events of the Go core, ProcessUI those of the Qt client (CrownTelemetryRecord).
	ProcessCore = "core"
	ProcessUI   = "ui"
	// Schema is BatchHeader.schema: it grows only on incompatible changes; the delta 1.3.0 keeps it.
	Schema = 1
	// noBoot is the boot of a desktop event: the OS keeps no boot count, the contract's -1 for "unknown".
	noBoot = -1
)

// typeRe is EventCommon.type.
var typeRe = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

var errNotObject = errors.New("telemetry: the fields are not a JSON object")

// NetContext is EventCommon.net. The desktop has no cellular data of its own: wifi, ethernet, other or none.
type NetContext struct {
	Type string `json:"type"`
}

const (
	NetWifi     = "wifi"
	NetEthernet = "ethernet"
	NetOther    = "other"
	NetNone     = "none"
)

// NewID is a random 128-bit event id in 32 lowercase hex digits (EventCommon.id).
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand never fails on the supported systems
	}
	return hex.EncodeToString(b[:])
}

// envelope is what the core stamps on every event; the type's fields come on top, under the envelope's keys.
type envelope struct {
	ID      string
	Seq     int64
	Type    string
	T       int64
	Mono    int64
	Process string
	Net     NetContext
}

// body is the event's JSON as it goes into a batch: fields (a JSON object, nil for none) with the envelope's keys,
// which win over the same keys in fields.
func (e envelope) body(fields []byte) ([]byte, error) {
	object := map[string]json.RawMessage{}
	if len(fields) > 0 {
		if err := json.Unmarshal(fields, &object); err != nil || object == nil {
			return nil, errNotObject
		}
	}
	put := func(key string, value any) {
		raw, _ := json.Marshal(value)
		object[key] = raw
	}
	put("id", e.ID)
	put("seq", e.Seq)
	put("type", e.Type)
	put("t", e.T)
	put("mono", e.Mono)
	put("boot", noBoot)
	put("process", e.Process)
	put("net", e.Net)
	return json.Marshal(object)
}

// BatchHeader is the header of a batch (contract BatchHeader with the delta 1.3.0): a desktop batch carries platform
// and os_version and no sdk, manufacturer or boot; model only when the client knows one.
type BatchHeader struct {
	Schema     int        `json:"schema"`
	Identities []Identity `json:"identities"`
	VC         int64      `json:"vc"`
	VN         string     `json:"vn"`
	Core       string     `json:"core"`
	Model      string     `json:"model,omitempty"`
	ABI        string     `json:"abi"`
	SentT      int64      `json:"sent_t"`
	SentMono   int64      `json:"sent_mono"`
	Route      string     `json:"route,omitempty"`
	Platform   string     `json:"platform"`
	OSVersion  string     `json:"os_version,omitempty"`
}

// Platform is BatchHeader.platform of this build: windows, linux or macos.
func Platform() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return runtime.GOOS
}

// VersionCode is the versionCode of a desktop version, the formula of Crown Android (buildSrc Fork.kt):
// ((MAJOR·100 + MINOR)·100 + PATCH)·1000 + build, where build is N of "-pre.N" and 999 for a stable release; 0 for a
// version it cannot read (a local build).
func VersionCode(version string) int64 {
	match := versionRe.FindStringSubmatch(version)
	if match == nil {
		return 0
	}
	var parts [3]int64
	for i := range parts {
		parts[i], _ = strconv.ParseInt(match[i+1], 10, 64)
	}
	if parts[0] > 20 || parts[1] > 99 || parts[2] > 99 {
		return 0
	}
	build := int64(999)
	if match[4] != "" {
		n, _ := strconv.ParseInt(match[4], 10, 64)
		if n < 1 || n > 998 {
			return 0
		}
		build = n
	}
	return ((parts[0]*100+parts[1])*100+parts[2])*1000 + build
}

var versionRe = regexp.MustCompile(`^v?(\d{1,2})\.(\d{1,2})\.(\d{1,2})(?:-pre\.(\d{1,3}))?$`)
