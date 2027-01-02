package otp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	_ "modernc.org/sqlite"
)

const saved = `{"type":"openvpn","server":"192.0.2.1","username":"u{otp}","password":"private{otp}{otp}","otp_profile_id":0}`

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal("synthetic database setup failed", err)
	}
}

func fixture(t *testing.T, kind int) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	exec(t, db, `CREATE TABLE profiles(id INTEGER PRIMARY KEY, type TEXT, outbound_json TEXT);
		CREATE TABLE otp_profiles(id INTEGER PRIMARY KEY, secret TEXT, algorithm INTEGER,
			type INTEGER, digits INTEGER, period INTEGER, counter INTEGER, updated_at INTEGER)`)
	exec(t, db, `INSERT INTO profiles VALUES(7,'openvpn',?)`, saved)
	exec(t, db, `INSERT INTO otp_profiles VALUES(0,'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ',0,?,6,30,0,0)`, kind)
	return db
}

func counter(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT counter FROM otp_profiles WHERE id=0").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func prepare(t *testing.T, db *sql.DB) *Session {
	t.Helper()
	s, fields, err := PrepareOpenVPN(t.Context(), db, 7, "proxy")
	if err != nil || !fields.QueryCredentials || !fields.AuthNoCache || fields.Username != "" || fields.Password != "" {
		t.Fatalf("unexpected preparation: %v", err)
	}
	return s
}

type endpoint struct {
	adapter.OpenVPNEndpoint
	tag      string
	status   adapter.OpenVPNStatus
	answers  []adapter.OpenVPNChallengeResponse
	onAnswer func() error
}

func prompt() *endpoint {
	return &endpoint{tag: "proxy", status: adapter.OpenVPNStatus{State: adapter.OpenVPNStateAuthPending,
		Challenge: &adapter.OpenVPNChallenge{ID: "first", Kind: "credentials"}}}
}
func (e *endpoint) Tag() string                          { return e.tag }
func (e *endpoint) OpenVPNStatus() adapter.OpenVPNStatus { return e.status }
func (e *endpoint) CompleteChallenge(id string, a adapter.OpenVPNChallengeResponse) error {
	if id != e.status.Challenge.ID {
		return errors.New("wrong prompt")
	}
	e.answers = append(e.answers, a)
	if e.onAnswer != nil {
		return e.onAnswer()
	}
	return nil
}

func TestReadOnlyCheckAndBindingFailures(t *testing.T) {
	db := fixture(t, hotp)
	exec(t, db, "PRAGMA query_only=ON")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckOpenVPN(t.Context(), tx, 7); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	s := prepare(t, db)
	ep := prompt()
	if err := s.Respond(t.Context(), ep, time.Unix(59, 0)); err == nil || len(ep.answers) != 0 || counter(t, db) != 0 {
		t.Fatal("sent a code before saving the counter")
	}
	exec(t, db, "PRAGMA query_only=OFF")
	for _, raw := range []string{
		`{"type":"openvpn"}`, `{"type":"openvpn","OTP_PROFILE_ID":0}`, `{"type":"openvpn","otp_profile_id":null}`,
		`{"type":"openvpn","otp_profile_id":-1}`, `{"type":"openvpn","otp_profile_id":1}`,
		`{"type":"openvpn","otp_profile_id":0,"otp_profile_id":0}`, `{"type":"openvpn","otp_profile_id":"private"}`,
		`{"type":"openvpn","otp_profile_id":0,"mode":"static_key"}`, `{"type":"openconnect","otp_profile_id":0}`,
		`{"type":"openvpn","otp_profile_id":0,"static_challenge":"prompt"}`,
		`{"type":"openvpn","otp_profile_id":0,"auth_retry":"private"}`, `{"type":"openvpn","otp_profile_id":2147483648}`,
	} {
		exec(t, db, "UPDATE profiles SET outbound_json=?", raw)
		if session, _, err := PrepareOpenVPN(t.Context(), db, 7, "proxy"); session != nil || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("bad or unredacted binding")
		}
	}
	exec(t, db, "UPDATE profiles SET outbound_json=?,type='openconnect'", saved)
	if _, _, err := PrepareOpenVPN(t.Context(), db, 7, "proxy"); !errors.Is(err, ErrUnbound) {
		t.Fatal("wrong protocol")
	}
	exec(t, db, "UPDATE profiles SET type='openvpn'")
	exec(t, db, "UPDATE otp_profiles SET digits='private'")
	if _, _, err := PrepareOpenVPN(t.Context(), db, 7, "proxy"); err != errStore {
		t.Fatal("unredacted driver error")
	}
}

func TestHOTPCommitAndReplay(t *testing.T) {
	db := fixture(t, hotp)
	s := prepare(t, db)
	ep := prompt()
	ep.onAnswer = func() error {
		if counter(t, db) != 1 {
			t.Error("wrong counter at submit")
		}
		return errors.New("private")
	}
	now := time.Unix(59, 0)
	if err := s.Respond(t.Context(), ep, now); err != ErrSubmit {
		t.Fatal("expected redacted submission error")
	}
	if err := s.Respond(t.Context(), ep, now); err != nil || len(ep.answers) != 1 {
		t.Fatal("duplicate response")
	}
	if ep.answers[0] != (adapter.OpenVPNChallengeResponse{Username: "u287082", Password: "private287082287082", Secret: "287082"}) {
		t.Fatal("incorrect credential answer")
	}
	ep.onAnswer = nil
	ep.status.Challenge = &adapter.OpenVPNChallenge{ID: "second", Kind: "secret"}
	if err := s.Respond(t.Context(), ep, now); err != nil || len(ep.answers) != 2 ||
		ep.answers[1] != (adapter.OpenVPNChallengeResponse{Secret: "359152"}) || counter(t, db) != 2 {
		t.Fatal("incorrect second step")
	}
	exec(t, db, "UPDATE otp_profiles SET counter=0")
	ep.status.Challenge.ID = "after rollback"
	if err := s.Respond(t.Context(), ep, now); err != ErrChanged || len(ep.answers) != 2 || counter(t, db) != 0 {
		t.Fatal("replayed a previously spent counter after rollback")
	}
}

func TestRejectStaleOrUnsupportedPrompt(t *testing.T) {
	db := fixture(t, hotp)
	s := prepare(t, db)
	now := time.Unix(59, 0)
	for _, change := range []func(*endpoint){
		func(e *endpoint) { e.tag = "other" },
		func(e *endpoint) { e.status.Challenge.Kind = "open-url" },
		func(e *endpoint) { e.status.Challenge.ID = "" },
		func(e *endpoint) { e.status.Challenge.Deadline = now },
	} {
		ep := prompt()
		change(ep)
		if err := s.Respond(t.Context(), ep, now); err != ErrManual || len(ep.answers) > 0 {
			t.Fatal("unexpected response")
		}
	}
	ep := prompt()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Respond(ctx, ep, now); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	exec(t, db, `UPDATE profiles SET outbound_json=?`, strings.Replace(saved, "192.0.2.1", "192.0.2.2", 1))
	if err := s.Respond(t.Context(), ep, now); err != ErrChanged {
		t.Fatal("used changed profile")
	}
	exec(t, db, `UPDATE profiles SET outbound_json=?`, saved)
	exec(t, db, `UPDATE otp_profiles SET secret='MZXW6'`)
	if err := s.Respond(t.Context(), ep, now); err != ErrChanged || len(ep.answers) > 0 || counter(t, db) != 0 {
		t.Fatal("used changed binding")
	}
}

func TestTOTPRejectionBudget(t *testing.T) {
	db := fixture(t, totp)
	s := prepare(t, db)
	ep := prompt()
	c := ep.status.Challenge
	respond := func(at int64) error { return s.Respond(t.Context(), ep, time.Unix(at, 0)) }
	if err := respond(59); err != nil || ep.answers[0].Secret != "287082" {
		t.Fatal("first answer")
	}
	c.PreviousError, c.ID = "rejected", "retry"
	if err := respond(59); err != ErrWait || len(ep.answers) != 1 {
		t.Fatal("replayed rejected TOTP")
	}
	for _, at := range []int64{60, 90, 120} {
		c.ID = fmt.Sprint(at)
		if err := respond(at); err != nil {
			t.Fatal(err)
		}
	}
	c.ID = "last"
	if err := respond(150); err != ErrManual || len(ep.answers) != 4 {
		t.Fatal("exceeded retry budget")
	}
	ep.status = adapter.OpenVPNStatus{State: adapter.OpenVPNStateConnected, TunnelInfo: &adapter.OpenVPNTunnelInfo{}}
	if err := respond(180); err != nil {
		t.Fatal(err)
	}
	ep.status = adapter.OpenVPNStatus{State: adapter.OpenVPNStateAuthPending, Challenge: c}
	if err := respond(181); err != nil || len(ep.answers) != 5 || counter(t, db) != 0 {
		t.Fatal("retry after stable connection")
	}
}

func TestConcurrentPromptsShareCounter(t *testing.T) {
	db := fixture(t, hotp)
	a, b := prepare(t, db), prepare(t, db)
	left, right := prompt(), prompt()
	var wg sync.WaitGroup
	for i := range 10 {
		s, ep := a, left
		if i%2 != 0 {
			s, ep = b, right
		}
		wg.Go(func() {
			if err := s.Respond(t.Context(), ep, time.Unix(59, 0)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(left.answers) != 1 || len(right.answers) != 1 || left.answers[0].Secret == right.answers[0].Secret || counter(t, db) != 2 {
		t.Fatal("a prompt or step was spent twice")
	}
}

func TestOpenVPNStoredTypes(t *testing.T) {
	for _, typ := range []string{"openvpn", "openvpn-client", "openconnect"} {
		for _, storage := range []string{"TEXT", "BLOB"} {
			t.Run(typ+"/"+storage, func(t *testing.T) {
				db := fixture(t, hotp)
				exec(t, db, "UPDATE profiles SET type=CAST(? AS "+storage+")", typ)
				tx, err := db.Begin()
				if err != nil {
					t.Fatal(err)
				}
				err = CheckOpenVPN(t.Context(), tx, 7)
				if rollback := tx.Rollback(); rollback != nil {
					t.Fatal(rollback)
				}
				if typ == "openconnect" {
					if !errors.Is(err, ErrUnbound) {
						t.Fatal("OpenConnect is not an OpenVPN binding")
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					prepare(t, db)
				}
				if counter(t, db) != 0 {
					t.Fatal("checking or preparing issued a code")
				}
			})
		}
	}
}
