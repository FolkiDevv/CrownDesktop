package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/desktop/connection"
)

// The core side of a single synthetic stream. A process exit is simulated
// by closing done. No executable, network adapter or host port is used.
func proxyFixture(t *testing.T, gate func(context.Context, uint16) error) (*proxyCore, <-chan []string) {
	t.Helper()
	local, peer := net.Pipe()
	t.Cleanup(func() { local.Close(); peer.Close() })
	done := make(chan struct{})
	methods := make(chan []string, 1)
	go func() {
		var seen []string
		defer func() { peer.Close(); close(done); methods <- seen }()
		for {
			var header [6]byte
			if _, err := io.ReadFull(peer, header[:]); err != nil {
				return
			}
			name := make([]byte, binary.LittleEndian.Uint16(header[4:]))
			if _, err := io.ReadFull(peer, name); err != nil {
				return
			}
			var size uint32
			if binary.Read(peer, binary.LittleEndian, &size) != nil {
				return
			}
			if _, err := io.CopyN(io.Discard, peer, int64(size)); err != nil {
				return
			}
			seen = append(seen, string(name))
			if _, err := peer.Write(append(header[:4:4], 0, 0, 0, 0, 0)); err != nil {
				return
			}
		}
	}()
	return &proxyCore{open: func(context.Context) (*core, error) { return &core{child: &child{done: done}, conn: local}, nil }, check: gate}, methods
}

func TestProxySessionOwnership(t *testing.T) {
	for _, mode := range []string{"success", "dead destination", "cancel during probe", "lost core"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			p, methods := proxyFixture(t, func(probe context.Context, port uint16) error {
				if port != standPort {
					t.Fatal("probe went to the wrong listener")
				}
				if mode == "dead destination" {
					return errors.New("unavailable")
				}
				if mode == "cancel during probe" {
					cancel()
					<-probe.Done()
				}
				return nil
			})
			states := make(chan connection.Phase, 10)
			mgr := connection.New(connection.Config{Core: p, Probe: func(string, uint16) error { return nil },
				OnChange: func(s connection.Status) { states <- s.Phase }})
			req := connection.Request{Mode: connection.ModeProxyOnly, Listener: connection.Listener{Host: listenAddr, Port: standPort}, Config: []byte("{}")}
			err := mgr.Connect(ctx, req)
			want := []string{"CheckConfig", "CrownPrepareStart", "Start"}
			switch mode {
			case "dead destination", "cancel during probe":
				if err == nil || mgr.Status().Phase != connection.PhaseFailed || p.active != nil {
					t.Fatalf("reported success before proof: %v", err)
				}
			case "success", "lost core":
				if err != nil || mgr.Status().Phase != connection.PhaseConnected {
					t.Fatalf("connect: %v", err)
				}
				if mode == "lost core" {
					p.active.conn.Close()
				waitForDeath:
					for {
						select {
						case phase := <-states:
							if phase == connection.PhaseFailed {
								break waitForDeath
							}
						case <-ctx.Done():
							t.Fatal("core loss not observed")
						}
					}
				} else {
					want = append(want, "Stop")
				}
				if err := mgr.Disconnect(ctx); err != nil || mgr.Status().Phase != connection.PhaseIdle {
					t.Fatalf("disconnect: %v", err)
				}
			}
			select {
			case got := <-methods:
				if !slices.Equal(got, want) {
					t.Fatalf("commands %v, want %v", got, want)
				}
			case <-time.After(time.Second):
				t.Fatal("core handle leaked")
			}
		})
	}
}

func TestStandCoreDoesNotGrantOSModes(t *testing.T) {
	p := &proxyCore{}
	listener := connection.Listener{Host: listenAddr, Port: standPort}
	for _, req := range []connection.Request{
		{Mode: connection.ModeSystemProxy, Listener: listener},
		{Mode: connection.ModeTun, Listener: listener},
		{Mode: connection.ModeProxyOnly, Listener: listener, KillSwitch: true},
		{Mode: connection.ModeProxyOnly, Listener: connection.Listener{Host: "0.0.0.0", Port: standPort}},
	} {
		if _, err := p.Start(t.Context(), 1, &req); !errors.Is(err, connection.ErrUnsupported) {
			t.Fatal(err)
		}
	}
}
