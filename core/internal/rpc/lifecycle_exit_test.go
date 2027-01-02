package rpc

import (
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/gen"
)

func TestStopForExit(t *testing.T) {
	previous := coreExit
	coreExit = &exitState{done: make(chan struct{})}
	defer func() { coreExit = previous }()

	// Hold the lifecycle lock like a Start already in flight. No box or system services.
	var calls atomic.Int32
	stop := func() {
		calls.Add(1)
		_, _ = globalServer.Stop(t.Context(), &gen.EmptyReq{})
	}
	lifecycleMu.Lock()
	const callers = 8
	results := make(chan (<-chan struct{}), callers)
	for range callers {
		go func() { results <- coreExit.begin(stop) }()
	}
	deadline := time.After(time.Second)
	for range callers {
		select {
		case done := <-results:
			if done != coreExit.done || !coreExit.started.Load() {
				t.Error("exit did not immediately block Start and share its completion")
			}
		case <-deadline:
			lifecycleMu.Unlock()
			t.Fatal("exit blocked on lifecycleMu before marking shutdown")
		}
	}
	done := StopForExit()
	select {
	case <-done:
		t.Error("exit completed while Start still held lifecycleMu")
	default:
	}
	lifecycleMu.Unlock()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Stop did not complete after Start released lifecycleMu")
	}
	if coreExit.begin(stop) != done || calls.Load() != 1 {
		t.Fatal("repeated exit ran Stop again")
	}
	resp, err := globalServer.Start(t.Context(), &gen.LoadConfigReq{})
	if err != nil || resp == nil || resp.GetError() != "core is shutting down" {
		t.Fatalf("late Start returned %v, %v", resp, err)
	}
}
