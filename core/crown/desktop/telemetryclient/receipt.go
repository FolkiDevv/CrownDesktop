package telemetryclient

import "time"

// Receipt is stored with the Qt settings, never with the device's identity.
// A zero receipt after a change means remove both keys.
type Receipt struct {
	Number string `json:"telemetry_last_log_id,omitempty"`
	At     int64  `json:"telemetry_last_log_t,omitempty"`
}

// Receipt is only authoritative for a registered, responding stand core.
// An absent backend or a failed read must never erase the old settings.
func (c *Client) Receipt() (Receipt, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch c.view.Mode {
	case "off", "enabled", "farewell":
		return c.receipt.last, c.ctx.Err() == nil
	}
	return Receipt{}, false
}

type receiptState struct {
	last               Receipt
	previous, offSince time.Time
}

// Qt's core can briefly answer off after a restart. Require 30 seconds of
// uninterrupted negative answers, with no gap over two five-second polls.
func (r *receiptState) observe(mode string, now time.Time) bool {
	if mode != "off" {
		r.offSince = time.Time{}
		return false
	}
	if r.offSince.IsZero() || now.Sub(r.previous) > 10*time.Second || now.Before(r.previous) {
		r.offSince = now
	}
	r.previous = now
	if r.last.Number == "" || now.Sub(r.offSince) < 30*time.Second {
		return false
	}
	r.last = Receipt{}
	return true
}
