package otp

import (
	"math"
	"testing"
	"time"
)

func TestRFCVectors(t *testing.T) {
	// RFC 6238 Appendix B, including a timestamp beyond 32 bits.
	for _, tc := range []struct {
		algorithm         int
		key, first, later string
	}{
		{0, "12345678901234567890", "94287082", "65353130"},
		{1, "12345678901234567890123456789012", "46119246", "77737706"},
		{2, "1234567890123456789012345678901234567890123456789012345678901234", "90693936", "47863826"},
	} {
		e := entry{algorithm: tc.algorithm, digits: 8, period: 30, key: []byte(tc.key)}
		if e.validate() != nil || e.nextCode(time.Unix(59, 0)) != tc.first || e.nextCode(time.Unix(20000000000, 0)) != tc.later {
			t.Fatalf("RFC 6238 algorithm %d", tc.algorithm)
		}
	}
	// RFC 4226 Appendix D. Qt increments before use, starting at vector 1.
	e := entry{key: decodeKey("gezd-gnbv_gy3t qojq\tGEZD\r\nGNBVGY3TQOJQ="), kind: hotp, digits: 6}
	for i, want := range []string{"287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"} {
		e.counter = int64(i)
		if e.validate() != nil || e.nextCode(time.Time{}) != want {
			t.Fatalf("RFC 4226 counter %d", i+1)
		}
	}
	e.counter, e.digits = 0, 10
	if e.nextCode(time.Time{}) != "1094287082" {
		t.Fatal("incorrect 10-digit result")
	}
	e.digits = 4
	if e.nextCode(time.Time{}) != "7082" {
		t.Fatal("incorrect 4-digit result")
	}
	e.kind, e.digits, e.period = totp, 8, 30
	if e.nextCode(time.Unix(1111111109, 0)) != "07081804" {
		t.Fatal("lost leading zero")
	}
}

func TestEntryValidation(t *testing.T) {
	e := entry{key: decodeKey("MZX"), digits: 4, period: 1}
	if string(e.key) != "f" || e.validate() != nil {
		t.Fatal("Qt partial byte handling")
	}
	e.digits, e.period = 10, 3600
	if e.validate() != nil {
		t.Fatal("upper limits refused")
	}
	for _, mutate := range []func(*entry){
		func(e *entry) { e.key = decodeKey("A") },
		func(e *entry) { e.key = decodeKey("MZX!") },
		func(e *entry) { e.algorithm = 3 },
		func(e *entry) { e.kind = -1 },
		func(e *entry) { e.digits = 3 },
		func(e *entry) { e.digits = 11 },
		func(e *entry) { e.period = 0 },
		func(e *entry) { e.period = 3601 },
		func(e *entry) { e.kind, e.counter = hotp, -1 },
		func(e *entry) { e.kind, e.counter = hotp, math.MaxInt64 },
	} {
		bad := e
		mutate(&bad)
		if bad.validate() == nil {
			t.Fatal("accepted unusable entry")
		}
	}
}
