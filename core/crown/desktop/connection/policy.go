// Package connection owns the active connection of the Go desktop client independently of any window: one sequential
// manager, the system proxy with a durable journal, the TUN grant and the kill switch ordering. Every operating
// system change goes through an injected adapter, so unit tests never touch the host.
package connection

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// Mode is how traffic reaches the core. The user picks it; the manager never swaps one for another.
type Mode string

const (
	ModeTun         Mode = "tun"
	ModeSystemProxy Mode = "system_proxy"
	ModeProxyOnly   Mode = "proxy_only"
)

// Listener is the core's local mixed inbound.
type Listener struct {
	// Host is the address the inbound binds. Loopback unless AllowLAN.
	Host     string `json:"host"`
	Port     uint16 `json:"port"`
	AllowLAN bool   `json:"allow_lan"`
	Username string `json:"-"`
	Password string `json:"-"`
}

// Request is the desired connection.
type Request struct {
	ProfileID  int64
	Mode       Mode
	Listener   Listener
	KillSwitch bool
	// TunName and TunCIDRs describe the core's TUN for the guard. Required for ModeTun.
	TunName  string
	TunCIDRs []string
	// Config is the core config for this request; opaque to the manager.
	Config []byte
	// Interactive is a start the user asked for just now; only it may surface prompts.
	Interactive bool
}

var (
	ErrInvalidRequest   = errors.New("connection: invalid request")
	ErrLANWithoutAuth   = errors.New("connection: LAN access needs a username and a password")
	ErrPortBusy         = errors.New("connection: the listener port is busy")
	ErrProxyNeedsNoAuth = errors.New("connection: the system proxy cannot carry credentials")
	// ErrTunUnavailable means TUN cannot start. The caller asks the user; the manager does not fall back to a proxy.
	ErrTunUnavailable = errors.New("connection: TUN is unavailable")
	ErrUnsupported    = errors.New("connection: unsupported on this system")
	ErrSuperseded     = errors.New("connection: superseded by a newer request")
	ErrNeedsAuth      = errors.New("connection: the profile needs authorization")
	ErrKillSwitch     = errors.New("connection: the kill switch is not active")
	ErrBusy           = errors.New("connection: another operation is running")
)

// Validate checks the request before anything starts. Nothing in it touches the system.
func (r *Request) Validate() error {
	switch r.Mode {
	case ModeTun, ModeSystemProxy, ModeProxyOnly:
	default:
		return fmt.Errorf("%w: unknown mode %q", ErrInvalidRequest, r.Mode)
	}
	if r.Listener.Port == 0 {
		return fmt.Errorf("%w: no listener port", ErrInvalidRequest)
	}
	host := strings.TrimSpace(r.Listener.Host)
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return fmt.Errorf("%w: listener host must be an IP address", ErrInvalidRequest)
	}
	if !addr.IsLoopback() {
		if !r.Listener.AllowLAN {
			return fmt.Errorf("%w: listener %s is not loopback while LAN access is off", ErrInvalidRequest, addr)
		}
		// Throne's rule: a listener reachable from the LAN never runs without a password.
		if r.Listener.Username == "" || r.Listener.Password == "" {
			return ErrLANWithoutAuth
		}
	}
	if r.Listener.AllowLAN && (r.Listener.Username == "" || r.Listener.Password == "") {
		return ErrLANWithoutAuth
	}
	if r.Mode == ModeSystemProxy && (r.Listener.Username != "" || r.Listener.Password != "") {
		// WinINet, GNOME and macOS proxy settings hold no credentials: every app would fail authentication.
		return ErrProxyNeedsNoAuth
	}
	if r.Mode == ModeTun || r.KillSwitch {
		if len(r.TunName) > 15 || strings.ContainsAny(r.TunName, " /\\\x00") {
			return fmt.Errorf("%w: invalid tun name", ErrInvalidRequest)
		}
	}
	if r.Mode == ModeTun && r.TunName == "" {
		return fmt.Errorf("%w: TUN without an interface name", ErrInvalidRequest)
	}
	for _, cidr := range r.TunCIDRs {
		if _, err := netip.ParsePrefix(strings.TrimSpace(cidr)); err != nil {
			return fmt.Errorf("%w: invalid tun address", ErrInvalidRequest)
		}
	}
	return nil
}

// proxyHost is where the system proxy points: always loopback, even for a listener bound to every interface.
func (l Listener) proxyHost() string {
	addr, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(l.Host), "[]"))
	if err == nil && addr.IsLoopback() {
		return addr.String()
	}
	if err == nil && addr.Is6() && !addr.Is4In6() {
		return "::1"
	}
	return "127.0.0.1"
}
