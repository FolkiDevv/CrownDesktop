package otp

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"math"
	"strings"

	"ThroneCore/crown/launchplan"
)

var (
	ErrUnbound = errors.New("otp: no saved OpenVPN binding")
	ErrChanged = errors.New("otp: binding changed since preparation")
	errStore   = errors.New("otp: cannot read or save the local binding")
)

// Only the HOTP counter may advance while a session is in use, including
// through another profile linked to the same entry.
type identity struct {
	profile, key                    [32]byte
	algorithm, kind, digits, period int
}

type binding struct {
	auth     launchplan.OpenVPNAuth
	fields   launchplan.OpenVPNAuthFields
	id       int32
	entry    entry
	identity identity
}

func (binding) String() string     { return "otp.binding{[redacted]}" }
func (b binding) GoString() string { return b.String() }

// CheckOpenVPN validates just the existing sign-in link in the owner's
// consistent local snapshot. It never writes, computes an OTP or returns credentials.
func CheckOpenVPN(ctx context.Context, tx *sql.Tx, profileID int64) error {
	_, err := load(ctx, tx, profileID)
	return err
}

func load(ctx context.Context, tx *sql.Tx, profileID int64) (binding, error) {
	if profileID < 0 || profileID > math.MaxInt32 || tx == nil {
		return binding{}, ErrUnbound
	}
	// SQLite preserves BLOBs even in a TEXT column. Read the stored bytes
	// just as validation does, then resolve Qt protocol aliases in Go.
	var typ sql.NullString
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT type, outbound_json FROM profiles WHERE id=?`, profileID).Scan(&typ, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return binding{}, ErrUnbound
	}
	if err != nil {
		return binding{}, storeError(ctx)
	}
	if id, _ := launchplan.Canonical(typ.String); id != "openvpn" {
		return binding{}, ErrUnbound
	}
	// Qt exports these exact names. Refuse duplicate keys and never match
	// OTP_PROFILE_ID case-insensitively or turn an absent/null ID into zero.
	var p struct {
		Type string `json:"type"`
		Mode string `json:"mode"`
		OTP  *int32 `json:"otp_profile_id"`
		launchplan.OpenVPNAuth
	}
	if json.Unmarshal(raw, &p) != nil {
		return binding{}, errors.New("otp: malformed OpenVPN profile")
	}
	if id, _ := launchplan.Canonical(p.Type); id != "openvpn" {
		return binding{}, errors.New("otp: malformed OpenVPN profile")
	}
	if p.OTP == nil || *p.OTP < 0 {
		return binding{}, ErrUnbound
	}
	if mode := strings.TrimSpace(p.Mode); mode != "" && mode != "tls" {
		return binding{}, errors.New("otp: expected TLS mode")
	}
	p.AuthRetry = strings.TrimSpace(p.AuthRetry)
	fields, err := p.LiveFields()
	if err != nil {
		return binding{}, err
	}
	// With no configured credentials a static challenge requests both
	// credentials and the secret. Qt needs a manual sign-in in that case.
	if p.StaticChallenge != "" && p.Username == "" && p.Password == "" {
		return binding{}, ErrManual
	}
	var e entry
	var secret string
	err = tx.QueryRowContext(ctx, `SELECT secret, algorithm, type, digits, period, counter
		FROM otp_profiles WHERE id=?`, *p.OTP).Scan(&secret, &e.algorithm, &e.kind, &e.digits, &e.period, &e.counter)
	if errors.Is(err, sql.ErrNoRows) {
		return binding{}, errors.New("otp: linked entry is missing")
	}
	if err != nil {
		return binding{}, storeError(ctx)
	}
	e.key = decodeKey(secret)
	if err := e.validate(); err != nil {
		return binding{}, err
	}
	return binding{
		auth: p.OpenVPNAuth, fields: fields, id: *p.OTP, entry: e,
		identity: identity{sha256.Sum256(raw), sha256.Sum256(e.key), e.algorithm, e.kind, e.digits, e.period},
	}, nil
}

// Driver errors, including conversion failures, may quote stored values.
func storeError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errStore
}
