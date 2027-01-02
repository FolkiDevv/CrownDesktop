package crash

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"regexp"
	"strings"
	"time"
)

// Accept Crown releases and previews, plus legacy two-component versions.
// The parser's generic filename alphabet alone would also admit hostnames.
var storedVersion = regexp.MustCompile(`^v?[0-9]{1,2}\.[0-9]{1,2}(?:\.[0-9]{1,2}(?:-pre\.[0-9]{1,3})?)?$`)

// SafeNativeRecord rebuilds a v1 record before it reaches private storage.
// Preserve the original process identifier and timestamp for deduplication.
// Only the two client markers and validated native evidence are retained.
func SafeNativeRecord(data []byte) ([]byte, error) {
	if len(data) > MaxRecordBytes {
		return nil, ErrRecordTooBig
	}
	var r nativeRecord
	// Reject duplicate keys and invalid UTF-8. Re-encode the exact spelling
	// of the recognized fields before using the legacy case-folding parser.
	if jsonv2.Unmarshal(data, &r) != nil || r.VN == nil || !storedVersion.MatchString(*r.VN) ||
		r.UptimeS != nil && *r.UptimeS > int64(time.Duration(1<<63-1)/time.Second) {
		return nil, ErrBadRecord
	}
	known, err := json.Marshal(r)
	if err != nil {
		return nil, ErrBadRecord
	}
	event, err := FromNativeRecord(known)
	if err != nil {
		return nil, err
	}
	f := event.Fields
	type frame struct {
		Module  string `json:"module"`
		RelPC   string `json:"rel_pc"`
		BuildID string `json:"build_id,omitempty"`
	}
	var frames []frame
	for _, item := range f.Frames {
		frames = append(frames, frame{storedModule(item.Module), item.RelPC, item.BuildID})
	}
	// Match the existing desktop client's field order and omit absent
	// optional fields, including frames on a coordinator panic.
	result, err := json.Marshal(struct {
		V            int     `json:"v"`
		ID           string  `json:"id"`
		T            int64   `json:"t"`
		Uptime       *int64  `json:"uptime_s,omitempty"`
		Version      string  `json:"vn"`
		WinException string  `json:"win_exception,omitempty"`
		Signal       *int    `json:"signal,omitempty"`
		Abort        bool    `json:"abort,omitempty"`
		Coordinator  bool    `json:"coordinator_panic,omitempty"`
		Frames       []frame `json:"frames,omitempty"`
	}{recordVersion, *r.ID, f.ExitT, r.UptimeS, event.Version, f.WinException, r.Signal, f.Abort != "", f.Kind == KindGoPanic, frames})
	if err != nil {
		return nil, ErrBadRecord
	}
	if len(result) > MaxRecordBytes {
		return nil, ErrRecordTooBig
	}
	return result, nil
}

// Even a syntactically valid base name can contain a username or hostname.
// Keep only known client and runtime images. Unknown frames retain their PC.
func storedModule(name string) string {
	if clientModule(name) {
		return name
	}
	switch strings.ToLower(name) {
	case "qt6core.dll", "qt6gui.dll", "qt6widgets.dll", "qt6network.dll",
		"libqt6core.so.6", "libqt6gui.so.6", "libqt6widgets.so.6", "libqt6network.so.6",
		"qtcore", "qtgui", "qtwidgets", "qtnetwork",
		"ntdll.dll", "kernel32.dll", "kernelbase.dll", "user32.dll", "ucrtbase.dll", "vcruntime140.dll", "msvcp140.dll",
		"libc.so.6", "libstdc++.so.6", "libgcc_s.so.1", "libpthread.so.0", "libsystem_kernel.dylib", "libsystem_pthread.dylib", "libsystem_c.dylib":
		return name
	default:
		return "?"
	}
}
