package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"sync"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry/crash"
	"google.golang.org/protobuf/proto"
)

// The synthetic stand can provide one folder for one registration. No
// launcher, renderer or profile can select a folder or supply raw stderr.
// As in Qt CrashFolder, keep the first ten reports, oldest first. Use a
// single atomic replacement in the isolated store, never a path from a
// report. The epoch is supplied independently by the private owner and
// must change on withdrawal, including across restarts.
const (
	standCrashFile     = "exits.v1"
	standCrashAge      = 7 * 24 * time.Hour
	standCrashCapacity = 10
)

type standCrashFolder struct {
	files           store.Files
	epoch           uint64
	group, revision int64
	withdrawn       bool
	done            chan struct{}
	consent         context.Context
	slots           chan struct{}
	clientDone      chan struct{}
	// One file across all processes. Keep the disk lock out of every
	// RPC so a coordinator can journal a panic during delivery.
	disk, delivery sync.Mutex
}

// Pin the registration once. Even a rejoin cannot restart this batch.
func (w *profileWindow) offerStandCrashes() {
	s := w.stand
	if s == nil || !s.registered || s.group <= 0 || s.crashes == nil {
		return
	}
	q := s.crashes
	if q.withdrawn || q.done != nil || q.group != s.group || q.revision != w.list.generation {
		return
	}
	consent := w.telemetry.RemoteConsent()
	send := w.telemetry.CrashGrant()
	if send == nil || consent == nil || consent.Err() != nil {
		return
	}
	q.consent = consent
	q.slots = make(chan struct{}, standCrashCapacity)
	done := make(chan struct{})
	q.done = done
	go func() {
		defer close(done)
		q.drain(time.Now(), send)
	}()
}

// Each entry carries a timestamp and a length-prefixed RPC body. Bound
// length and count before decoding, and never overwrite unreadable data.
func (q *standCrashFolder) read(now time.Time) ([][]byte, bool) {
	return q.rows(now, false)
}

// Rewrite a legacy batch atomically before delivery. A failed rewrite
// leaves the old batch for retry, never forwarding a raw or partial row.
// A caller asking to migrate owns disk or is alone before handoff.
func (q *standCrashFolder) rows(now time.Time, migrate bool) ([][]byte, bool) {
	if q.files == nil || q.epoch == 0 || q.group <= 0 || q.revision < 0 {
		return nil, false
	}
	raw, err := q.files.Load(standCrashFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	if err != nil || len(raw) < 24 || binary.LittleEndian.Uint64(raw) != q.epoch ||
		binary.LittleEndian.Uint64(raw[8:]) != uint64(q.group) || binary.LittleEndian.Uint64(raw[16:]) != uint64(q.revision) {
		return nil, false
	}
	var rows [][]byte
	var dirty bool
	var prev int64
	raw = raw[24:]
	for n := 0; len(raw) > 0; n++ {
		if len(raw) < 12 || n >= standCrashCapacity {
			return nil, false
		}
		when := int64(binary.LittleEndian.Uint64(raw))
		size := int(binary.LittleEndian.Uint32(raw[8:]))
		if when <= 0 || when < prev || when > now.UnixMilli() || size <= 0 || size > standCrashMethod().request || size > len(raw)-12 {
			return nil, false
		}
		prev = when
		if when >= now.Add(-standCrashAge).UnixMilli() {
			row := raw[:12+size]
			if migrate {
				var r api.TelemetryReportCrashRequest
				var clean []byte
				if proto.Unmarshal(row[12:], &r) == nil {
					clean = crashRow(when, &r)
				}
				if !bytes.Equal(row, clean) {
					dirty = true
				}
				row = clean
			}
			if row != nil {
				rows = append(rows, row)
			}
		} else {
			dirty = true
		}
		raw = raw[12+size:]
	}
	return rows, !migrate || !dirty || q.save(rows)
}

func (q *standCrashFolder) save(rows [][]byte) bool {
	raw := make([]byte, 24)
	binary.LittleEndian.PutUint64(raw, q.epoch)
	binary.LittleEndian.PutUint64(raw[8:], uint64(q.group))
	binary.LittleEndian.PutUint64(raw[16:], uint64(q.revision))
	for _, row := range rows {
		raw = append(raw, row...)
	}
	return q.files.Save(standCrashFile, raw) == nil
}

func (q *standCrashFolder) record(now time.Time, r *api.TelemetryReportCrashRequest) bool {
	if q.withdrawn || q.done != nil {
		return false
	}
	return q.appendLocked(now, r)
}

func (q *standCrashFolder) appendReport(consent context.Context, r *api.TelemetryReportCrashRequest) bool {
	q.disk.Lock()
	defer q.disk.Unlock()
	return consent.Err() == nil && q.appendLocked(time.Now(), r)
}

func (q *standCrashFolder) appendLocked(now time.Time, r *api.TelemetryReportCrashRequest) bool {
	row := crashRow(now.UnixMilli(), r)
	if row == nil {
		return false
	}
	rows, ok := q.rows(now, true)
	return ok && len(rows) < standCrashCapacity && q.save(append(rows, row))
}

func (q *standCrashFolder) drain(now time.Time, send func(*api.TelemetryReportCrashRequest) bool) {
	q.delivery.Lock()
	defer q.delivery.Unlock()
	q.disk.Lock()
	if current := time.Now(); current.After(now) {
		now = current
	}
	rows, ok := q.rows(now, true)
	q.disk.Unlock()
	if !ok || send == nil {
		return
	}
	for _, row := range rows {
		var r api.TelemetryReportCrashRequest
		// As in Qt, discard a broken entry. A lost answer or failed
		// state export instead keeps this entry and every later one.
		if proto.Unmarshal(row[12:], &r) == nil && standCrashMethod().accepts(&r, &api.TelemetryReportCrashResponse{}) && !send(&r) {
			return
		}
		if !q.retire(now, row) {
			return
		}
	}
}

// Another process may have appended during the RPC. Retire only the
// acknowledged head, preserving every subsequent report.
func (q *standCrashFolder) retire(now time.Time, head []byte) bool {
	q.disk.Lock()
	defer q.disk.Unlock()
	if current := time.Now(); current.After(now) {
		now = current
	}
	rows, ok := q.rows(now, true)
	return ok && len(rows) > 0 && bytes.Equal(rows[0], head) && q.save(rows[1:])
}

// Rebuild the envelope and payload before either disk or IPC. Only
// allow the minimal native fields or a sanitized core traceback.
func crashRow(when int64, r *api.TelemetryReportCrashRequest) []byte {
	if when <= 0 || !standCrashMethod().accepts(r, &api.TelemetryReportCrashResponse{}) {
		return nil
	}
	safe := &api.TelemetryReportCrashRequest{Source: r.Source, ExitCode: r.ExitCode, UptimeS: r.UptimeS}
	switch r.Source {
	case "core_stderr":
		safe.Payload = crash.SafeCoreTail(r.Payload, int(r.ExitCode), r.UptimeS)
	case "native_record":
		var err error
		safe.Payload, err = crash.SafeNativeRecord(r.Payload)
		if err != nil {
			return nil
		}
	default:
		return nil
	}
	if !standCrashMethod().accepts(safe, &api.TelemetryReportCrashResponse{}) {
		return nil
	}
	body, err := proto.Marshal(safe)
	if err != nil {
		return nil
	}
	row := make([]byte, 12, 12+len(body))
	binary.LittleEndian.PutUint64(row, uint64(when))
	binary.LittleEndian.PutUint32(row[8:], uint32(len(body)))
	return append(row, body...)
}
