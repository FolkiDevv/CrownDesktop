package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/repair"
	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

// The stream has one writer. With simultaneous card, repair and scheduled
// checks, cancel during the proxy-only TestCurrent after polling the watcher.
func TestProfileTrafficProbeCancellation(t *testing.T) {
	w := routeFixture(t, false)
	routeWrite(t, w, `"mode":"auto"`)
	check := profileCheck{url: profileCheckURL, idle: time.Millisecond, retry: time.Second}
	w.source.library.options.check = check
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx = w.trafficSession(w.repairSession(w.cardSession(ctx)))
	if w.cards.ping == nil || w.probes == nil || w.traffic == nil {
		t.Fatal("missing connection bindings")
	}
	w.cards.ping <- 9
	answer := make(chan repair.StepResult, 1)
	go func() { answer <- w.probes.check(ctx) }()
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	if err := peer.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
		t.Fatal(err)
	}
	s := proxySession{control: &control{conn: client}, done: make(chan error)}
	done := make(chan error, 1)
	updates := make(chan profileSample, 1)
	go func() { done <- s.streamProfile(ctx, check, updates) }()
	<-updates
	for _, method := range []string{"QueryStats", "CrownQueryAutoState", "CrownQueryRoutingState", "Test"} {
		var frame [4096]byte
		n, err := peer.Read(frame[:])
		if err != nil || n < 10+len(method) || string(frame[6:6+len(method)]) != method {
			t.Fatal("unexpected RPC, expected", method, err)
		}
		var body []byte
		if method == "CrownQueryAutoState" {
			body, err = proto.Marshal(&api.AutoState{Session: true, WantedMode: overlay.ModeDefault, Checking: true})
			if err != nil {
				t.Fatal(err)
			}
		}
		if method == "Test" {
			var req gen.TestReq
			h := profileHealth{profileCheck: check}
			if proto.Unmarshal(frame[10+len(method):n], &req) != nil || !proto.Equal(h.request(), &req) {
				t.Fatal("probe changed")
			}
			break
		}
		reply := binary.LittleEndian.AppendUint32(append(frame[:4:4], 0), uint32(len(body)))
		if _, err = peer.Write(append(reply, body...)); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("live RPC blocked disconnect")
	}
	if result := <-answer; result.Skip != repair.SkipStopped {
		t.Fatal("late repair reply", result.Skip)
	}
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("retained stale transport", err)
	}
}
