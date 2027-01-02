//go:build crown_vm

package desktop

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
)

// This origin is scoped to the guest. The synthetic rows all use the same
// verified loopback relay hostname, with a working and a closed endpoint.
func checkLibraryWindow(t *testing.T, ctx context.Context, path string, initial []byte, probe ProfileProbe, port, online, offline uint16, client map[string]any) {
	t.Helper()
	const origin = "http://127.0.0.1:18080/sub?token=test-only"
	ln, err := net.Listen("tcp4", "127.0.0.1:18080")
	if err != nil {
		t.Fatal("subscription port unavailable")
	}
	defer ln.Close()
	var gate, other vmGate
	managed := os.Getenv("CROWN_LIBRARY_MANAGED_VM") == "1"
	var alternate uint16
	if managed {
		alternate = other.listen(t, online)
		other.offline.Store(true)
	}
	stress := os.Getenv("CROWN_LIBRARY_HEALTH_VM") == "1"
	var system *proxyTrial
	if os.Getenv("CROWN_LIBRARY_SYSTEM_VM") == "1" {
		system = new(proxyTrial)
	}
	if stress || system != nil || managed {
		online = gate.listen(t, online)
	}
	encode := func(name string, p uint16) json.RawMessage {
		client["tag"], client["server_port"] = name, p
		b, e := json.Marshal(client)
		if e != nil {
			t.Fatal("fixture encoding")
		}
		return b
	}
	rows := make([]json.RawMessage, 1002)
	rows[0], rows[1001] = encode("Offline", offline), encode("Online", online)
	for i := 1; i < 1001; i++ {
		rows[i] = encode(fmt.Sprintf("DE %d", 999+i), uint16(999+i))
	}
	first, _ := json.Marshal(rows)
	rows[0], rows[1001] = rows[1001], rows[0]
	second, _ := json.Marshal(rows)
	var pool []byte
	if managed {
		if os.Getenv("CROWN_LIBRARY_POOL_VM") == "1" {
			// A large catalog is used for selection timings only. Remove
			// fillers before connecting to either real loopback relay.
			rows[0], rows[1001] = encode("DE West", online), encode("NL East", alternate)
			pool, _ = json.Marshal(rows)
		}
		rows = []json.RawMessage{encode("DE West", online), encode("NL East", alternate)}
		first, _ = json.Marshal(rows)
		second, _ = json.Marshal(rows[1:])
	}
	var requests atomic.Int32
	sourceTrial := pool != nil && os.Getenv("CROWN_LIBRARY_SOURCES_VM") == "1"
	waiting := make(chan struct{})
	cancelled := make(chan struct{})
	server := http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sourceTrial && r.Method == "GET" && r.URL.Path == "/vm/refresh-started" {
			select {
			case <-waiting:
				w.WriteHeader(http.StatusNoContent)
			case <-time.After(5 * time.Second):
				w.WriteHeader(http.StatusRequestTimeout)
			}
			return
		}
		if system != nil && r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/vm/") {
			system.handle(w, r)
			return
		}
		if managed && r.Method == "POST" && r.URL.Path == "/switch" {
			other.offline.Store(false)
			gate.offline.Store(true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if (stress || managed) && gate.handle(w, r) {
			return
		}
		if r.Method != "GET" || r.URL.RequestURI() != "/sub?token=test-only" {
			if strings.HasPrefix(r.URL.Path, "/refused/") {
				t.Error("unconfirmed external link reached the provider")
			}
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Profile-Title", "Desktop")
		request := requests.Add(1)
		if sourceTrial {
			w.Header().Set("Subscription-Userinfo", "upload=1048576; download=3145728; total=1073741824; expire=1900000000")
			w.Header().Set("Profile-Web-Page-Url", "https://private-link.example/test-only")
			switch request {
			case 1:
			case 2:
				close(waiting)
				select {
				case <-r.Context().Done():
					close(cancelled)
				case <-time.After(10 * time.Second):
					w.WriteHeader(http.StatusRequestTimeout)
				}
				return
			case 3:
				w.WriteHeader(http.StatusForbidden)
				return
			default:
				request -= 2
			}
		}
		if pool != nil {
			if request == 1 {
				w.Write(pool)
				return
			}
			request--
		}
		switch request {
		case 1:
			w.Write(first)
		case 2:
			w.Write(second)
		case 3:
			if managed {
				w.Write(first)
			} else {
				w.WriteHeader(http.StatusForbidden)
			}
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	})}
	go server.Serve(ln)
	defer server.Close()
	if os.Getenv("CROWN_LIBRARY_PROCESS_VM") == "1" {
		checkLibraryProcess(t, ctx, &requests, system, &gate)
		if sourceTrial {
			select {
			case <-cancelled:
				t.Log("PASS provider observed manual refresh cancellation")
			default:
				t.Fatal("in-flight request not cancelled")
			}
		}
		if managed {
			t.Logf("DE accepted=%d refused=%d NL accepted=%d refused=%d checks=%d", gate.accepted.Load(), gate.refused.Load(), other.accepted.Load(), other.refused.Load(), gate.checks.Load())
			if gate.accepted.Load() == 0 || gate.refused.Load() == 0 || other.accepted.Load() == 0 || other.refused.Load() == 0 || gate.checks.Load() == 0 {
				t.Fatal("missing relay evidence")
			}
		}
		if stress {
			t.Logf("reached health origin=%d refused relay attempts=%d", gate.checks.Load(), gate.refused.Load())
			if gate.checks.Load() < 2 || gate.refused.Load() < 4 || gate.offline.Load() {
				t.Fatal("missing relay evidence")
			}
		}
		return
	}
	options := LibraryOptions{AllowURL: func(u string) bool { return u == origin }, Probe: probe, Fetcher: subscription.Fetcher{Timeout: 5 * time.Second}}
	t.Logf("window fixture ready port=%d", port)
	// Reopen the data owner as well as the window. Never reuse a cached list.
	for i := 1; i <= 2; i++ {
		db, e := sql.Open("sqlite", path)
		if e != nil {
			t.Fatal("opening profile copy")
		}
		db.SetMaxOpenConns(1)
		src, e := NewLibrarySource(ctx, db, initial, options)
		if e != nil {
			db.Close()
			t.Fatal("library setup")
		}
		if e = RunProfileWindow(ctx, "SHOW", src); e != nil {
			db.Close()
			t.Fatal("library window", i, e)
		}
		saved, e := src.load(ctx, nil)
		db.Close()
		if e != nil || saved.label != []string{"Offline", "Online"}[i-1] || len(saved.rows) != 1002 || saved.rows[0].Name != "Online" || saved.rows[1001].Name != "Offline" || requests.Load() != 3 {
			t.Fatal("persistence, ordering or request count", i, requests.Load())
		}
		check, e := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if e != nil {
			t.Fatal("listener still bound")
		}
		check.Close()
		t.Logf("library window=%d saved=%s rows=%d requests=%d port-free", i, saved.label, len(saved.rows), requests.Load())
	}
}

// The executable has no test flags or database-path arguments. Supply an
// empty disposable user configuration directory to both launches. This
// process owns the synthetic subscription and relay, not the client.
func checkLibraryProcess(t *testing.T, ctx context.Context, requests *atomic.Int32, system *proxyTrial, gate *vmGate) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal("fixture path")
	}
	dir := t.TempDir()
	filename := "Crown"
	switch runtime.GOOS {
	case "windows":
		filename += ".exe"
		t.Setenv("LOCALAPPDATA", dir)
	case "darwin":
		t.Setenv("HOME", dir)
	default:
		if system == nil {
			t.Setenv("XDG_CONFIG_HOME", dir)
		} else {
			// The desktop dconf service writes the session database. Moving only
			// its readers to a temp dir breaks both verification and rollback.
			dir = filepath.Join(os.Getenv("HOME"), ".config")
		}
	}
	config, err := libraryParent()
	if err != nil || !filepath.IsAbs(config) || !strings.HasPrefix(config+string(os.PathSeparator), dir+string(os.PathSeparator)) {
		t.Fatal("configuration is not isolated")
	}
	path := filepath.Join(config, "CrownSimplePreviewVM", "library.sqlite")
	// Each core requires a sibling parent named Crown. Keep the fixture
	// and client installations separate, with the original checks enabled.
	if filepath.Base(filepath.Dir(exe)) != "relay" {
		t.Fatal("expected a separate relay installation")
	}
	child := filepath.Join(filepath.Dir(filepath.Dir(exe)), "app", filename)
	if _, e := os.Lstat(path); !os.IsNotExist(e) || child == exe {
		t.Fatal("expected a fresh external process")
	}
	if system != nil {
		root := filepath.Dir(path)
		if _, e := os.Lstat(root); !os.IsNotExist(e) || os.Getenv("CROWN_LIBRARY_TEST_VM") != "1" {
			t.Fatal("expected unused guest proxy profile")
		}
		t.Cleanup(func() {
			// Do not remove the owner's journal while its recovery child
			// might still be reading it after a failed VM assertion.
			deadline := time.Now().Add(18 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(root, "proxy.json")); os.IsNotExist(err) {
					if runtime.GOOS == "linux" && !t.Failed() {
						if err := os.RemoveAll(root); err != nil {
							t.Error("guest profile cleanup")
						}
					}
					return
				}
				if time.Now().After(deadline) {
					t.Error("pending system proxy recovery")
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
		system.init(t, ctx, gate)
	}
	t.Log("window fixture ready port=2080")
	managed := os.Getenv("CROWN_LIBRARY_MANAGED_VM") == "1"
	expectedLabels := []string{"Offline", "Online"}
	if managed {
		expectedLabels = []string{"Auto", "DE"}
	}
	for i, expected := range expectedLabels {
		cmd := exec.CommandContext(ctx, child)
		cmd.Dir = filepath.Dir(child)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		var recovery *bufio.Scanner
		if i == 0 && os.Getenv("CROWN_LIBRARY_RECOVERY_VM") == "1" {
			// A deliberately stalled first greeting followed by two
			// renderer losses must leave the owner available for SHOW.
			cmd.Stderr = nil
			pipe, e := cmd.StderrPipe()
			if e != nil {
				t.Fatal(e)
			}
			recovery = bufio.NewScanner(pipe)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal("starting Crown")
		}
		t.Logf("standalone owner=%d launch=%d", cmd.Process.Pid, i+1)
		if recovery != nil {
			var stalled, activated bool
			for recovery.Scan() {
				line := recovery.Text()
				fmt.Fprintln(os.Stderr, line)
				if strings.HasSuffix(line, "profile window greeting timed out attempt=1") {
					stalled = true
				}
				if !strings.HasSuffix(line, "profile window awaiting manual activation") {
					continue
				}
				if !stalled || activated {
					cmd.Process.Kill()
					cmd.Wait()
					t.Fatal("unexpected renderer exhaustion")
				}
				for _, args := range [][]string{{"-tray"}, nil} {
					second := exec.CommandContext(ctx, child, args...)
					second.Dir = cmd.Dir
					if second.Run() != nil {
						cmd.Process.Kill()
						cmd.Wait()
						t.Fatal("manual activation failed")
					}
				}
				activated = true
				t.Log("manual SHOW after tray and exhausted renderer budget")
			}
			if recovery.Err() != nil || !activated {
				cmd.Process.Kill()
				cmd.Wait()
				t.Fatal("missing manual recovery")
			}
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal("Crown exited unsuccessfully", i+1)
		}
		if _, e := os.Lstat(filepath.Join(config, "CrownSimplePreview")); !os.IsNotExist(e) {
			t.Fatal("VM wrote to the non-VM profile")
		}
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			t.Fatal("missing saved database")
		}
		db, e := sql.Open("sqlite", path)
		if e != nil {
			t.Fatal("reading saved database")
		}
		db.SetMaxOpenConns(1)
		if _, e = db.ExecContext(ctx, "PRAGMA query_only=ON"); e != nil {
			db.Close()
			t.Fatal("read-only check")
		}
		src := ProfileSource{DB: db, library: &profileLibrary{options: freshOptions(true)}}
		src.systemDir = filepath.Dir(path)
		saved, e := src.load(ctx, nil)
		db.Close()
		if system != nil {
			if e != nil || !saved.system {
				t.Fatal("system choice did not persist")
			}
			if err := system.check(ctx, "off"); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), "proxy.json")); !os.IsNotExist(err) {
				t.Fatal("proxy journal survived clean shutdown")
			}
		}
		n := len(saved.choices)
		valid := len(saved.rows) == 1002+n && saved.rows[n].Name == "Online" && saved.rows[n+1001].Name == "Offline" && requests.Load() == 3
		if managed {
			count := 1 + 2*i
			if os.Getenv("CROWN_LIBRARY_POOL_VM") == "1" {
				count++
				if os.Getenv("CROWN_LIBRARY_SOURCES_VM") == "1" {
					count += 2
				}
			}
			valid = n == 3 && len(saved.rows) == 5 && requests.Load() == int32(count)
		}
		port := uint16(2080)
		if i == 1 && managed && os.Getenv("CROWN_LIBRARY_REPAIR_VM") == "1" {
			if saved.port <= firstLibraryPort || saved.port > lastLibraryPort {
				t.Fatal("missing port repair")
			}
			port = saved.port
			t.Logf("verified repaired port=%d on disk", port)
		}
		if e != nil || saved.port != port || saved.label != expected || !valid {
			t.Fatal("persistence, ordering or request count", i+1, requests.Load())
		}
		check, e := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if e != nil {
			t.Fatal("listener still bound")
		}
		check.Close()
		t.Logf("library window=%d saved=%s rows=%d requests=%d port-free", i+1, saved.label, len(saved.rows), requests.Load())
	}
	if os.Getenv("CROWN_LIBRARY_HEALTH_VM") == "1" {
		checkBlockedWindow(t, ctx, child)
	}
	if system != nil {
		system.ownerLoss(t, ctx, child, filepath.Dir(path))
	}
}
