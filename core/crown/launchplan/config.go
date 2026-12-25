package launchplan

import (
	"bytes"
	"encoding/json"
	"net/netip"
)

// The tags of the Qt generator (include/configs/generate_internal.h), so logs and the stats read the same.
const (
	tagProxy   = "proxy"
	tagMixedIn = "mixed-in"
	tagDNS     = "dns-local"
)

// The listener of every plan: the loopback address only, never every interface.
var loopbackListener = netip.MustParseAddr("127.0.0.1")

// The sing-box configuration, as far as the plans of this package fill it. Field names are sing-box's.
type config struct {
	Log       logSection `json:"log"`
	DNS       dnsSection `json:"dns"`
	Inbounds  []inbound  `json:"inbounds"`
	Outbounds []any      `json:"outbounds,omitempty"`
	// Endpoints are the VPN endpoints (WireGuard); the route reaches them by their tag, as it does an outbound.
	Endpoints []any        `json:"endpoints,omitempty"`
	Route     routeSection `json:"route"`
	// Experimental is only the stats switch of Settings.Stats.
	Experimental *experimentalSection `json:"experimental,omitempty"`
}

type experimentalSection struct {
	ClashAPI *clashAPI `json:"clash_api,omitempty"`
}

// clashAPI without external_controller: the traffic manager for QueryStats, no listener, no files.
type clashAPI struct{}

type logSection struct {
	Level string `json:"level"`
}

type dnsSection struct {
	Servers []dnsServer `json:"servers"`
	Final   string      `json:"final"`
}

type dnsServer struct {
	Type string `json:"type"`
	Tag  string `json:"tag"`
}

type inbound struct {
	Type       string `json:"type"`
	Tag        string `json:"tag"`
	Listen     string `json:"listen"`
	ListenPort uint16 `json:"listen_port"`
}

type outbound struct {
	Type       string `json:"type"`
	Tag        string `json:"tag"`
	Server     string `json:"server"`
	ServerPort uint16 `json:"server_port"`
	Method     string `json:"method,omitempty"`
	Password   string `json:"password,omitempty"`
}

type resolver struct {
	Server string `json:"server"`
}

type routeSection struct {
	Final                 string   `json:"final"`
	DefaultDomainResolver resolver `json:"default_domain_resolver"`
}

// proxyOnlyConfig is «Только прокси» without TUN and system proxy: one mixed listener on 127.0.0.1, the selected
// server as the only outbound and the final. There is no direct outbound, so nothing can leave around the server.
// The system resolver only resolves the server's own host name; the client's names go to the server unresolved.
func proxyOnlyConfig(outbounds, endpoints []any, localPort uint16) config {
	return config{
		Log: logSection{Level: "info"}, // log_level of SettingsValues.h
		DNS: dnsSection{
			Servers: []dnsServer{{Type: "local", Tag: tagDNS}},
			Final:   tagDNS,
		},
		Inbounds: []inbound{{
			Type:       "mixed",
			Tag:        tagMixedIn,
			Listen:     loopbackListener.String(),
			ListenPort: localPort,
		}},
		Outbounds: outbounds,
		Endpoints: endpoints,
		Route: routeSection{
			Final:                 tagProxy,
			DefaultDomainResolver: resolver{Server: tagDNS},
		},
	}
}

// marshal writes the configuration as compact JSON, without HTML escapes: a password keeps its <, > and &.
func (c config) marshal() ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(c); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}
