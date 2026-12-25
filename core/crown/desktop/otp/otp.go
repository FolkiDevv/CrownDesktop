// Package otp answers sign-in prompts for existing local OpenVPN bindings.
// It exposes neither an OTP manager nor a general-purpose code generator.
package otp

import (
	"crypto/fips140"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"math"
	"time"
)

// Stored enum values and limits are from include/global/OTP.hpp.
const (
	totp = 0
	hotp = 1
)

type entry struct {
	algorithm, kind, digits, period int
	counter                         int64
	key                             []byte
}

func (entry) String() string     { return "otp.entry{[redacted]}" }
func (e entry) GoString() string { return e.String() }

// Qt's Base32Decode skips separators and drops any leftover partial byte,
// including for noncanonical lengths that encoding/base32 would reject.
func decodeKey(s string) []byte {
	var key []byte
	var buffer, bits uint32
	for _, c := range s {
		var n uint32
		switch {
		case c == ' ' || c == '-' || c == '_' || c == '\t' || c == '\r' || c == '\n' || c == '=':
			continue
		case 'A' <= c && c <= 'Z':
			n = uint32(c - 'A')
		case 'a' <= c && c <= 'z':
			n = uint32(c - 'a')
		case '2' <= c && c <= '7':
			n = uint32(c-'2') + 26
		default:
			return nil
		}
		buffer = buffer<<5 | n
		bits += 5
		if bits >= 8 {
			bits -= 8
			key = append(key, byte(buffer>>bits))
		}
	}
	return key
}

func (e entry) digest() func() hash.Hash {
	switch e.algorithm {
	case 0:
		return sha1.New
	case 1:
		return sha256.New
	case 2:
		return sha512.New
	}
	return nil
}

func (e entry) validate() error {
	switch {
	case len(e.key) == 0:
		return errors.New("otp: invalid base32 key")
	case e.digest() == nil:
		return errors.New("otp: unknown algorithm")
	case fips140.Enforced() && (e.algorithm == 0 || len(e.key) < 14):
		return errors.New("otp: unsupported by the active cryptographic policy")
	case e.digits < 4 || e.digits > 10:
		return errors.New("otp: invalid digits")
	case e.kind != totp && e.kind != hotp:
		return errors.New("otp: unknown type")
	case e.kind == totp && (e.period < 1 || e.period > 3600):
		return errors.New("otp: invalid period")
	case e.kind == hotp && (e.counter < 0 || e.counter == math.MaxInt64):
		return errors.New("otp: invalid or exhausted counter")
	}
	return nil
}

// nextCode follows ResolveOtpCode: HOTP uses the incremented counter. The caller
// must commit that increment before handing the answer to the endpoint.
func (e entry) nextCode(now time.Time) string {
	var counter uint64
	if e.kind == hotp {
		counter = uint64(e.counter + 1)
	} else {
		counter = uint64(now.Unix() / int64(e.period))
	}
	var message [8]byte
	binary.BigEndian.PutUint64(message[:], counter)
	mac := hmac.New(e.digest(), e.key)
	mac.Write(message[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	value := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
	// Keep the low digits, including leading zeroes, even at Qt's 10-digit limit.
	return fmt.Sprintf("%010d", value)[10-e.digits:]
}
