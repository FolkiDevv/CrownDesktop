package telemetryclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
)

// Settings contains validated, effective settings supplied by the owner.
// Only the subscription URL selects a group. Names or client-provided "own"
// flags are never evidence of ownership. No raw route or game data is used.
type Settings struct {
	Throne, Crown             map[string]any
	Groups                    []Group
	Selected, Auto            bool
	SelectedURL, SelectedName string
}

type Group struct {
	// The Simple roster can attest to membership without Qt group options.
	IdentityOnly                                       bool
	URL                                                string
	Archive, SkipAutoUpdate, AutoClearUnavailable      bool
	FrontProxy, LandingProxy, OwnRoute, ImportSubRoute bool
}

type stamp struct {
	Hash string `json:"hash"`
	At   int64  `json:"at"`
}

const snapshotFile = "snapshot.json"

func (s stamp) due(hash string, now int64) bool {
	return s.Hash != hash || s.At <= 0 || now < s.At || now-s.At >= int64(24*time.Hour/time.Millisecond)
}

func snapshot(input Settings, hashes []string) ([]byte, string, error) {
	// A comma in query/path/userinfo is not a DNS separator. Drop ambiguous
	// lists rather than allowing fragments to be interpreted as host names.
	throne := maps.Clone(input.Throne)
	for key, v := range throne {
		rule, _ := desktop.RuleOf(key)
		if rule.Mask != desktop.MaskDns {
			continue
		}
		if text, ok := v.(string); ok && strings.Contains(text, ",") && (strings.ContainsAny(text, "@%?#\\") || strings.Contains(strings.ReplaceAll(text, "://", ""), "/")) {
			throne[key] = "@"
		}
	}
	settings, unknown := desktop.SnapshotSettings(throne, input.Crown)
	ui := map[string]any{"advanced": settings["crown.advanced_mode"], "launch": "simple", "traffic_mode": settings["crown.traffic_mode"], "language": settings["language"], "theme": settings["crown.theme"], "service_mode": settings["crown.connection_method"]}
	content := map[string]any{"settings": settings, "unlabeled": unknown, "ui": ui, "selected_kind": "none"}
	switch {
	case input.Auto:
		content["selected_kind"] = "auto"
	case input.Selected && telemetry.IsOwn(input.SelectedURL, hashes):
		content["selected_kind"] = "own"
		if input.SelectedName != "" {
			name := []rune(input.SelectedName)
			content["selected_server"] = map[string]string{"name": string(name[:min(200, len(name))])}
		}
	case input.Selected:
		content["selected_kind"] = "foreign"
		content["selected_server"] = map[string]bool{"foreign": true}
	}
	groups := make(map[string]Group)
	for _, g := range input.Groups {
		if !telemetry.IsOwn(g.URL, hashes) {
			continue
		}
		short := telemetry.ShortUUID(g.URL)
		if short == "" {
			continue
		}
		sub := telemetry.SubHash(short)
		if _, ok := groups[sub]; !ok {
			groups[sub] = g
		}
	}
	rows := []map[string]any{}
	for _, sub := range slices.Sorted(maps.Keys(groups)) {
		g := groups[sub]
		if g.IdentityOnly {
			rows = append(rows, map[string]any{"sub": sub})
		} else {
			rows = append(rows, map[string]any{"sub": sub, "archive": g.Archive, "skip_auto_update": g.SkipAutoUpdate, "auto_clear_unavailable": g.AutoClearUnavailable, "front_proxy": g.FrontProxy, "landing_proxy": g.LandingProxy, "own_route": g.OwnRoute, "import_sub_route": g.ImportSubRoute, "options": map[string]any{}})
		}
		// Bound work before encoding and trimming to the wire limit.
		if len(rows) > 310 {
			content["truncated"] = true
			break
		}
	}
	for {
		content["groups"] = rows
		raw, err := json.Marshal(content)
		if err != nil {
			return nil, "", err
		}
		if len(raw) <= 60<<10 {
			digest := sha256.Sum256(raw)
			hash := hex.EncodeToString(digest[:])
			content["hash"] = hash
			fields, err := json.Marshal(content)
			return fields, hash, err
		}
		if len(rows) == 0 {
			return nil, "", errBlocked
		}
		rows = rows[:len(rows)-1]
		content["truncated"] = true
	}
}

// Reserve the single worker synchronously. An old timer cannot borrow the
// consent of a new roster, even if the identities happen to be identical.
func (c *Client) beginSettings(origin <-chan int) context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx := c.consent
	if ctx == nil || ctx.Err() != nil || c.view.Mode != "enabled" || !c.view.Runner || c.recording ||
		(origin != nil && origin != c.scores) {
		return nil
	}
	c.recording = true
	c.wg.Add(1)
	return ctx
}

// QueueSettings takes ownership of a private immutable projection for the
// RunScores generation that scheduled it. Nil means refused or busy. The
// single buffered result is true for an unchanged or durably marked snapshot.
func (c *Client) QueueSettings(origin <-chan int, input Settings) <-chan bool {
	if origin == nil {
		return nil
	}
	ctx := c.beginSettings(origin)
	if ctx == nil {
		return nil
	}
	done := make(chan bool, 1)
	go c.recordSettings(ctx, func(context.Context) (Settings, error) { return input, nil }, done)
	return done
}

// RecordSettings gathers private values only within an active consent. It
// reports whether the core queued a new snapshot, not an unchanged marker.
func (c *Client) RecordSettings(gather func(context.Context) (Settings, error)) (bool, error) {
	if gather == nil {
		return false, nil
	}
	ctx := c.beginSettings(nil)
	if ctx == nil {
		return false, nil
	}
	return c.recordSettings(ctx, gather, nil)
}

func (c *Client) recordSettings(ctx context.Context, gather func(context.Context) (Settings, error), done chan bool) (queued bool, err error) {
	unchanged := false
	defer func() {
		c.mu.Lock()
		if c.dropStamp {
			c.mu.Unlock()
			c.clearSnapshot()
			c.mu.Lock()
		}
		if ctx.Err() != nil || ctx != c.consent {
			queued, err = false, errBlocked
		}
		c.recording = false
		if done != nil {
			done <- err == nil && (queued || unchanged)
		}
		c.mu.Unlock()
		c.wg.Done()
	}()
	if ctx.Err() != nil || !c.authorized(ctx) {
		return false, errBlocked
	}
	data, err := gather(ctx)
	if err != nil || ctx.Err() != nil {
		return false, errBlocked
	}
	fields, hash, err := snapshot(data, c.hashes)
	if err != nil || ctx.Err() != nil {
		return false, errBlocked
	}
	var stored stamp
	raw, err := c.files.Load(snapshotFile)
	if ctx.Err() != nil || err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, errBlocked
	}
	if err == nil && (len(raw) > 64<<10 || json.Unmarshal(raw, &stored) != nil) {
		return false, errBlocked
	}
	// If invalidation previously failed, never treat another roster's
	// marker as success. The retiring worker retries the clear above.
	c.mu.Lock()
	discard := c.dropStamp
	pending := c.pendingStamp
	c.mu.Unlock()
	if discard {
		return false, errBlocked
	}
	// A positive acknowledgment is newer than the file, including when
	// reverting to its old value. Never block a different event on this save.
	if pending.Hash != "" {
		stored = pending
	}
	now := time.Now().UnixMilli()
	if !stored.due(hash, now) {
		unchanged = true
		if pending.Hash != "" {
			return false, c.saveStamp(ctx, pending)
		}
		return false, nil
	}
	var result api.TelemetryRecordResponse
	err = c.core.request(ctx, "Record", &api.TelemetryRecordRequest{Type: "settings_snapshot", FieldsJson: string(fields)}, &result, 0)
	if err != nil || ctx.Err() != nil {
		return false, errBlocked
	}
	if !result.Queued {
		return false, nil
	}
	signal(c.refresh)
	return true, c.saveStamp(ctx, stamp{Hash: hash, At: now})
}

// Keep only the acknowledged hash and original timestamp until the write
// succeeds, a newer event replaces them, or the consent ends.
func (c *Client) saveStamp(ctx context.Context, value stamp) error {
	if ctx.Err() != nil {
		return errBlocked
	}
	raw, _ := json.Marshal(value)
	err := c.files.Save(snapshotFile, raw)
	c.mu.Lock()
	if ctx == c.consent && ctx.Err() == nil && !c.dropStamp {
		if err == nil {
			value = stamp{}
		}
		c.pendingStamp = value
	}
	c.mu.Unlock()
	return err
}

// The client loop has revoked admission and has yet to publish a successor.
// A retiring worker may already be saving its marker. Let it clear the file
// before releasing the slot, without delaying revocation on an RPC or gather.
func (c *Client) forgetSnapshot() {
	c.mu.Lock()
	c.dropStamp = true
	c.pendingStamp = stamp{}
	busy := c.recording
	c.mu.Unlock()
	if !busy {
		c.clearSnapshot()
	}
}

// Files has no delete operation. The empty object is Qt's absent marker.
// Leave unknown or unreadable files alone.
func (c *Client) clearSnapshot() {
	raw, err := c.files.Load(snapshotFile)
	var old stamp
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err == nil && len(raw) <= 64<<10 && json.Unmarshal(raw, &old) == nil && old.Hash != "" && old.At > 0 {
		if c.files.Save(snapshotFile, []byte("{}")) != nil {
			return
		}
	}
	c.mu.Lock()
	c.dropStamp = false
	c.mu.Unlock()
}
