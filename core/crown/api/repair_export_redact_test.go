package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A value is found in a raw text in its JSON-escaped forms too (a log line holding JSON).
func TestRedactorFindsEscapedForms(t *testing.T) {
	r := newReportRedactor(nil, []string{"https://sub.example.org/s?token=T0KEN&x=1"}, []string{`pa"ss\word`})
	text := `{"url":"https:\/\/sub.example.org\/s?token=T0KEN&x=1","pw":"pa\"ss\\word"} plain https://SUB.example.org/s?token=T0KEN&x=1`
	got := r.RedactText(text)
	for _, leaked := range []string{"t0ken", "ss\\", `ss\\`} {
		if strings.Contains(strings.ToLower(got), leaked) {
			t.Errorf("keeps %q: %s", leaked, got)
		}
	}
	if want := `{"url":"<subscription-1>","pw":"<redacted>"} plain <subscription-1>`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// The longest value wins at a position; text without values comes back as it is.
func TestRedactorLongestMatch(t *testing.T) {
	r := newReportRedactor([]string{"node.example.com:443", "1.2.3.4"}, []string{"https://node.example.com/sub"}, nil)
	got := r.RedactText("dial node.example.com:443 via 1.2.3.4, sub https://node.example.com/sub, host node.example.com")
	want := "dial <server-1> via <server-2>, sub <subscription-1>, host <subscription-1-host>"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if text := "nothing here"; r.RedactText(text) != text {
		t.Error("changed a text without values")
	}
}

// Past its time budget the cleaning stops, and the archive is refused.
func TestRedactorTimesOut(t *testing.T) {
	r := newReportRedactor([]string{"example.net"}, nil, nil)
	r.deadline = time.Now().Add(-time.Second)
	if got := r.RedactText("host example.net"); got != "" || !errors.Is(r.Err(), errRedactionTimeout) {
		t.Errorf("got %q, err %v", got, r.Err())
	}
	if got := r.RedactText("more"); got != "" {
		t.Errorf("cleaned after the timeout: %q", got)
	}
}

// A request at the limits, made to walk deep at every position, stays within the budget and a sane heap.
func TestRedactorAtTheLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	const long = 2048
	values := make([]string, 0, maxRedactionBytes/(2*long+2)) // each counts twice: value and quoted escaped form
	for i := 0; len(values) < cap(values); i++ {
		values = append(values, strings.Repeat("a", long-8)+fmt.Sprintf("%08d", i))
	}
	request := &RepairExportRequest{Secrets: values}
	if err := checkRedactionLists(request); err != nil {
		t.Fatal(err)
	}
	r := newReportRedactor(nil, nil, values)
	if len(r.nodes) > 4*maxRedactionBytes {
		t.Errorf("%d trie nodes", len(r.nodes))
	}
	r.deadline = time.Now().Add(3 * time.Second)
	started := time.Now()
	r.RedactText(strings.Repeat("a", 10<<20))
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Errorf("took %v past a 3 s budget", elapsed)
	}
	if !errors.Is(r.Err(), errRedactionTimeout) {
		t.Log("finished within the budget")
	}
	request.Secrets = append(request.Secrets, strings.Repeat("b", long*2))
	if checkRedactionLists(request) == nil {
		t.Error("a request over the byte limit is taken")
	}
}

// A realistic big profile set cleans a 5 MB log well within the budget.
func TestRedactorRealisticSpeed(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	var servers, secrets []string
	for i := 0; i < 1000; i++ {
		servers = append(servers, fmt.Sprintf("node-%d.provider-example.net", i))
		secrets = append(secrets, fmt.Sprintf("%08x-1111-2222-3333-%012x", i, i*7919))
	}
	r := newReportRedactor(servers, []string{"https://sub.provider-example.net/api/v1/sub?token=abcdef0123456789"}, secrets)
	line := "2026-12-11 04:05:06 INFO [123 45ms] outbound/vless[proxy-node]: outbound connection to www.example.com:443\n"
	log := strings.Repeat(line, (5<<20)/len(line))
	started := time.Now()
	r.RedactText(log)
	if elapsed := time.Since(started); elapsed > 10*time.Second || r.Err() != nil {
		t.Errorf("took %v, err %v", elapsed, r.Err())
	}
	t.Logf("5 MB with %d values: %v", len(servers)+len(secrets)+2, time.Since(started))
}

func TestHostOf(t *testing.T) {
	for link, want := range map[string]string{
		"https://sub.example.org/s?t=1":      "sub.example.org",
		"sub.example.org/s/TOKEN":            "sub.example.org",
		"sub.example.org/s?r=https://x.test": "sub.example.org",
		"sub.example.org:8080/s":             "sub.example.org",
		"":                                   "",
	} {
		if got := hostOf(link); got != want {
			t.Errorf("hostOf(%q) = %q, want %q", link, got, want)
		}
	}
}

// A link url.Parse refuses gives its host by hand, never the scheme.
func TestHostOfBrokenLink(t *testing.T) {
	for _, link := range []string{"https://sub.example.org:443x/s", "https://us er@sub.example.org/x", "https://sub.example.org/%zz"} {
		if got := hostOf(link); got != "sub.example.org" {
			t.Errorf("hostOf(%q) = %q", link, got)
		}
	}
}
