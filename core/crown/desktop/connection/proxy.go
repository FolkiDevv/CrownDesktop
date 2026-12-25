package connection

import (
	"context"
	"errors"
	"sort"
)

// ProxyBackend reads and writes the system proxy settings of one OS. Read returns only the keys Desired may change.
type ProxyBackend interface {
	Read(ctx context.Context) (Settings, error)
	// Desired is what pointing the system at host:port means, given the current settings.
	Desired(current Settings, host string, port uint16) Settings
	// Write sets every key of values; an empty value with remove=true for a key unsets it. It announces the change.
	Write(ctx context.Context, values Settings, remove []string) error
}

// ProxyResult says what Restore did.
type ProxyResult struct {
	Restored []string
	// Kept are keys someone else changed after Apply; their new value stays.
	Kept []string
}

// applyProxy records the user's settings in the journal first, then writes ours. A crash between the two leaves a
// record whose Applied values never reached the system, and recovery leaves such keys alone.
func applyProxy(ctx context.Context, backend ProxyBackend, journal Journal, record *Record, host string, port uint16) error {
	current, err := backend.Read(ctx)
	if err != nil {
		return err
	}
	desired := backend.Desired(current, host, port)
	before := Settings{}
	applied := Settings{}
	if record.Proxy != nil {
		// A second Apply (another port) must not record our own values as the user's.
		before = record.Proxy.Before.clone()
		applied = record.Proxy.Applied.clone()
	}
	for k, v := range desired {
		if _, known := applied[k]; !known {
			if old, ok := current[k]; ok {
				before[k] = old
			}
		}
		applied[k] = v
	}
	record.Proxy = &ProxyRecord{Before: before, Applied: applied}
	if err := journal.Save(record); err != nil {
		return err
	}
	return backend.Write(ctx, desired, nil)
}

// restoreProxy undoes Apply key by key: a key still holding our value goes back to the user's, a key someone changed
// meanwhile keeps the new value. The record is dropped from the journal only after the restore succeeded.
func restoreProxy(ctx context.Context, backend ProxyBackend, journal Journal, record *Record) (ProxyResult, error) {
	var result ProxyResult
	if record == nil || record.Proxy == nil {
		return result, nil
	}
	current, err := backend.Read(ctx)
	if err != nil {
		return result, err
	}
	values := Settings{}
	var remove []string
	keys := make([]string, 0, len(record.Proxy.Applied))
	for k := range record.Proxy.Applied {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ours := record.Proxy.Applied[k]
		now, present := current[k]
		if !present || now != ours {
			result.Kept = append(result.Kept, k)
			continue
		}
		if old, had := record.Proxy.Before[k]; had {
			if old != now {
				values[k] = old
				result.Restored = append(result.Restored, k)
			}
		} else {
			remove = append(remove, k)
			result.Restored = append(result.Restored, k)
		}
	}
	if len(values) > 0 || len(remove) > 0 {
		if err := backend.Write(ctx, values, remove); err != nil {
			return result, err
		}
	}
	record.Proxy = nil
	return result, nil
}

// unsupportedProxy refuses the system proxy on an OS without an adapter: never a silent no-op.
type unsupportedProxy struct{}

func (unsupportedProxy) Read(context.Context) (Settings, error) { return nil, ErrUnsupported }
func (unsupportedProxy) Desired(Settings, string, uint16) Settings {
	return nil
}
func (unsupportedProxy) Write(context.Context, Settings, []string) error { return ErrUnsupported }

var errNoProxyTool = errors.New("connection: no system proxy tool was found")
