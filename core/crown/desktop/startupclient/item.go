// Package startupclient manages only this installation's per-user login
// item. There is no migration or repair of other applications' entries.
package startupclient

import "errors"

type Item interface {
	Enabled() (bool, error)
	Set(bool) error
}

var errConflict = errors.New("login item cannot be verified")

func Status(item Item) (bool, string) {
	enabled, err := item.Enabled()
	if err != nil {
		return false, "conflict"
	}
	return enabled, ""
}

// Check for an external edit before changing anything. Even after an API
// error use the observed registration state, never the requested value.
func Change(item Item, on bool) (bool, string, string) {
	enabled, note := Status(item)
	if note != "" || enabled == on {
		return enabled, note, "changed"
	}
	err := item.Set(on)
	enabled, note = Status(item)
	if err != nil || note != "" || enabled != on {
		return enabled, note, "login"
	}
	return enabled, note, ""
}
