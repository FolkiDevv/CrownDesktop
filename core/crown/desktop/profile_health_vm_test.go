//go:build crown_vm

package desktop

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Pause only the synthetic Shadowsocks relay. The core, the origin and
// the subscription server keep running, with no change to guest routing.
type vmGate struct {
	offline                   atomic.Bool
	checks, refused, accepted atomic.Int32
}

func (g *vmGate) listen(t *testing.T, dest uint16) uint16 {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			if g.offline.Load() {
				g.refused.Add(1)
				client.Close()
				continue
			}
			g.accepted.Add(1)
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer client.Close()
				next, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", dest), time.Second)
				if err != nil {
					return
				}
				defer next.Close()
				until := time.Now().Add(20 * time.Second)
				next.SetDeadline(until)
				client.SetDeadline(until)
				done := make(chan struct{})
				go func() { io.Copy(next, client); next.Close(); close(done) }()
				io.Copy(client, next)
				client.Close()
				<-done
			}()
		}
	}()
	t.Cleanup(func() { ln.Close(); wg.Wait() })
	return uint16(ln.Addr().(*net.TCPAddr).Port)
}

func (g *vmGate) handle(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "GET /health":
		g.checks.Add(1)
		w.WriteHeader(http.StatusNoContent)
	case "POST /pause":
		g.offline.Store(true)
		w.WriteHeader(http.StatusNoContent)
	case "POST /resume":
		g.offline.Store(false)
		w.WriteHeader(http.StatusNoContent)
	case "GET /counts":
		fmt.Fprint(w, g.checks.Load(), " ", g.refused.Load())
	default:
		return false
	}
	return true
}

// On this third launch the fixture greets the owner but never drains
// the large snapshot. Both activations must arrive while the pipe is full.
func checkBlockedWindow(t *testing.T, ctx context.Context, child string) {
	t.Helper()
	root := filepath.Dir(child)
	out := filepath.Join(filepath.Dir(root), "out")
	if os.WriteFile(filepath.Join(out, "hold"), []byte("1"), 0600) != nil {
		t.Fatal("arm blocked reader")
	}
	cmd := exec.CommandContext(ctx, child, "-tray")
	cmd.Dir = root
	cmd.Stderr = os.Stderr
	if cmd.Start() != nil {
		t.Fatal("blocked owner")
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	until := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(out, "held")); err == nil {
			break
		}
		if time.Now().After(until) || ctx.Err() != nil {
			t.Fatal("waiting for blocked reader")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(250 * time.Millisecond)
	started := time.Now()
	for _, args := range [][]string{nil, {"-quit"}} {
		secondary := exec.CommandContext(ctx, child, args...)
		secondary.Dir = root
		if secondary.Run() != nil {
			t.Fatal("activation blocked")
		}
	}
	if cmd.Wait() != nil || time.Since(started) >= timeout {
		t.Fatal("slow activation or failed owner")
	}
	t.Logf("blocked pipe SHOW and QUIT passed elapsed_ms=%d", time.Since(started).Milliseconds())
}
