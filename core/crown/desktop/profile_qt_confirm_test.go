package desktop

import (
	"context"
	"errors"
	"regexp"
	"testing"
)

func TestNewQtCopyOffer(t *testing.T) {
	const config = "owner-only/config"
	offer := newQtCopyOffer(config)
	if offer == nil || offer.config != config || offer.confirm == nil {
		t.Fatal("missing source or confirmation callback")
	}
}

func TestQtCopyDialog(t *testing.T) {
	request := regexp.MustCompile("^WIZARD 1 ([0-9a-f]{32}) copy-profile$")
	seen := make(map[string]bool)
	for _, tc := range []struct {
		name string
		want bool
		err  error
	}{
		{"copy", true, nil},
		{"exit", false, nil},
		{"eof", false, errUI},
		{"write-error", false, errUI},
		{"foreign-token", false, errUI},
		{"old-action", false, errUI},
		{"wrong-version", false, errUI},
		{"extra-field", false, errUI},
		{"cancel-before-send", false, context.Canceled},
		{"cancel-waiting", false, context.Canceled},
		{"cancel-with-copy", false, context.Canceled},
		{"cancel-on-close", false, context.Canceled},
		{"renderer-error", false, errUI},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			frames := make(chan string, 2)
			sent, closed := 0, 0
			wantSent := 1
			if tc.name == "cancel-before-send" {
				cancel()
				wantSent = 0
			}
			send := func(lines ...string) bool {
				sent++
				if sent != 1 || closed != 0 || len(lines) != 1 {
					t.Fatal("expected one request before close")
				}
				match := request.FindStringSubmatch(lines[0])
				if match == nil || seen[match[1]] {
					t.Fatal("unexpected confirmation frame or repeated token")
				}
				token := match[1]
				seen[token] = true
				prefix := "CHOOSE 1 " + token + " "
				switch tc.name {
				case "eof":
					close(frames)
				case "write-error":
					frames <- prefix + "copy"
					return false
				case "foreign-token":
					other := "0"
					if token[0] == '0' {
						other = "1"
					}
					frames <- "CHOOSE 1 " + other + token[1:] + " copy"
					frames <- prefix + "copy" // A bad reply ends the exchange.
				case "old-action":
					frames <- prefix + "begin"
				case "wrong-version":
					frames <- "CHOOSE 2 " + token + " copy"
				case "extra-field":
					frames <- prefix + "copy extra"
				case "cancel-waiting":
					cancel()
				case "cancel-with-copy":
					frames <- prefix + "copy"
					cancel()
				case "exit":
					frames <- prefix + "exit"
				default:
					frames <- prefix + "copy"
				}
				return true
			}
			closeUI := func() int {
				closed++
				switch tc.name {
				case "cancel-on-close":
					cancel()
				case "renderer-error":
					return 1
				}
				return 0
			}
			got, err := serveQtCopyDialog(ctx, frames, send, closeUI)
			if got != tc.want || !errors.Is(err, tc.err) || sent != wantSent || closed != 1 {
				t.Fatalf("confirmed=%v err=%v sent=%d closed=%d", got, err, sent, closed)
			}
		})
	}
}
