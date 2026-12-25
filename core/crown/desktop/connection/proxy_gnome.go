package connection

import (
	"context"
	"strconv"
	"strings"
)

// GnomeProxy drives org.gnome.system.proxy through gsettings. Values are kept in GVariant text, which `gsettings get`
// prints and `gsettings set` accepts, so a restore writes back exactly what was read.
type GnomeProxy struct {
	Runner Runner
	Tool   string // gsettings
}

var gnomeKeys = []string{
	"org.gnome.system.proxy mode",
	"org.gnome.system.proxy.http host",
	"org.gnome.system.proxy.http port",
	"org.gnome.system.proxy.https host",
	"org.gnome.system.proxy.https port",
	"org.gnome.system.proxy.socks host",
	"org.gnome.system.proxy.socks port",
}

func (g *GnomeProxy) tool() string {
	if g.Tool == "" {
		return "gsettings"
	}
	return g.Tool
}

func (g *GnomeProxy) Read(ctx context.Context) (Settings, error) {
	out := Settings{}
	for _, key := range gnomeKeys {
		schema, name, _ := strings.Cut(key, " ")
		value, err := g.Runner.Run(ctx, g.tool(), "get", schema, name)
		if err != nil {
			return nil, err
		}
		out[key] = strings.TrimSpace(value)
	}
	return out, nil
}

func gvariantString(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func (g *GnomeProxy) Desired(_ Settings, host string, port uint16) Settings {
	p := strconv.Itoa(int(port))
	h := gvariantString(host)
	return Settings{
		"org.gnome.system.proxy.http host":  h,
		"org.gnome.system.proxy.http port":  p,
		"org.gnome.system.proxy.https host": h,
		"org.gnome.system.proxy.https port": p,
		"org.gnome.system.proxy.socks host": h,
		"org.gnome.system.proxy.socks port": p,
		"org.gnome.system.proxy mode":       "'manual'",
	}
}

func (g *GnomeProxy) Write(ctx context.Context, values Settings, remove []string) error {
	// Mode last when switching on, first when switching off: apps never see "manual" with half-written hosts.
	var keys []string
	if mode, ok := values["org.gnome.system.proxy mode"]; ok && mode != "'manual'" {
		keys = append(keys, "org.gnome.system.proxy mode")
	}
	for _, key := range gnomeKeys {
		if _, ok := values[key]; ok && key != "org.gnome.system.proxy mode" {
			keys = append(keys, key)
		}
	}
	if mode, ok := values["org.gnome.system.proxy mode"]; ok && mode == "'manual'" {
		keys = append(keys, "org.gnome.system.proxy mode")
	}
	for _, key := range keys {
		schema, name, _ := strings.Cut(key, " ")
		if _, err := g.Runner.Run(ctx, g.tool(), "set", schema, name, values[key]); err != nil {
			return err
		}
	}
	for _, key := range remove {
		schema, name, _ := strings.Cut(key, " ")
		if _, err := g.Runner.Run(ctx, g.tool(), "reset", schema, name); err != nil {
			return err
		}
	}
	return nil
}
