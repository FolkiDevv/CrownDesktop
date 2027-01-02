package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

func TestProfileHealthBoundary(t *testing.T) {
	t.Setenv("CROWN_LIBRARY_CHECK_PATH", "")
	if freshOptions(false).check.url != "" {
		t.Fatal("unexpected public checks")
	}
	t.Setenv("CROWN_LIBRARY_CHECK_PATH", "1")
	public := freshOptions(false).check
	if public.url != profileCheckURL || public.idle != time.Minute {
		t.Fatal("opt in")
	}
	vm := freshOptions(true).check
	if vm.url != "http://127.0.0.1:18080/health" {
		t.Fatal("public network in fixture")
	}
	h := profileHealth{profileCheck: vm}
	r := h.request()
	if !r.GetTestCurrent() || r.GetUseDefaultOutbound() || r.GetUrl() != vm.url || r.GetConfig() != "" || len(r.OutboundTags) != 1 || r.OutboundTags[0] != "proxy" || r.GetTestTimeoutMs() >= int32(timeout.Milliseconds()) {
		t.Fatal("wrong outbound or timeout")
	}
}

func TestProfileHealthEvidence(t *testing.T) {
	now := time.Now()
	var off profileHealth
	if off.observed(now, false) || off.observed(now.Add(time.Hour), false) {
		t.Fatal("disabled probe")
	}
	h := profileHealth{profileCheck: freshOptions(true).check}
	if h.observed(now, false) || h.observed(now.Add(h.idle), true) || h.observed(now.Add(2*h.idle-1), false) {
		t.Fatal("probe amid downstream activity")
	}
	now = now.Add(2 * h.idle)
	proxy := proto.String("proxy")
	ok := &gen.URLTestResp{OutboundTag: proxy, LatencyMs: proto.Int32(0)}
	for _, bad := range [][]*gen.URLTestResp{
		nil, {nil}, {ok, ok}, {{OutboundTag: proxy}}, {{OutboundTag: proto.String("direct"), LatencyMs: proto.Int32(0)}},
		{{OutboundTag: proxy, LatencyMs: proto.Int32(-1)}}, {{OutboundTag: proxy, LatencyMs: proto.Int32(2), Error: proto.String("https://private.invalid/?key=secret")}},
		{{OutboundTag: proxy, LatencyMs: proto.Int32(2), Inconclusive: proto.Bool(true)}},
	} {
		if !h.observed(now, false) {
			t.Fatal("missed retry")
		}
		h.result(now, &gen.TestResp{Results: bad})
		if h.misses != 1 || h.observed(now.Add(h.retry-1), false) {
			t.Fatal("first miss or pacing")
		}
		now = now.Add(h.retry)
		h.result(now, &gen.TestResp{Results: []*gen.URLTestResp{ok}})
		if h.misses != 0 || h.observed(now.Add(h.idle-1), false) {
			t.Fatal("transient failure persisted")
		}
		now = now.Add(h.idle)
	}
	for i := 1; i <= 5; i++ {
		h.result(now, nil)
		if h.misses != min(i, 3) {
			t.Fatal("failure threshold")
		}
		now = now.Add(h.retry)
	}
	if h.observed(now, true) || h.misses != 0 {
		t.Fatal("incoming traffic ignored")
	}
	w := profileWindow{}
	w.state.Phase = "connected"
	w.progress(profileSample{unconfirmed: true, seconds: 30})
	if w.state.Error != "path_unconfirmed" || w.state.Phase != "connected" || w.state.Seconds != 30 {
		t.Fatal("warning dropped connection")
	}
	w.progress(profileSample{rx: 18, seconds: 31})
	if w.state.Error != "" || w.state.Rx != 18 {
		t.Fatal("stale warning")
	}
	if profileRate(map[string]int64{"one": 42, "other": 2, "ignored": -33}, 2*time.Second) != 22 {
		t.Fatal("rates")
	}
}

func TestProfileHealthPublishBeforeSelectorReply(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	server.SetDeadline(time.Now().Add(4 * time.Second))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	session := proxySession{control: &control{conn: client}, done: make(chan error)}
	updates := make(chan profileSample, 1)
	result := make(chan error, 1)
	go func() {
		result <- session.streamSelection(ctx, profileCheck{}, updates, map[string]string{"member-1": "DE"})
	}()
	var request [4096]byte
	const method = "QueryAutoSelectors"
	if n, err := server.Read(request[:]); err != nil || n < 10+len(method) || string(request[6:6+len(method)]) != method {
		t.Fatal("expected first member query")
	}
	select {
	case s := <-updates:
		if s.member != "" || s.unconfirmed {
			t.Fatal("unobserved member or health")
		}
	default:
		t.Fatal("status query delayed verified state")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked on selector reply")
	}
}

func TestProfileHealthCancelInFlight(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	server.SetDeadline(time.Now().Add(4 * time.Second))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	session := proxySession{control: &control{conn: client}, done: make(chan error)}
	updates := make(chan profileSample, 1)
	result := make(chan error, 1)
	go func() {
		result <- session.streamProfile(ctx, profileCheck{"http://127.0.0.1:18080/health", time.Millisecond, time.Second}, updates)
	}()
	for _, method := range []string{"QueryStats", "Test"} {
		var buf [4096]byte
		n, err := server.Read(buf[:])
		if err != nil || n < 10+len(method) || string(buf[6:6+len(method)]) != method {
			t.Fatalf("expected %s", method)
		}
		if method == "Test" {
			break
		}
		frame := binary.LittleEndian.AppendUint32(nil, binary.LittleEndian.Uint32(buf[:4]))
		if _, err = server.Write(append(frame, 0, 0, 0, 0, 0)); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation waited for a core reply")
	}
	if _, err := server.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("reused channel")
	}
}

func TestProfileDeliveryLimits(t *testing.T) {
	var buf strings.Builder
	d := sendProfileFrames(&buf, []string{"a", "b"})
	if err := <-d.done; err != nil || buf.String() != "a\nb\n" || d.limit("windows") != 10*time.Second || d.limit("linux") != timeout {
		t.Fatal("bounded catalog")
	}
	d = sendProfileFrames(&buf, []string{"one"})
	if err := <-d.done; err != nil || d.limit("windows") != timeout {
		t.Fatal("unbounded control")
	}
	for _, msg := range []string{"", strings.Repeat("x", jsonLimit)} {
		if err := <-sendProfileFrames(&buf, []string{msg}).done; !errors.Is(err, errProfileList) {
			t.Fatal("invalid frame")
		}
	}
}
