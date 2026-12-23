package mobile

import (
	"testing"
	"time"

	"ThroneCore/crown/selector/experience"

	"github.com/sagernet/sing-box/option"
)

func freshAutoMemory(t *testing.T) {
	t.Helper()
	saved := autoMemory
	autoMemory = experience.New()
	t.Cleanup(func() { autoMemory = saved })
}

// keptMemory is what the app kept of a process before: one network with the server it stayed on.
func keptMemory(t *testing.T) []byte {
	t.Helper()
	kept := experience.New()
	view := kept.View(map[string]string{"a": "a server"}, nil)
	view.Enter("a network")
	view.Picked("auto", "a", time.Now())
	memory, _ := kept.Export(time.Now())
	if len(memory) == 0 {
		t.Fatal("nothing to keep")
	}
	return memory
}

func TestAutoMemoryOverARestart(t *testing.T) {
	freshAutoMemory(t)
	if got := QueryAutoMemory(-1); got.Revision != 0 || len(got.Memory) != 0 {
		t.Fatalf("a new process has %+v to keep", got)
	}
	start := func(memory []byte, learns bool) {
		options := &StartOptions{AutoMemory: memory}
		if learns {
			options.LearnAutoSelector("proxy", "auto")
		}
		learnAuto(&option.Options{}, options)
	}
	start(keptMemory(t), false)
	if QueryAutoMemory(0).Revision != 0 {
		t.Fatal("the memory is read with learning off")
	}
	start([]byte("not a memory"), true)
	if QueryAutoMemory(0).Revision != 0 {
		t.Fatal("a broken memory is read")
	}
	start(keptMemory(t), true)
	state := QueryAutoMemory(0)
	if state.Revision == 0 || len(state.Memory) == 0 {
		t.Fatalf("the kept memory is lost: %+v", state)
	}
	if again := QueryAutoMemory(state.Revision); again.Revision != state.Revision || len(again.Memory) != 0 {
		t.Errorf("the same memory is given again: %+v", again)
	}
	// What this process knows is newer than what the app kept.
	start(nil, true)
	if after := QueryAutoMemory(state.Revision); after.Revision != state.Revision {
		t.Errorf("a reconnect changed the memory to revision %d", after.Revision)
	}
}
