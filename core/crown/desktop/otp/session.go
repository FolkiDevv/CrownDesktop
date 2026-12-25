package otp

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"ThroneCore/crown/launchplan"

	"github.com/sagernet/sing-box/adapter"
)

var (
	ErrManual = errors.New("otp: automatic answer unavailable")
	ErrWait   = errors.New("otp: wait for a different code")
	ErrSubmit = errors.New("otp: challenge submission failed")
)

// Session belongs to one launch and one endpoint. Discard it on stop.
// No reusable credential or plaintext code is kept between calls.
type Session struct {
	db        *sql.DB
	profileID int64
	tag       string
	identity  identity

	mu         sync.Mutex
	minCounter int64
	lastID     string
	lastTOTP   time.Time
	rejects    int
	rejectedAt time.Time
}

func (*Session) String() string     { return "otp.Session{[redacted]}" }
func (s *Session) GoString() string { return s.String() }

// PrepareOpenVPN uses the owner's trusted local database and the endpoint
// tag assigned by the launch coordinator. Never pass an import or a remote
// profile ID. This only prepares authentication, not the tunnel or its TLS policy.
func PrepareOpenVPN(ctx context.Context, db *sql.DB, profileID int64, tag string) (*Session, launchplan.OpenVPNAuthFields, error) {
	var empty launchplan.OpenVPNAuthFields
	if db == nil || tag == "" {
		return nil, empty, ErrUnbound
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, empty, storeError(ctx)
	}
	defer tx.Rollback()
	b, err := load(ctx, tx, profileID)
	if err != nil {
		return nil, empty, err
	}
	return &Session{
		db: db, profileID: profileID, tag: tag,
		identity: b.identity, minCounter: b.entry.counter,
	}, b.fields, nil
}

// Respond reads the current prompt from the running launch's own endpoint.
// Call on status changes, and poll again on ErrWait. A settled endpoint or
// an already submitted prompt is a no-op. No answer is returned to the caller.
func (s *Session) Respond(ctx context.Context, endpoint adapter.OpenVPNEndpoint, now time.Time) error {
	if s == nil || s.db == nil || endpoint == nil || endpoint.Tag() != s.tag || now.Unix() < 0 {
		return ErrManual
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	status := endpoint.OpenVPNStatus()
	if status.State == adapter.OpenVPNStateConnected && status.TunnelInfo != nil && now.Sub(s.rejectedAt) >= time.Minute {
		s.rejects = 0
	}
	c := status.Challenge
	if c == nil {
		return nil
	}
	if status.State != adapter.OpenVPNStateAuthPending || c.ID == "" ||
		(!c.Deadline.IsZero() && !now.Before(c.Deadline)) || (c.Kind != "credentials" && c.Kind != "secret") {
		return ErrManual
	}
	if c.ID == s.lastID {
		return nil
	}
	if c.PreviousError != "" && s.rejects >= 3 {
		return ErrManual
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storeError(ctx)
	}
	defer tx.Rollback()
	b, err := load(ctx, tx, s.profileID)
	if err != nil {
		return err
	}
	if b.identity != s.identity || (b.entry.kind == hotp && b.entry.counter < s.minCounter) {
		return ErrChanged
	}
	if c.Kind == "credentials" && b.auth.Username == "" && b.auth.Password == "" {
		return ErrManual
	}
	code := b.entry.nextCode(now)
	if b.entry.kind == totp && c.PreviousError != "" && !s.lastTOTP.IsZero() && code == b.entry.nextCode(s.lastTOTP) {
		return ErrWait
	}
	if b.entry.kind == hotp {
		result, err := tx.ExecContext(ctx, `UPDATE otp_profiles SET counter=counter+1, updated_at=strftime('%s','now')
			WHERE id=? AND type=1 AND counter=?`, b.id, b.entry.counter)
		if err != nil {
			return storeError(ctx)
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return storeError(ctx)
		}
	}
	// A failed submission may cost a step. Replaying a spent step is worse.
	if err := tx.Commit(); err != nil {
		return storeError(ctx)
	}
	if b.entry.kind == hotp {
		s.minCounter = b.entry.counter + 1
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	answer := adapter.OpenVPNChallengeResponse{Secret: code}
	if c.Kind == "credentials" {
		answer.Username = strings.ReplaceAll(b.auth.Username, launchplan.OTPPlaceholder, code)
		answer.Password = strings.ReplaceAll(b.auth.Password, launchplan.OTPPlaceholder, code)
	}
	s.lastID = c.ID
	if b.entry.kind == totp {
		s.lastTOTP = now
	}
	if c.PreviousError != "" {
		s.rejects++
		s.rejectedAt = now
	}
	if endpoint.CompleteChallenge(c.ID, answer) != nil {
		return ErrSubmit
	}
	return nil
}
