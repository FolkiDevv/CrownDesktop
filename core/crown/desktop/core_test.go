package desktop

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
)

// Use in-memory pipes only. Never boot a network core in go test.
func TestPrivilegeRPC(t *testing.T) {
	for _, tc := range []struct {
		name    string
		id      uint32
		status  byte
		size    uint32
		payload string
		ok      bool
	}{
		{"non-admin", 1, 0, 4, "\x08\x00\x30\x2a", true},
		{"admin", 1, 0, 4, "\x08\x01\x30\x2a", true},
		{"wrong pid", 1, 0, 4, "\x08\x01\x30\x2b", false},
		{"no privilege field", 1, 0, 2, "\x30\x2a", false},
		{"wrong id", 2, 0, 0, "", false},
		{"failed", 1, 1, 0, "", false},
		{"incomplete", 1, 0, 4, "\x08", false},
		{"oversize", 1, 0, 4097, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			const want = "\x01\x00\x00\x00\x0c\x00IsPrivileged\x00\x00\x00\x00"
			done := make(chan string, 1)
			go func() {
				defer server.Close()
				b := make([]byte, len(want))
				_, _ = io.ReadFull(server, b)
				done <- string(b)
				resp := binary.LittleEndian.AppendUint32(nil, tc.id)
				resp = binary.LittleEndian.AppendUint32(append(resp, tc.status), tc.size)
				_, _ = server.Write(append(resp, tc.payload...))
			}()
			elevated, err := privileges(client, 42)
			if got := <-done; got != want {
				t.Fatalf("request: %q", got)
			}
			if (err == nil) != tc.ok || elevated != (tc.name == "admin") {
				t.Fatalf("elevated=%t error=%v", elevated, err)
			}
		})
	}
}
