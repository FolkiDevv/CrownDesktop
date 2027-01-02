//go:build linux && !android && (amd64 || arm64)

package shortcuts

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

func desktopBackend() string {
	// As in Qt, do not claim a session-wide shortcut via XWayland.
	kind := os.Getenv("XDG_SESSION_TYPE")
	if kind == "wayland" || kind == "" && os.Getenv("WAYLAND_DISPLAY") != "" {
		if slices.Contains(strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":"), "KDE") {
			address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
			if strings.HasPrefix(address, "unix:") && !strings.Contains(address, ";") {
				return "kde"
			}
		}
		return ""
	}
	if kind == "" || kind == "x11" {
		display := os.Getenv("DISPLAY")
		if strings.HasPrefix(display, ":") || strings.HasPrefix(display, "unix:") {
			return "x11"
		}
	}
	return ""
}

// Supported checks session prerequisites without opening a display or bus.
func Supported() bool { return desktopBackend() != "" }

func openBackend() (backend, error) {
	switch desktopBackend() {
	case "kde":
		return openKDE()
	case "x11":
		return openX11()
	}
	return nil, ErrUnsupported
}

const (
	kdeService   = "org.kde.kglobalaccel"
	kdeInterface = "org.kde.kglobalaccel.Component"
	kdeComponent = "crown_simple"
	kdePath      = "/component/" + kdeComponent
)

type kdeBackend struct {
	conn       *dbus.Conn
	owner      string
	signals    chan *dbus.Signal
	registered []Action
}

func openKDE() (backend, error) {
	// Use the existing local session only, with no dbus-launch or service activation.
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if !strings.HasPrefix(address, "unix:") || strings.Contains(address, ";") {
		return nil, ErrUnsupported
	}
	conn, err := dbus.Connect(address)
	if err != nil {
		return nil, ErrUnsupported
	}
	k := &kdeBackend{conn: conn, signals: make(chan *dbus.Signal, 8)}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn.Signal(k.signals)
	if conn.AddMatchSignalContext(ctx, dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, kdeService)) != nil ||
		conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, kdeService).Store(&k.owner) != nil ||
		conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(k.owner), dbus.WithMatchObjectPath(kdePath),
			dbus.WithMatchInterface(kdeInterface), dbus.WithMatchMember("globalShortcutPressed")) != nil {
		conn.Close()
		return nil, ErrUnsupported
	}
	return k, nil
}

func (k *kdeBackend) call(method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return k.conn.Object(k.owner, "/kglobalaccel").CallWithContext(ctx, "org.kde.KGlobalAccel."+method, dbus.FlagNoAutoStart, args...)
}

// A KGlobalAccel key is a structure containing an array of four Qt codes.
type kdeKey struct{ Keys []int32 }

func (k *kdeBackend) register(a Action, c chord) error {
	key := kdeKey{[]int32{c.mods | c.key, 0, 0, 0}}
	var available bool
	if k.call("globalShortcutAvailable", key, kdeComponent).Store(&available) != nil {
		return ErrUnsupported
	}
	if !available {
		return ErrConflict
	}
	id := []string{kdeComponent, string(a), "Crown", string(a)}
	const presentNoAutoload = uint32(2 | 4)
	var granted []kdeKey
	if k.call("doRegister", id).Err != nil ||
		k.call("setShortcutKeys", id, []kdeKey{key}, presentNoAutoload).Store(&granted) != nil {
		k.call("unregister", kdeComponent, string(a))
		return ErrUnsupported
	}
	if len(granted) != 1 || !slices.Equal(granted[0].Keys, key.Keys) {
		k.call("unregister", kdeComponent, string(a))
		return ErrConflict
	}
	k.registered = append(k.registered, a)
	return nil
}

func (k *kdeBackend) next(ctx context.Context) (Action, bool) {
	for {
		select {
		case <-ctx.Done():
			return "", false
		case s, ok := <-k.signals:
			if !ok || (s.Sender == "org.freedesktop.DBus" && s.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(s.Body) > 0 && s.Body[0] == kdeService) {
				return "", false
			}
			if s.Sender == k.owner && s.Path == kdePath && s.Name == kdeInterface+".globalShortcutPressed" && len(s.Body) >= 2 && s.Body[0] == kdeComponent {
				name, _ := s.Body[1].(string)
				return Action(name), true
			}
		}
	}
}

func (k *kdeBackend) close() {
	for _, a := range k.registered {
		k.call("unregister", kdeComponent, string(a))
	}
	k.conn.Close()
}
