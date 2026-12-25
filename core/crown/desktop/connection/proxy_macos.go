package connection

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// MacProxy drives networksetup for every enabled network service. A key is "<service>\x00<kind>" and its value is
// "<on|off> <host> <port>".
type MacProxy struct {
	Runner Runner
	Tool   string // /usr/sbin/networksetup
}

var macKinds = []struct{ kind, get, set, state string }{
	{"web", "-getwebproxy", "-setwebproxy", "-setwebproxystate"},
	{"secureweb", "-getsecurewebproxy", "-setsecurewebproxy", "-setsecurewebproxystate"},
	{"socks", "-getsocksfirewallproxy", "-setsocksfirewallproxy", "-setsocksfirewallproxystate"},
}

func (m *MacProxy) tool() string {
	if m.Tool == "" {
		return "/usr/sbin/networksetup"
	}
	return m.Tool
}

func (m *MacProxy) services(ctx context.Context) ([]string, error) {
	out, err := m.Runner.Run(ctx, m.tool(), "-listallnetworkservices")
	if err != nil {
		return nil, err
	}
	var services []string
	for i, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		// The first line is a notice; "*" marks a disabled service.
		if i == 0 || line == "" || strings.HasPrefix(line, "*") {
			continue
		}
		services = append(services, line)
	}
	return services, nil
}

func parseMacProxy(out string) (string, error) {
	fields := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok {
			fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	enabled, ok := fields["Enabled"]
	if !ok {
		return "", fmt.Errorf("unexpected networksetup output")
	}
	state := "off"
	if enabled == "Yes" {
		state = "on"
	}
	host := fields["Server"]
	if host == "" {
		host = "-"
	}
	port := fields["Port"]
	if port == "" {
		port = "0"
	}
	return state + " " + host + " " + port, nil
}

func (m *MacProxy) Read(ctx context.Context) (Settings, error) {
	services, err := m.services(ctx)
	if err != nil {
		return nil, err
	}
	out := Settings{}
	for _, service := range services {
		for _, k := range macKinds {
			text, err := m.Runner.Run(ctx, m.tool(), k.get, service)
			if err != nil {
				return nil, err
			}
			value, err := parseMacProxy(text)
			if err != nil {
				return nil, err
			}
			out[service+"\x00"+k.kind] = value
		}
	}
	return out, nil
}

func (m *MacProxy) Desired(current Settings, host string, port uint16) Settings {
	out := Settings{}
	value := "on " + host + " " + strconv.Itoa(int(port))
	for key := range current {
		out[key] = value
	}
	return out
}

func (m *MacProxy) Write(ctx context.Context, values Settings, remove []string) error {
	for key, value := range values {
		service, kind, _ := strings.Cut(key, "\x00")
		parts := strings.Fields(value)
		if len(parts) != 3 {
			return fmt.Errorf("invalid proxy value for %s", kind)
		}
		for _, k := range macKinds {
			if k.kind != kind {
				continue
			}
			if parts[1] != "-" && parts[2] != "0" {
				if _, err := m.Runner.Run(ctx, m.tool(), k.set, service, parts[1], parts[2]); err != nil {
					return err
				}
			}
			if _, err := m.Runner.Run(ctx, m.tool(), k.state, service, parts[0]); err != nil {
				return err
			}
		}
	}
	for _, key := range remove {
		service, kind, _ := strings.Cut(key, "\x00")
		for _, k := range macKinds {
			if k.kind == kind {
				if _, err := m.Runner.Run(ctx, m.tool(), k.state, service, "off"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
