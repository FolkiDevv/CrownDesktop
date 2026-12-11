package logs

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

// The pending-state scenarios of LogBundleTest.kt (FolkiDevv/Crown) and the answers of `/v1/logs`. The scenarios of
// the button (theButtonSeesItsOwnAnswer, anAttemptThatStoppedEarlyAnswersTheButton) are on the level of functions:
// the button itself is the GUI's.

func at(msec int64) time.Time { return time.UnixMilli(msec) }

// bundleOf is a real bundle with id made at nothing in particular.
func bundleOf(t *testing.T, id string) []byte {
	t.Helper()
	m := testMeta(ReasonButton, "")
	m.ID = id
	bundle, err := Build(m, []byte("log of "+id+"\n"), nil, nil, same)
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

const (
	idA = "aaaaaaaa-0000-4000-8000-000000000000"
	idB = "bbbbbbbb-0000-4000-8000-000000000000"
	idC = "cccccccc-0000-4000-8000-000000000000"
	idD = "dddddddd-0000-4000-8000-000000000000"
)

func put(t *testing.T, s *State, id string, msec int64) *Pending {
	t.Helper()
	replaced, err := s.Put(bundleOf(t, id), at(msec))
	if err != nil {
		t.Fatal(err)
	}
	return replaced
}

func TestOneBundleWaitsAndANewOneReplacesIt(t *testing.T) {
	var s State
	if put(t, &s, idA, 1000) != nil {
		t.Fatal("replaced something")
	}
	if s.Pending().ID != idA {
		t.Fatal(s.Pending().ID)
	}
	if replaced := put(t, &s, idB, 1000); replaced == nil || replaced.ID != idA {
		t.Fatal(replaced)
	}
	if p := s.Pending(); p.ID != idB || len(p.Identities) != 2 || p.Identities[1] != pairs[1] {
		t.Fatal(p)
	}
	// The answer to the replaced one changes nothing: the newer one stays.
	if s.Done(idA, at(2000), "K7F2", 0) {
		t.Fatal("the replaced bundle left")
	}
	if s.Pending().ID != idB {
		t.Fatal(s.Pending().ID)
	}
}

func TestAPutBundleIsAZipWithMeta(t *testing.T) {
	var s State
	if _, err := s.Put([]byte("not a zip"), at(1)); !errors.Is(err, ErrMeta) {
		t.Fatal(err)
	}
	if _, err := s.Put(make([]byte, MaxBytes+1), at(1)); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	// A zip with a valid meta.json but another file: not the bundle's shape.
	var other bytes.Buffer
	w := zip.NewWriter(&other)
	for _, name := range []string{MetaName, "payload.bin"} {
		fw, _ := w.Create(name)
		if name == MetaName {
			fw.Write(entryMap(t, bundleOf(t, idA))[MetaName])
		}
	}
	w.Close()
	if _, err := s.Put(other.Bytes(), at(1)); !errors.Is(err, ErrMeta) {
		t.Fatal(err)
	}
	if s.Pending() != nil {
		t.Fatal("stored")
	}
}

func TestTheButtonSeesItsOwnAnswer(t *testing.T) {
	var s State
	put(t, &s, idA, 1000)
	if o := s.Outcome(idA, at(500)); o.Kind != Waiting {
		t.Fatal(o)
	}
	// Tried before this press (an earlier attempt): still waiting for the new one.
	s.Tried(idA, at(400))
	if o := s.Outcome(idA, at(500)); o.Kind != Waiting {
		t.Fatal(o)
	}
	// Tried after the press and kept (507, no answer): "when online".
	s.Tried(idA, at(600))
	if o := s.Outcome(idA, at(500)); o.Kind != Later {
		t.Fatal(o)
	}
	if !s.Done(idA, at(700), "K7F2", 0) {
		t.Fatal("did not leave")
	}
	if o := s.Outcome(idA, at(500)); o != (Outcome{Kind: Sent, LogID: "K7F2"}) {
		t.Fatal(o)
	}
	if s.Pending() != nil || s.Last().LogID != "K7F2" {
		t.Fatal("not stored")
	}

	put(t, &s, idB, 1000)
	if !s.Done(idB, at(800), "", 429) {
		t.Fatal("did not leave")
	}
	if o := s.Outcome(idB, at(750)); o != (Outcome{Kind: Refused, Code: 429}) {
		t.Fatal(o)
	}
	// Replaced by another bundle before an answer: "when online" (the newer one goes instead).
	put(t, &s, idC, 1000)
	put(t, &s, idD, 1000)
	if o := s.Outcome(idC, at(750)); o.Kind != Later {
		t.Fatal(o)
	}
	// Replaced while its upload was under way, then accepted: its button still gets the number; the newer one stays.
	if s.Done(idC, at(900), "K8A1", 0) {
		t.Fatal("the replaced bundle left")
	}
	if o := s.Outcome(idC, at(750)); o != (Outcome{Kind: Sent, LogID: "K8A1"}) {
		t.Fatal(o)
	}
	if s.Pending().ID != idD {
		t.Fatal(s.Pending().ID)
	}
}

func TestAnAttemptThatStoppedEarlyAnswersTheButton(t *testing.T) {
	var s State
	// Stored at 1000, pressed at 900: an attempt from 1500 to 2000 that never reached the bundle (sync 503).
	put(t, &s, idA, 1000)
	s.AttemptEnded(at(1500), at(2000))
	if o := s.Outcome(idA, at(900)); o.Kind != Later {
		t.Fatal(o)
	}
	// A bundle stored while an attempt ran is not that attempt's: its button keeps waiting.
	put(t, &s, idB, 3000)
	s.AttemptEnded(at(2500), at(3500))
	if o := s.Outcome(idB, at(2900)); o.Kind != Waiting {
		t.Fatal(o)
	}
}

func TestABundleWaitsSevenDaysAtMost(t *testing.T) {
	const made = 10_000_000_000
	age := MaxAge.Milliseconds()
	p := &Pending{T: made}
	if p.Expired(at(made + age)) {
		t.Fatal("expired at 7 days")
	}
	if !p.Expired(at(made + age + 1)) {
		t.Fatal("not expired after 7 days")
	}
	// A clock that went back by more than that.
	if !p.Expired(at(made - age - 1)) {
		t.Fatal("not expired with the clock back")
	}
	// Expired: it leaves without an answer, nothing for the screens.
	var s State
	put(t, &s, idA, made)
	posted := false
	step := s.Send(context.Background(), func(context.Context, map[string]string, []byte) (int, []byte, error) {
		posted = true
		return 200, nil, nil
	}, func() time.Time { return at(made + age + 1) })
	if posted || step.Waiting || s.Pending() != nil || s.Last() != nil {
		t.Fatalf("%+v", step)
	}
}

func TestTheFarewellEndClearsTheBundle(t *testing.T) {
	var s State
	put(t, &s, idA, 1000)
	if p := s.Clear(); p == nil || p.ID != idA {
		t.Fatal(p)
	}
	if s.Pending() != nil || s.Last() != nil {
		t.Fatal("not cleared")
	}
}

// ---------------------------------------------------------------------------------------------- answers of /v1/logs

type call struct {
	headers map[string]string
	body    []byte
}

// poster answers each post with the next of answers and records the calls.
func poster(calls *[]call, answers ...func() (int, []byte, error)) PostFunc {
	return func(_ context.Context, headers map[string]string, body []byte) (int, []byte, error) {
		*calls = append(*calls, call{headers, body})
		next := answers[0]
		answers = answers[1:]
		return next()
	}
}

func answer(code int, body string) func() (int, []byte, error) {
	return func() (int, []byte, error) { return code, []byte(body), nil }
}

func TestTheAnswersOfLogs(t *testing.T) {
	now := func() time.Time { return at(5000) }
	for _, c := range []struct {
		name    string
		answer  func() (int, []byte, error)
		stays   bool
		outcome Outcome
	}{
		{"200", answer(200, `{"log_id":"K7F2"}`), false, Outcome{Kind: Sent, LogID: "K7F2"}},
		{"200 with an odd number", answer(200, `{"log_id":"K7 F2\u0007"}`), false, Outcome{Kind: Sent, LogID: "K7F2"}},
		{"200 without a body", answer(200, ``), true, Outcome{Kind: Later}},
		{"200 with an empty number", answer(200, `{"log_id":""}`), true, Outcome{Kind: Later}},
		{"400", answer(400, `{"error":"bad_meta"}`), false, Outcome{Kind: Refused, Code: 400}},
		{"403", answer(403, `{"error":"unverified"}`), false, Outcome{Kind: Refused, Code: 403}},
		{"413", answer(413, ``), false, Outcome{Kind: Refused, Code: 413}},
		{"429", answer(429, `{"error":"limit"}`), false, Outcome{Kind: Refused, Code: 429}},
		{"507", answer(507, `{"error":"quota"}`), true, Outcome{Kind: Later}},
		{"500", answer(500, ``), true, Outcome{Kind: Later}},
		{"no answer", func() (int, []byte, error) { return 0, nil, errors.New("timeout") }, true, Outcome{Kind: Later}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var s State
			bundle := bundleOf(t, idA)
			if _, err := s.Put(bundle, at(1000)); err != nil {
				t.Fatal(err)
			}
			var calls []call
			step := s.Send(context.Background(), poster(&calls, c.answer), now)
			if len(calls) != 1 || !bytes.Equal(calls[0].body, bundle) {
				t.Fatal("not posted as is")
			}
			if (s.Pending() != nil) != c.stays || step.Waiting != c.stays {
				t.Fatalf("stays %v, waiting %v: %s", s.Pending() != nil, step.Waiting, step.Note)
			}
			if o := s.Outcome(idA, at(900)); o != c.outcome {
				t.Fatalf("%+v", o)
			}
		})
	}
}

func TestAKeptBundleGoesAgainWithTheSameID(t *testing.T) {
	var s State
	put(t, &s, idA, 1000)
	var calls []call
	post := poster(&calls, answer(507, `{"error":"quota"}`), answer(200, `{"log_id":"K7F2"}`))
	now := func() time.Time { return at(2000) }
	if step := s.Send(context.Background(), post, now); !step.Waiting {
		t.Fatal(step)
	}
	s.Send(context.Background(), post, now)
	if len(calls) != 2 || calls[0].headers[HeaderLogID] != idA || calls[1].headers[HeaderLogID] != idA ||
		!bytes.Equal(calls[0].body, calls[1].body) {
		t.Fatal("not the same bundle")
	}
	if o := s.Outcome(idA, at(900)); o.LogID != "K7F2" {
		t.Fatal(o)
	}
	// The headers are those of meta.json.
	meta, _ := metaOf(calls[1].body)
	if calls[1].headers[HeaderIdentity] != identitiesJSON(meta.Identities) {
		t.Fatal(calls[1].headers)
	}
	// Nothing pending: no post.
	if step := s.Send(context.Background(), post, now); step.Waiting || len(calls) != 2 {
		t.Fatal(step)
	}
}

func TestABundleReplacedDuringItsUploadStays(t *testing.T) {
	var s State
	put(t, &s, idA, 1000)
	var calls []call
	post := poster(&calls, func() (int, []byte, error) {
		put(t, &s, idB, 1500) // pressed again while the first one was going
		return 200, []byte(`{"log_id":"K7F2"}`), nil
	})
	step := s.Send(context.Background(), post, func() time.Time { return at(2000) })
	if !step.Waiting || s.Pending().ID != idB {
		t.Fatal(step)
	}
	if o := s.Outcome(idA, at(900)); o.LogID != "K7F2" {
		t.Fatal(o)
	}
}

// ------------------------------------------------------------------------------------------------------- the section

func TestTheSectionSurvivesSaveAndLoad(t *testing.T) {
	var s State
	put(t, &s, idA, 1000)
	s.Done(idA, at(1500), "K7F2", 0)
	put(t, &s, idB, 2000)
	s.Tried(idB, at(2500))
	data, err := s.Save()
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err := restored.Load(data); err != nil {
		t.Fatal(err)
	}
	p, want := restored.Pending(), s.Pending()
	if p.ID != idB || p.T != 2000 || p.TriedT != 2500 || !bytes.Equal(p.Zip, want.Zip) || len(p.Identities) != 2 {
		t.Fatalf("%+v", p)
	}
	if *restored.Last() != *s.Last() {
		t.Fatal(restored.Last())
	}
	// Empty state too.
	var empty, back State
	data, _ = empty.Save()
	if err := back.Load(data); err != nil || back.Pending() != nil || back.Last() != nil {
		t.Fatal(err)
	}
}

func TestABrokenSectionIsRefused(t *testing.T) {
	var s State
	put(t, &s, idA, 1000)
	for name, data := range map[string]string{
		"not json":        `{`,
		"other version":   `{"v":2}`,
		"no version":      `{}`,
		"bad id":          `{"v":1,"pending":{"id":"x","zip":"UEs=","t":1}}`,
		"not a zip":       `{"v":1,"pending":{"id":"` + idB + `","zip":"aGVsbG8=","t":1}}`,
		"empty last":      `{"v":1,"last":{"t":1}}`,
		"injected number": `{"v":1,"last":{"id":"` + idA + `","t":1,"log_id":"Call +7 999 support"}}`,
		"other code":      `{"v":1,"last":{"id":"` + idA + `","t":1,"code":507}}`,
		"last of no id":   `{"v":1,"last":{"id":"x","t":1,"log_id":"K7F2"}}`,
	} {
		if err := s.Load([]byte(data)); !errors.Is(err, ErrState) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A zip whose meta.json speaks of another bundle.
	var other State
	put(t, &other, idB, 1000)
	data, _ := other.Save()
	if err := s.Load(bytes.Replace(data, []byte(idB), []byte(idC), 1)); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	// The state stays as it was.
	if s.Pending().ID != idA {
		t.Fatal(s.Pending())
	}
}
