//go:build crown_vm

package desktop

import (
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/desktop/connection"
)

// The guest harness, separate from the owner, checks native settings and
// requires actual traffic at the relay. Control paths only exist in the
// disposable loopback test fixture.
type proxyTrial struct {
	mu             sync.Mutex
	backend        connection.ProxyBackend
	before, edited connection.Settings
	gate           *vmGate
}

func (p *proxyTrial) init(t *testing.T, ctx context.Context, gate *vmGate) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gate = gate
	p.backend = connection.DefaultProxyBackend(connection.ExecRunner{})
	var e error
	p.before, e = p.backend.Read(ctx)
	if e != nil || (runtime.GOOS != "windows" && len(p.before) == 0) {
		t.Fatal("reading guest proxy", e)
	}
	t.Logf("native proxy initial keys=%d", len(p.before))
}

func (p *proxyTrial) check(ctx context.Context, stage string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	current, e := p.backend.Read(ctx)
	if e != nil {
		return e
	}
	switch stage {
	case "off":
		if !maps.Equal(current, p.before) {
			return fmt.Errorf("proxy still applied")
		}
		return nil
	case "preserved":
		want := maps.Clone(p.before)
		maps.Copy(want, p.edited)
		if len(p.edited) != 1 || !maps.Equal(current, want) {
			return fmt.Errorf("external edit lost or proxy still applied")
		}
		var remove []string
		restore := connection.Settings{}
		for k := range p.edited {
			if v, ok := p.before[k]; ok {
				restore[k] = v
			} else {
				remove = append(remove, k)
			}
		}
		if err := (&verifiedProxy{ProxyBackend: p.backend}).Write(ctx, restore, remove); err != nil {
			got, _ := p.backend.Read(ctx)
			return fmt.Errorf("test cleanup after verified external edit, keys=%d enabled=%v retained=%v", len(got), got["ProxyEnable"] == "1", maps.Equal(got, want))
		}
		return nil
	case "on", "edit":
		if len(current) == 0 {
			return fmt.Errorf("no settings")
		}
	default:
		return fmt.Errorf("unknown check")
	}
	want := maps.Clone(p.before)
	maps.Copy(want, p.backend.Desired(p.before, "127.0.0.1", 2080))
	if !maps.Equal(current, want) {
		return fmt.Errorf("effective settings do not point to the listener")
	}
	// Query the platform's resolver outside the client process as well.
	switch runtime.GOOS {
	case "windows":
		got, e := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			"$u=[System.Net.WebRequest]::GetSystemWebProxy().GetProxy([uri]'http://relay.crown.test/probe');Write-Output $u.Authority").Output()
		if e != nil || strings.TrimSpace(string(got)) != "127.0.0.1:2080" {
			return fmt.Errorf("Windows system resolver disagrees")
		}
	case "darwin":
		got, e := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
		if e != nil || !strings.Contains(string(got), "HTTPEnable : 1") || !strings.Contains(string(got), "HTTPProxy : 127.0.0.1") || !strings.Contains(string(got), "HTTPPort : 2080") {
			return fmt.Errorf("macOS effective settings disagree")
		}
	case "linux":
		cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-c", "from gi.repository import Gio; p=Gio.Settings.new('org.gnome.system.proxy'); assert p.get_string('mode')=='manual'; h=p.get_child('http'); assert h.get_string('host')=='127.0.0.1' and h.get_int('port')==2080")
		if cmd.Run() != nil {
			return fmt.Errorf("GIO effective settings disagree")
		}
	}
	count := p.gate.accepted.Load()
	if verifyPath(ctx, 2080) != nil || p.gate.accepted.Load() <= count {
		return fmt.Errorf("relay challenge failed")
	}
	if stage == "edit" {
		switch runtime.GOOS {
		case "windows":
			p.edited = connection.Settings{"ProxyOverride": "<local>;kept.crown.test"}
		case "linux":
			p.edited = connection.Settings{"org.gnome.system.proxy.https port": "18088"}
		case "darwin":
			for k := range current {
				if strings.HasSuffix(k, "\x00socks") {
					p.edited = connection.Settings{k: "off 127.0.0.1 18088"}
					break
				}
			}
		}
		return p.backend.Write(ctx, p.edited, nil)
	}
	return nil
}

func (p *proxyTrial) handle(w http.ResponseWriter, r *http.Request) {
	stage := strings.TrimPrefix(r.URL.Path, "/vm/")
	if e := p.check(r.Context(), stage); e != nil {
		fmt.Fprintln(os.Stderr, "native settings failed", stage, e)
		w.WriteHeader(500)
		return
	}
	fmt.Fprintln(os.Stderr, "native settings verified", stage)
	w.WriteHeader(204)
}

// A third launch dies while the proxy is active. The recovery child must
// finish without waiting for another UI launch or another user command.
func (p *proxyTrial) ownerLoss(t *testing.T, ctx context.Context, child, root string) {
	t.Helper()
	dir := filepath.Dir(child)
	out := filepath.Join(filepath.Dir(dir), "out")
	if os.WriteFile(filepath.Join(out, "crash"), []byte("1"), 0600) != nil {
		t.Fatal("arm owner death")
	}
	cmd := exec.CommandContext(ctx, child)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	if cmd.Start() != nil {
		t.Fatal("start owner crash trial")
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	until := time.Now().Add(25 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(out, "armed")); e == nil {
			break
		}
		if time.Now().After(until) || ctx.Err() != nil {
			t.Fatal("no active system proxy")
		}
		time.Sleep(40 * time.Millisecond)
	}
	if e := p.check(ctx, "on"); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(root, "proxy.json")); e != nil {
		t.Fatal("missing record before crash")
	}
	started := time.Now()
	if cmd.Process.Kill() != nil || cmd.Wait() == nil {
		t.Fatal("kill owner")
	}
	for {
		_, e := os.Stat(filepath.Join(root, "proxy.json"))
		if os.IsNotExist(e) && p.check(ctx, "off") == nil {
			ln, err := net.Listen("tcp4", "127.0.0.1:2080")
			if err == nil {
				ln.Close()
				break
			}
		}
		if time.Since(started) > 18*time.Second || ctx.Err() != nil {
			t.Fatal("proxy or port left behind after owner loss")
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Logf("owner killed, native proxy restored, journal cleared, port free elapsed_ms=%d", time.Since(started).Milliseconds())
}
