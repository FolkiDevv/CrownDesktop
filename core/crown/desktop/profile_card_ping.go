package desktop

import (
	"context"

	"ThroneCore/crown/desktop/routing"
)

type cardSessionKey struct{}
type cardSession struct {
	url   string
	queue <-chan uint64
}

// The existing session worker is the sole RPC writer. A request carries a
// sequence number only. Never transfer requests or results to another run.
func (w *profileWindow) cardSession(ctx context.Context) context.Context {
	// Expire delayed commands even when reconnecting to the same selection.
	w.cards.session++
	w.cards.ping = nil
	w.cards.requested = 0
	if !w.source.supportsSelectors() || w.list.view.Selection.Effective.Kind != routing.ChoiceServer {
		return ctx
	}
	options := w.source.library.options
	want := profileCheckURL
	if options.allowPlan != nil {
		want = relayHealthURL
	}
	if options.check.url != want {
		return ctx
	}
	w.cards.ping = make(chan uint64, 1)
	return context.WithValue(ctx, cardSessionKey{}, cardSession{want, w.cards.ping})
}

func cardPingRequested(ctx context.Context, url string) uint64 {
	session, ok := ctx.Value(cardSessionKey{}).(cardSession)
	if !ok || ctx.Err() != nil || url == "" || url != session.url {
		return 0
	}
	select {
	case n := <-session.queue:
		return n
	default:
		return 0
	}
}
