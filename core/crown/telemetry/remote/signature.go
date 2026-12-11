package remote

import (
	"crypto/ed25519"
	"strings"
)

// SignedChange is a change as /v1/sync sends it (SignedChange of the contract's openapi.yaml): kid is not signed,
// payload is the standard base64 of the payload bytes, sig the base64url of the 64-byte signature.
type SignedChange struct {
	Kid     string `json:"kid"`
	Payload string `json:"payload"`
	Sig     string `json:"sig"`
}

// Key is a public key of the build (CROWN_TELEMETRY_KEYS: kid:<32 bytes>).
type Key struct {
	Kid    string
	Public []byte
}

const (
	// SignatureBytes is the size of an Ed25519 signature.
	SignatureBytes = ed25519.SignatureSize
	// KeyBytes is the size of an Ed25519 public key.
	KeyBytes = ed25519.PublicKeySize

	signedPrefix = "crown-remote-change/v1\n"

	// MaxWrapperField bounds payload and sig before anything is decoded: a change within the value rules is far below
	// it (500 packages of 256 characters are 128 KiB of JSON, 171 KiB in base64).
	MaxWrapperField = 256 << 10
)

// VerifiedPayload gives the payload bytes of change when its kid is a key of keys, its payload is standard base64
// with padding, its sig base64url without padding of exactly 64 bytes and the signature verifies; nil otherwise
// (bad_signature: nothing may be parsed, applied or stored).
func VerifiedPayload(change SignedChange, keys []Key) []byte {
	var key *Key
	for i := range keys {
		if keys[i].Kid == change.Kid {
			key = &keys[i]
			break
		}
	}
	if key == nil || len(key.Public) != KeyBytes || len(change.Payload) > MaxWrapperField || len(change.Sig) > MaxWrapperField {
		return nil
	}
	payload, ok := decodeStandard(change.Payload)
	if !ok {
		return nil
	}
	sig, ok := decodeURLNoPadding(change.Sig)
	if !ok || len(sig) != SignatureBytes {
		return nil
	}
	if !Verify(key.Public, payload, sig) {
		return nil
	}
	return payload
}

// Verify is the strict Ed25519 (RFC 8032, pure) check of sig over the prefix and payload. crypto/ed25519 refuses a
// non-canonical S (S ≥ L) and a non-canonical R (it compares the encoding of the computed R with the bytes of the
// signature), as BouncyCastle does on the phone; the contract vectors hold both cases.
func Verify(publicKey, payload, sig []byte) bool {
	if len(publicKey) != KeyBytes || len(sig) != SignatureBytes {
		return false
	}
	message := make([]byte, 0, len(signedPrefix)+len(payload))
	message = append(message, signedPrefix...)
	message = append(message, payload...)
	return ed25519.Verify(publicKey, message, sig)
}

// The two base64 forms of the wrapper, each strict (README "Signed form": a decoder that also accepts the other form
// must not be used): no other alphabet, no whitespace, padding only where the form has it, and the unused low bits of
// the last character zero (the one canonical text of the bytes).
const (
	alphabetStandard = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	alphabetURL      = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
)

// decodeStandard is RFC 4648 §4 with = padding (the length a multiple of 4).
func decodeStandard(text string) ([]byte, bool) {
	if len(text)%4 != 0 {
		return nil, false
	}
	pad := 0
	switch {
	case strings.HasSuffix(text, "=="):
		pad = 2
	case strings.HasSuffix(text, "="):
		pad = 1
	}
	return decodeBase64(text[:len(text)-pad], alphabetStandard, pad)
}

// decodeURLNoPadding is RFC 4648 §5 without padding.
func decodeURLNoPadding(text string) ([]byte, bool) {
	if len(text)%4 == 1 {
		return nil, false
	}
	return decodeBase64(text, alphabetURL, (4-len(text)%4)%4)
}

func decodeBase64(body, alphabet string, expectedPad int) ([]byte, bool) {
	// The characters left after the full quads: 0, 2 (1 byte, 2 pad) or 3 (2 bytes, 1 pad).
	rest := len(body) % 4
	if rest == 1 {
		return nil, false
	}
	if rest != 0 && 4-rest != expectedPad {
		return nil, false
	}
	if rest == 0 && expectedPad != 0 {
		return nil, false
	}
	size := len(body) / 4 * 3
	if rest != 0 {
		size += rest - 1
	}
	out := make([]byte, 0, size)
	buffer, bits := 0, 0
	for i := 0; i < len(body); i++ {
		value := strings.IndexByte(alphabet, body[i])
		if value < 0 {
			return nil, false
		}
		buffer = buffer<<6 | value
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(buffer>>bits))
			buffer &= 1<<bits - 1
		}
	}
	// The low bits of the last character carry no data: canonical text has them zero.
	if buffer != 0 {
		return nil, false
	}
	return out, true
}
