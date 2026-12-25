package shortcuts

import "context"

// All calls on a backend run on its owner's goroutine. Each successful
// registration lasts until close. next returns false on session loss.
type backend interface {
	register(Action, chord) error
	next(context.Context) (Action, bool)
	close()
}

type Session struct {
	actions <-chan Action
	cancel  context.CancelFunc
	done    <-chan struct{}
}

// Actions is nil when nothing registered. Closure of an active channel
// indicates that the OS session ended or Close was called.
func (s *Session) Actions() <-chan Action { return s.actions }

// Close waits for the native registrations to be released, including when
// the coordinator has stopped consuming actions. It is safe to repeat.
func (s *Session) Close() {
	if s.cancel != nil {
		s.cancel()
		<-s.done
	}
}

// Start is the explicit opt-in. The coordinator owns one Session across UI
// restarts and closes it before replacing preferences. Failed bindings never
// dispatch and do not prevent the other action from working.
func Start(settings map[string]string) (*Session, map[Action]error) {
	return start(settings, openBackend)
}

func start(settings map[string]string, open func() (backend, error)) (*Session, map[Action]error) {
	bindings, failures := Parse(settings)
	if len(bindings) == 0 {
		return &Session{}, failures
	}

	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan Action)
	ready := make(chan bool)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(events)
		b, err := open()
		if err == nil {
			defer b.close()
		}
		active := make(map[Action]bool)
		for _, binding := range bindings {
			failure := err
			if failure == nil {
				failure = b.register(binding.Action, binding.chord)
			}
			if failure != nil {
				if failures == nil {
					failures = make(map[Action]error)
				}
				failures[binding.Action] = failure
			} else {
				active[binding.Action] = true
			}
		}
		ready <- len(active) > 0
		for len(active) > 0 && ctx.Err() == nil {
			a, ok := b.next(ctx)
			if !ok {
				return
			}
			if !active[a] {
				continue
			}
			select {
			case events <- a:
			case <-ctx.Done():
				return
			}
		}
	}()
	if !<-ready {
		cancel()
		<-done
		return &Session{}, failures
	}
	return &Session{events, cancel, done}, failures
}
