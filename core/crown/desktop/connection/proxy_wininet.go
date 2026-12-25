package connection

import (
	"context"
	"strconv"
	"strings"
)

// InternetSettings is HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings: ProxyEnable is a DWORD,
// the rest are strings. Notify announces a change to WinINet (INTERNET_OPTION_SETTINGS_CHANGED and REFRESH).
type InternetSettings interface {
	Get(name string) (value string, present bool, err error)
	Set(name, value string) error
	Delete(name string) error
	Notify() error
}

// WindowsProxy points the user's LAN settings at the listener, as Throne's SystemProxy_Apply does with the "http"
// format. Dial-up and VPN connectoids keep their own settings: see connection.md, "Ограничения".
type WindowsProxy struct {
	Settings InternetSettings
}

var windowsProxyKeys = []string{"ProxyEnable", "ProxyServer", "ProxyOverride"}

func (w *WindowsProxy) Read(context.Context) (Settings, error) {
	out := Settings{}
	for _, name := range windowsProxyKeys {
		value, present, err := w.Settings.Get(name)
		if err != nil {
			return nil, err
		}
		if present {
			out[name] = value
		}
	}
	return out, nil
}

func (w *WindowsProxy) Desired(current Settings, host string, port uint16) Settings {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	out := Settings{
		"ProxyEnable": "1",
		"ProxyServer": "http://" + host + ":" + strconv.Itoa(int(port)),
	}
	// Local addresses bypass the proxy; the user's own exceptions stay.
	override := current["ProxyOverride"]
	if !strings.Contains(strings.ToLower(override), "<local>") {
		if override != "" {
			override += ";"
		}
		out["ProxyOverride"] = override + "<local>"
	}
	return out
}

func (w *WindowsProxy) Write(_ context.Context, values Settings, remove []string) error {
	// ProxyEnable last when switching on, first when switching off.
	enable, hasEnable := values["ProxyEnable"]
	if hasEnable && enable != "1" {
		if err := w.Settings.Set("ProxyEnable", enable); err != nil {
			return err
		}
	}
	for _, name := range remove {
		if name == "ProxyEnable" {
			if err := w.Settings.Delete(name); err != nil {
				return err
			}
		}
	}
	for _, name := range windowsProxyKeys[1:] {
		if value, ok := values[name]; ok {
			if err := w.Settings.Set(name, value); err != nil {
				return err
			}
		}
	}
	for _, name := range remove {
		if name != "ProxyEnable" {
			if err := w.Settings.Delete(name); err != nil {
				return err
			}
		}
	}
	if hasEnable && enable == "1" {
		if err := w.Settings.Set("ProxyEnable", enable); err != nil {
			return err
		}
	}
	return w.Settings.Notify()
}

func dwordText(v uint64) string { return strconv.FormatUint(v, 10) }
