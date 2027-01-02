//go:build linux && crown_peer_vm

package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"ThroneCore/crown/telemetry"
	"golang.org/x/sys/unix"
)

// Set at test link time from the dedicated offline fixture.
var isolatedPeerDigest string

// Only the disposable VM harness provides these inherited restrictions.
// Both executables are read-only and IP sockets stay denied through Wait.
func isolatedPeerPolicy(t *testing.T, opts *LibraryOptions) *atomic.Int32 {
	t.Helper()
	digest, err := hex.DecodeString(isolatedPeerDigest)
	if err != nil || len(digest) != sha256.Size {
		t.Fatal("missing offline image pin")
	}
	pin := [sha256.Size]byte(digest)
	exe, err := os.Executable()
	if err != nil || os.Getenv("CROWN_LIBRARY_TEST_VM") != "1" || os.Geteuid() == 0 || os.Geteuid() != os.Getuid() ||
		filepath.Base(exe) != "linked-guest" || !strings.HasPrefix(filepath.Dir(exe), "/home/farm/c294-") {
		t.Fatal("requires disposable VM")
	}
	if n, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0); err != nil || n != 1 {
		t.Fatal("missing no_new_privs")
	}
	if n, err := unix.PrctlRetInt(unix.PR_GET_SECCOMP, 0, 0, 0, 0); err != nil || n != unix.SECCOMP_MODE_FILTER {
		t.Fatal("missing syscall filter")
	}
	path := filepath.Join(filepath.Dir(exe), "ThroneCore")
	if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Fatal("writable peer")
	} else if !os.IsPermission(err) {
		t.Fatal("unexpected image access failure")
	}
	var launched, verified, released atomic.Int32
	opts.peer.pin = pin
	opts.peer.seal = func(ctx context.Context, image string, got [sha256.Size]byte, cfg telemetry.Config) (telemetryPeerSeal, error) {
		if ctx.Err() != nil || image != path || got != pin || cfg.URL != "https://127.0.0.1:4141" || len(cfg.DomainHashes) != 1 ||
			cfg.DomainHashes[0] != telemetry.DomainHash("one.example.test") || len(cfg.Keys) != 0 || launched.Add(1) != 1 {
			return telemetryPeerSeal{}, errTelemetryPipe
		}
		var proc string
		return telemetryPeerSeal{dedicatedOffline: true,
			image: func(ctx context.Context, child *os.Process) (os.FileInfo, error) {
				if ctx.Err() != nil || child == nil || child.Pid <= 1 {
					return nil, errTelemetryPipe
				}
				proc = fmt.Sprintf("/proc/%d", child.Pid)
				info, err := os.Stat(proc)
				if err != nil || !info.IsDir() || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
					return nil, errTelemetryPipe
				}
				actual, err := os.Stat(filepath.Join(proc, "exe"))
				if err != nil || !actual.Mode().IsRegular() || verified.Add(1) != 1 {
					return nil, errTelemetryPipe
				}
				return actual, nil
			},
			release: func() {
				if proc != "" {
					if _, err := os.Stat(proc); !os.IsNotExist(err) {
						t.Error("launch released before process was reaped")
					}
				}
				released.Add(1)
			},
		}, nil
	}
	t.Cleanup(func() {
		if launched.Load() != 1 || verified.Load() != 1 || released.Load() != 1 {
			t.Errorf("peer launch counts %d/%d/%d", launched.Load(), verified.Load(), released.Load())
		}
	})
	return &verified
}
