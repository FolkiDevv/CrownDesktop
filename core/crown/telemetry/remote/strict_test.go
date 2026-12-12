package remote

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// The strict parts the vectors do not reach: the two base64 forms and the parse of the signed bytes.

func TestBase64FormsAreStrict(t *testing.T) {
	bytes := []byte{0xfb, 0xff, 0x01, 0x02}
	std := base64.StdEncoding.EncodeToString(bytes)    // "+/8BAg=="
	url := base64.RawURLEncoding.EncodeToString(bytes) // "-_8BAg"
	if got, ok := decodeStandard(std); !ok || string(got) != string(bytes) {
		t.Fatalf("standard %q: %v %v", std, got, ok)
	}
	if got, ok := decodeURLNoPadding(url); !ok || string(got) != string(bytes) {
		t.Fatalf("url %q: %v %v", url, got, ok)
	}
	for _, bad := range []string{
		url,          // the other alphabet, no padding
		"+/8BAg",     // no padding
		"-_8BAg==",   // the other alphabet
		"+/8BAg=",    // short padding
		"+/8B Ag==",  // whitespace
		"+/8BAh==",   // low bits of the last character not zero
		"+/8BAg==\n", // a line break
		"====",       // only padding
		"A===",       // three pad characters
	} {
		if _, ok := decodeStandard(bad); ok {
			t.Errorf("standard accepted %q", bad)
		}
	}
	for _, bad := range []string{
		std,       // padded, standard alphabet
		"-_8BAg=", // padded
		"+/8BAg",  // the standard alphabet
		"-_8BAh",  // low bits not zero
		"-_8BA",   // length 1 mod 4
		"-_8B Ag", // whitespace
	} {
		if _, ok := decodeURLNoPadding(bad); ok {
			t.Errorf("url accepted %q", bad)
		}
	}
	if got, ok := decodeStandard(""); !ok || len(got) != 0 {
		t.Error("empty standard")
	}
}

func TestTheSignedBytesParseStrictly(t *testing.T) {
	good := `{"a":1,"b":[true,null,"x"],"c":{"d":1.5}}`
	o, ok := parseObject([]byte(good))
	if !ok || len(o.keys) != 3 || !o.has("b") {
		t.Fatalf("good: %v", ok)
	}
	if _, isNull := o.get("b").([]any)[1].(null); !isNull {
		t.Fatal("null lost")
	}
	if _, ok := parseObject([]byte(" \n" + good + " \n")); !ok {
		t.Fatal("whitespace around the object refused")
	}
	for _, bad := range []string{
		"",
		"[]",
		`"x"`,
		`{"a":1}{"b":2}`,           // something after the object
		`{"a":1} x`,                // something after the object
		`{"a":1,"a":2}`,            // duplicate key
		`{"a":{"b":1,"b":1}}`,      // duplicate key inside
		"{\"a\":\"\xff\"}",         // not UTF-8
		"{\"a\":\"\xed\xa0\x80\"}", // an encoded surrogate
		`{'a':1}`,                  // not JSON
		`{"a":1,}`,                 // trailing comma
		`{"a":01}`,                 // leading zero
		`{"a":[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[1]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]}`, // too deep
	} {
		if _, ok := parseObject([]byte(bad)); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestIntegersAreJSONIntegers(t *testing.T) {
	for text, want := range map[string]bool{
		"1": true, "0": true, "-5": true, "9223372036854775807": true,
		"1.0": false, "1e3": false, "-0": false, "9223372036854775808": false, "1E3": false,
	} {
		_, ok := integer(json.Number(text))
		if ok != want {
			t.Errorf("%s: %v", text, ok)
		}
	}
	if _, ok := integer("1"); ok {
		t.Error("a string is an integer")
	}
}

// A change with invalid UTF-8 in its signed bytes is invalid_value, not accepted with a replacement character.
func TestASignedChangeThatIsNotUTF8IsInvalid(t *testing.T) {
	s := newSigner(t)
	payload := s.payload(nil, json.RawMessage(`[{"action":"select_server","server":{"name":"Test Server A"}}]`))
	if v := Check(s.sign(payload), checkState(t, s.client)); !v.Accepted() {
		t.Fatalf("good payload: %s", v.Reason)
	}
	// author_tag takes any string: only the UTF-8 check refuses this one.
	broken := []byte(strings.Replace(string(payload), `"author_tag":"operator"`, "\"author_tag\":\"operator\xff\"", 1))
	if string(broken) == string(payload) {
		t.Fatal("author_tag not in the payload")
	}
	if v := Check(s.sign(broken), checkState(t, s.client)); v.Reason != ReasonInvalidValue {
		t.Fatalf("not UTF-8: %q", v.Reason)
	}
	// The same JSON with a duplicate key.
	dup := append([]byte(`{"n":1,`), payload[1:]...)
	if v := Check(s.sign(dup), checkState(t, s.client)); v.Reason != ReasonInvalidValue {
		t.Fatalf("duplicate n: %q", v.Reason)
	}
}

// Key mismatches the vectors do not cover: a key of the wrong size under the kid, and the first key of a kid wins.
func TestKeysOfTheWrongSizeNeverVerify(t *testing.T) {
	s := newSigner(t)
	signed := s.sign(s.payload(json.RawMessage(`{"mtu":1400}`), nil))
	public := []byte(s.private.Public().(ed25519.PublicKey))
	if VerifiedPayload(signed, []Key{{Kid: "t1", Public: public}}) == nil {
		t.Fatal("good key refused")
	}
	if VerifiedPayload(signed, []Key{{Kid: "t1", Public: public[:31]}}) != nil {
		t.Fatal("short key accepted")
	}
	if VerifiedPayload(signed, []Key{{Kid: "t1", Public: make([]byte, 32)}, {Kid: "t1", Public: public}}) != nil {
		t.Fatal("a second key of the same kid used")
	}
}

// A wrapper field past the bound is refused before anything is decoded.
func TestAHugeWrapperIsRefusedUndecoded(t *testing.T) {
	s := newSigner(t)
	huge := strings.Repeat("A", MaxWrapperField+4)
	v := Check(SignedChange{Kid: "t1", Payload: huge, Sig: "x"}, checkState(t, s.client))
	if v.Reason != ReasonBadSignature || v.ID != "" {
		t.Fatalf("huge payload: %+v", v)
	}
	if id, n := Peek(huge); id != "" || n != 0 {
		t.Fatal("huge payload peeked")
	}
	signed := s.sign(s.payload(json.RawMessage(`{"mtu":1400}`), nil))
	signed.Sig = strings.Repeat("A", MaxWrapperField+1)
	if v := Check(signed, checkState(t, s.client)); v.Reason != ReasonBadSignature {
		t.Fatalf("huge sig: %+v", v)
	}
}

// The kid of a rejection leaves the package with only the contract's characters.
func TestTheVerdictKidIsSanitized(t *testing.T) {
	v := Check(SignedChange{Kid: "t1\nfake log line", Payload: "e30=", Sig: "x"}, CheckState{})
	if v.Kid != "t1fakelogline" {
		t.Fatalf("kid %q", v.Kid)
	}
}

// Without last_n and the history the check cannot tell a replay: it says replay.
func TestACheckWithoutTheStoreIsAReplay(t *testing.T) {
	s := newSigner(t)
	signed := s.sign(s.payload(json.RawMessage(`{"mtu":1400}`), nil))
	state := checkState(t, s.client)
	state.LastN = nil
	if v := Check(signed, state); v.Reason != ReasonReplay {
		t.Fatalf("no LastN: %q", v.Reason)
	}
	state = checkState(t, s.client)
	state.Known = nil
	if v := Check(signed, state); v.Reason != ReasonReplay {
		t.Fatalf("no Known: %q", v.Reason)
	}
}
