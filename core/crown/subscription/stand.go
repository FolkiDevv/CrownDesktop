package subscription

import (
	"context"
	"net/url"
	"time"
)

// StandList is the whole local test subscription for the stand-only coordinator (#308): every line in the order of
// the answer, usable or not, so the server list can say why a server cannot be chosen. Entries keep their passwords:
// the caller stores what it needs and never shows more than names.
type StandList struct {
	// Group is the subscription's name: its Profile-Title, or its host when it sends none.
	Group   string
	Entries []Entry
}

// FetchStandList asks a subscription on a loopback address only, with the same limits as FetchTest, and returns every
// entry. A device limit or an answer without one usable server is ErrNoServer, as in FetchTest.
func FetchStandList(ctx context.Context, rawURL string) (StandList, error) {
	u, err := parseHTTP(rawURL)
	if err != nil {
		return StandList{}, err
	}
	if !isLoopbackHost(u.Hostname()) {
		return StandList{}, &FetchError{Kind: FailNotLocal}
	}
	f := &Fetcher{
		AllowRedirect: func(_, to *url.URL) bool { return sameOrigin(u, to) },
		Timeout:       15 * time.Second,
		MaxBytes:      4 << 20,
		MaxRedirects:  5,
	}
	answer, err := f.Fetch(ctx, Request{URL: rawURL})
	if err != nil {
		return StandList{}, err
	}
	if answer.Info.DeviceLimit {
		return StandList{}, ErrNoServer
	}
	list := StandList{Group: answer.Info.Title, Entries: answer.Entries}
	if list.Group == "" {
		list.Group = answer.Host
	}
	usable := false
	for i := range list.Entries {
		if s := list.Entries[i].Server; s != nil {
			copied := *s
			copied.Group = list.Group
			list.Entries[i].Server = &copied
		}
		usable = usable || list.Entries[i].Usable()
	}
	if !usable {
		return StandList{}, ErrNoServer
	}
	return list, nil
}
