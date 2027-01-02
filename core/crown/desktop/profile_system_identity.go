package desktop

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// A system lookup needs a separate owner decision before any OS access.
// Neither the telemetry switch nor a saved URL authorizes the lookup.
// The owner may supply an isolated reader for a synthetic session.
type systemDevicePolicy struct {
	permit func(revision, group int64, raw string) bool
	read   func() (deviceFacts, error)
}

type systemDeviceBinding struct {
	permitted func(revision, group int64, raw string) bool
	read      func() string
	once      sync.Once
	resolved  atomic.Pointer[string]
}

// Keep one value for this locked session, like GetDeviceDetails in Qt.
// No OS call during construction, on the owner loop or at SQL commit.
// A failed read cannot silently fall back to another device identity.
func (p *systemDevicePolicy) bind(persisted string, current func() bool) *systemDeviceBinding {
	read := p.read
	if read == nil {
		read = platformDeviceFacts
	}
	return &systemDeviceBinding{
		permitted: func(r, id int64, raw string) bool {
			return current() && p.permit != nil && p.permit(r, id, raw) && current()
		},
		read: func() string {
			f, err := read()
			if err != nil || f.platform != runtime.GOOS || f.persistedID != "" {
				return ""
			}
			if f.platform == "linux" {
				f.persistedID = persisted
			}
			return f.hardwareID()
		},
	}
}

// Only the fetch worker may initialize the value. The owner loop uses
// the published result directly and never waits on the filesystem.
func (s *systemDeviceBinding) value() string {
	s.once.Do(func() {
		id := s.read()
		s.resolved.Store(&id)
	})
	return *s.resolved.Load()
}
