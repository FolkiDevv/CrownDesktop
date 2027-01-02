package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"ThroneCore/crown/telemetry"
)

// Deliberately no default provider. Only an independently authenticated
// desktop package can pin a matching ThroneCore. Before exec the provider
// must establish an immutable private installation, ordinary account and
// inherited IP denial for both processes, including loopback. Keep that
// protection until Wait. A path or digest supplied by the UI is not proof.
type telemetryPeerPolicy struct {
	pin  [sha256.Size]byte
	seal func(context.Context, string, [sha256.Size]byte, telemetry.Config) (telemetryPeerSeal, error)
	// Local lookup of the explicit committed decision and effective request
	// identity for exactly this revision, group and URL. No I/O on the UI loop.
	decision func(revision, group int64, rawURL string) (peerDecision, string)
	// Optional request authority, separate from the roster decision.
	source *subscriptionDevice
	device telemetry.Device
}

type telemetryPeerSeal struct {
	// Independent package attestation must cover a dedicated offline image
	// with no normal RunCore startup, recovery, monitoring or egress. The
	// current bundled core cannot satisfy this precondition.
	dedicatedOffline bool
	// Return the OS image of this same-user, non-elevated, still isolated
	// child. The caller also checks its identity against the pinned file.
	image   func(context.Context, *os.Process) (os.FileInfo, error)
	release func()
}

func (policy *telemetryPeerPolicy) permits(cfg telemetry.Config) bool {
	if policy == nil || policy.pin == ([sha256.Size]byte{}) || policy.seal == nil || policy.decision == nil ||
		policy.device.AppVersion == "" || len(cfg.Keys) != 0 || len(cfg.DomainHashes) == 0 {
		return false
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err == nil && ip.IsLoopback() && ip.Zone() == ""
}

func pinnedTelemetryImage(path string, pin [sha256.Size]byte) (os.FileInfo, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 || st.Size() == 0 {
		return nil, errTelemetryPipe
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errTelemetryPipe
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return nil, errTelemetryPipe
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil || n != st.Size() || [sha256.Size]byte(h.Sum(nil)) != pin {
		return nil, errTelemetryPipe
	}
	return st, nil
}

// Use the bundled executable and a fresh desktop endpoint. startCoreContext
// has already consumed ID 1 and returns a sequential VPN channel, so it
// cannot supply this session. No VPN start, guard or elevation is requested.
func (policy telemetryPeerPolicy) serve(ctx context.Context, ready chan<- *telemetryPipe) error {
	cfg := telemetry.Std().Config()
	exe, err := os.Executable()
	if ctx.Err() != nil || err != nil || !filepath.IsAbs(exe) || !policy.permits(cfg) {
		return errTelemetryPipe
	}
	cmd := sibling(filepath.Dir(exe), "ThroneCore")
	seal, err := policy.seal(ctx, cmd.Path, policy.pin, cfg)
	if err != nil || seal.release == nil {
		return errTelemetryPipe
	}
	defer seal.release()
	if !seal.dedicatedOffline || seal.image == nil || ctx.Err() != nil {
		return errTelemetryPipe
	}
	expected, err := pinnedTelemetryImage(cmd.Path, policy.pin)
	if err != nil || ctx.Err() != nil {
		return errTelemetryPipe
	}
	private, err := privateDirFor("crown-telemetry-ipc")
	if err != nil {
		return errTelemetryPipe
	}
	name := address(private, rand.Text())
	ln, err := listen(name)
	if err != nil {
		return errTelemetryPipe
	}
	defer ln.Close()
	cmd.Env = append(cmd.Env, "THRONE_CORE_SOCKET="+name)
	if ctx.Err() != nil {
		return errTelemetryPipe
	}
	ch, err := start(cmd)
	if err != nil {
		return errTelemetryPipe
	}
	conn := acceptTelemetryPeer(ctx, ln, ch.done)
	ln.Close()
	if conn == nil {
		ch.stop()
		return errTelemetryPipe
	}
	binding := telemetryBinding{child: ch, conn: conn, verify: func(ctx context.Context, process *os.Process) error {
		actual, err := seal.image(ctx, process)
		if err != nil || actual == nil || !os.SameFile(expected, actual) {
			return errTelemetryPipe
		}
		return nil
	}}
	pipe, err := binding.bind(ctx)
	if err != nil {
		return err
	}
	defer pipe.close()
	select {
	case ready <- pipe:
	case <-ctx.Done():
		return ctx.Err()
	case <-pipe.done:
		return errTelemetryPipe
	}
	select {
	case <-pipe.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// A rejected PID aborts this one-shot launch in bind. Always join Accept,
// including a connection delivered concurrently with cancellation.
func acceptTelemetryPeer(ctx context.Context, ln net.Listener, exited <-chan struct{}) net.Conn {
	result := make(chan net.Conn, 1)
	go func() {
		c, e := ln.Accept()
		if e != nil && c != nil {
			c.Close()
			c = nil
		}
		result <- c
	}()
	select {
	case c := <-result:
		return c
	case <-ctx.Done():
	case <-exited:
	case <-time.After(2 * timeout):
	}
	ln.Close()
	if c := <-result; c != nil {
		c.Close()
	}
	return nil
}
