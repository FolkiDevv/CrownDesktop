package launchplan

import (
	"strings"
	"unicode"
)

// Server is a profile this package can build as the selected server. Only the types of this package implement it:
// the set of buildable types is the registry's, not the caller's.
type Server interface {
	// TypeID is the registry row (a Qt ID) the server belongs to.
	TypeID() string
	// build checks every field and returns the outbound tagged proxy. A field the type cannot honour is an Error,
	// never a field left out.
	build(localPort uint16) (any, error)
}

// Settings are the parts of the settings a «Только прокси» plan reads.
type Settings struct {
	// LocalPort is the port of the mixed listener on 127.0.0.1; the caller picks it.
	LocalPort uint16
	// Stats lets QueryStats count traffic: the core registers its traffic manager only with a Clash API or an API
	// service. The plan adds a Clash API without external_controller, which opens no port. The core must be built
	// with with_clash_api (script/build_go.sh, script/build_android.sh); without it CheckConfig refuses the plan.
	Stats bool
}

// Plan builds the «Только прокси» plan of a server: a mixed listener on 127.0.0.1, the server as the only outbound
// and the route's final.
func Plan(server Server, settings Settings) ([]byte, error) {
	return assemble(server, settings, CanLaunch)
}

// Checked builds the plan of a server whose generator is ported, whether its launch is approved or not: the types
// with LaunchChecked as well as LaunchGo, and a chain with every server it depends on. It is for CheckConfig, the
// comparison with the Qt generator and a live check in a test VM. The launch and the transfer of records go by
// CanLaunch and Plan, which still refuse a LaunchChecked type with CodeNotPorted.
func Checked(server Server, settings Settings) ([]byte, error) {
	return assemble(server, settings, CanCheck)
}

// assemble builds the plan; gate decides which types may be in it: the selected one and every dependency.
func assemble(server Server, settings Settings, gate func(string) error) ([]byte, error) {
	if server == nil {
		return nil, refuse(CodeUnknownType, "type", "no server")
	}
	if settings.LocalPort == 0 {
		return nil, refuse(CodeLocalPort, "listen_port", "required")
	}
	if err := gate(server.TypeID()); err != nil {
		return nil, err
	}
	outbounds, endpoints, err := selected(server, settings.LocalPort, gate)
	if err != nil {
		return nil, err
	}
	plan := proxyOnlyConfig(outbounds, endpoints, settings.LocalPort)
	if settings.Stats {
		plan.Experimental = &experimentalSection{ClashAPI: &clashAPI{}}
	}
	return plan.marshal()
}

// selected builds the selected server tagged proxy: a chain gives its hops, an endpoint goes to the endpoints.
func selected(server Server, localPort uint16, gate func(string) error) (outbounds, endpoints []any, err error) {
	if chain, ok := server.(ChainServer); ok {
		return chain.hops(localPort, gate)
	}
	proxy, err := server.build(localPort)
	if err != nil {
		return nil, nil, err
	}
	if isEndpoint(server) {
		return nil, []any{proxy}, nil
	}
	return []any{proxy}, nil, nil
}

// ProxyOnly builds the «Только прокси» plan without the stats; see Plan.
func ProxyOnly(server Server, localPort uint16) ([]byte, error) {
	return Plan(server, Settings{LocalPort: localPort})
}

// checkEndpoint checks the server address and port and returns the address as the plan writes it.
func checkEndpoint(host string, port, localPort uint16) (string, error) {
	host = strings.TrimSpace(host)
	if err := checkHost(host); err != nil {
		return "", err
	}
	if port == 0 {
		return "", refuse(CodePort, "server_port", "required")
	}
	if isLocalListener(host, port, localPort) {
		return "", refuse(CodeLoop, "server", "the server is the plan's own listener")
	}
	return host, nil
}

// checkSecret bounds a password, user name or key from outside. required refuses an empty one.
func checkSecret(code Code, field, value string, required bool) error {
	if len(value) > maxSecret {
		return refuse(code, field, "longer than %d bytes", maxSecret)
	}
	if required && value == "" {
		return refuse(code, field, "required")
	}
	return nil
}

// checkUUID accepts the 8-4-4-4-12 hex form only. The core would turn any other text into a name-based UUID, which
// the server does not know, so a typo would fail at the first connection instead of here.
func checkUUID(field, value string) error {
	if value == "" {
		return refuse(CodeUser, field, "required")
	}
	if len(value) != 36 {
		return refuse(CodeUser, field, "not a UUID")
	}
	for i, c := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return refuse(CodeUser, field, "not a UUID")
			}
			continue
		}
		if !unicode.Is(unicode.ASCII_Hex_Digit, c) {
			return refuse(CodeUser, field, "not a UUID")
		}
	}
	return nil
}

// checkNetwork is the network field of the outbounds: both (empty), tcp or udp.
func checkNetwork(network string) error {
	switch network {
	case "", "tcp", "udp":
		return nil
	}
	return refuse(CodeOption, "network", "unknown network %q; use tcp or udp", network)
}

// oneOf refuses a value outside the list; the list names what the core knows.
func oneOf(field, value string, known ...string) error {
	for _, k := range known {
		if value == k {
			return nil
		}
	}
	return refuse(CodeOption, field, "unknown value %q; use one of %s", value, strings.Join(known, ", "))
}
