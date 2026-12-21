package update

import "testing"

func TestNextRoute(t *testing.T) {
	for _, tc := range []struct {
		previous, failure         string
		status                    int32
		tunnel, direct, cancelled bool
		want                      string
	}{
		{"", "", 0, true, true, false, "tunnel"},
		{"", "", 0, false, true, false, "direct"},
		{"", "", 0, false, false, false, ""},
		{"tunnel", "network", 0, true, true, false, "direct"},
		{"tunnel", "network", 0, true, false, false, ""},
		{"tunnel", "network", 0, true, true, true, ""},
		{"direct", "network", 0, true, true, false, ""},
		{"tunnel", "http", 503, true, true, false, "direct"},
		{"tunnel", "http", 403, true, true, false, ""},
		{"tunnel", "tls", 0, true, true, false, ""},
		{"tunnel", "invalid", 0, true, true, false, ""},
	} {
		if got := NextRoute(tc.previous, tc.failure, tc.status, tc.tunnel, tc.direct, tc.cancelled); got != tc.want {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
}
