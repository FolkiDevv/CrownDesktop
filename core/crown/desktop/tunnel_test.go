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

// Exercise real framing against a synthetic core. A second generation
// never inherits a prepared or failed request from this pipe.
func TestControlStartup(t *testing.T) {
	for _, tc := range []struct {
		name           string
		methods        []string
		reject, cancel bool
	}{
		{"normal", []string{"CheckConfig", "CrownPrepareStart", "Start"}, false, false},
		{"refusal", []string{"CheckConfig"}, true, false},
		{"late preparation", []string{"CheckConfig", "CrownPrepareStart"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, peer := net.Pipe()
			defer conn.Close()
			defer peer.Close()
			_ = peer.SetDeadline(time.Now().Add(time.Second * 2))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c := control{conn: conn, id: 1}
			done := make(chan error, 1)
			go func() { done <- c.load(ctx, []byte("{}")) }()
			for i, method := range tc.methods {
				var head [6]byte
				if _, err := io.ReadFull(peer, head[:]); err != nil {
					t.Fatal(err)
				}
				id := binary.LittleEndian.Uint32(head[:4])
				if id != uint32(i+2) {
					t.Fatal("request ID reused")
				}
				name := make([]byte, binary.LittleEndian.Uint16(head[4:]))
				if _, err := io.ReadFull(peer, name); err != nil || string(name) != method {
					t.Fatalf("expected %s, got %q", method, name)
				}
				var size uint32
				if err := binary.Read(peer, binary.LittleEndian, &size); err != nil || size > 1024 {
					t.Fatal("invalid request size")
				}
				b := make([]byte, size)
				if _, err := io.ReadFull(peer, b); err != nil {
					t.Fatal(err)
				}
				if method == "CrownPrepareStart" {
					if len(b) != 0 {
						t.Fatal("unexpected stand policy")
					}
					if tc.cancel {
						cancel()
					}
				} else {
					var req gen.LoadConfigReq
					if proto.Unmarshal(b, &req) != nil || req.GetCoreConfig() != "{}" || req.NeedExtraProcess == nil || req.NeedXray == nil || req.GetNeedExtraProcess() || req.GetNeedXray() {
						t.Fatal("unsafe or incomplete config")
					}
				}
				var payload []byte
				if tc.reject {
					payload, _ = proto.Marshal(&gen.ErrorResp{Error: proto.String("private subscription secret")})
				}
				reply := binary.LittleEndian.AppendUint32(nil, id)
				reply = binary.LittleEndian.AppendUint32(append(reply, 0), uint32(len(payload)))
				if _, err := peer.Write(append(reply, payload...)); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-done:
				if (err != nil) != (tc.cancel || tc.reject) || (tc.cancel && !errors.Is(err, context.Canceled)) || (err != nil && strings.Contains(err.Error(), "secret")) {
					t.Fatalf("unexpected result %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("late Start after rejection or cancellation")
			}
		})
	}
}
