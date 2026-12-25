package launchplan

import (
	"strings"
	"time"
)

// AnyTLSServer is an AnyTLS profile (include/configs/outbounds/anyTLS.h). TLS is required: the protocol runs inside
// it. Its row is LaunchChecked: Checked builds it, Plan and CanLaunch do not yet.
type AnyTLSServer struct {
	Host     string
	Port     uint16
	Password string
	// IdleSessionCheckInterval and IdleSessionTimeout are durations such as "30s"; empty is the core's default.
	IdleSessionCheckInterval string
	IdleSessionTimeout       string
	// MinIdleSession is the number of idle sessions kept open; 0 is the core's default.
	MinIdleSession int
	TLS            *TLS
}

type anyTLSOutbound struct {
	Type                     string      `json:"type"`
	Tag                      string      `json:"tag"`
	Server                   string      `json:"server"`
	ServerPort               uint16      `json:"server_port"`
	Password                 string      `json:"password,omitempty"`
	IdleSessionCheckInterval string      `json:"idle_session_check_interval,omitempty"`
	IdleSessionTimeout       string      `json:"idle_session_timeout,omitempty"`
	MinIdleSession           int         `json:"min_idle_session,omitempty"`
	TLS                      *tlsOptions `json:"tls"`
}

// TypeID is the registry row of the server.
func (AnyTLSServer) TypeID() string { return "anytls" }

// build is anyTLS::Build. tcp_fast_open, which Qt removes because the core refuses it, is never written here.
func (s AnyTLSServer) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	if err := checkSecret(CodePassword, "password", s.Password, true); err != nil {
		return nil, err
	}
	if err := checkDuration("idle_session_check_interval", s.IdleSessionCheckInterval); err != nil {
		return nil, err
	}
	if err := checkDuration("idle_session_timeout", s.IdleSessionTimeout); err != nil {
		return nil, err
	}
	if s.MinIdleSession < 0 {
		return nil, refuse(CodeOption, "min_idle_session", "a negative number of sessions")
	}
	if s.TLS == nil {
		return nil, refuse(CodeConflict, "tls", "AnyTLS runs inside TLS")
	}
	tls, err := s.TLS.build(tlsTCP)
	if err != nil {
		return nil, err
	}
	return anyTLSOutbound{Type: "anytls", Tag: tagProxy, Server: host, ServerPort: s.Port, Password: s.Password,
		IdleSessionCheckInterval: s.IdleSessionCheckInterval, IdleSessionTimeout: s.IdleSessionTimeout,
		MinIdleSession: s.MinIdleSession, TLS: tls}, nil
}

// SSHServer is an SSH profile (include/configs/outbounds/ssh.h). The private key comes inline, in PEM; a key file
// path (private_key_path of Qt) is not built: the plan never makes the core read a file named by a record. Its row
// is LaunchChecked: Checked builds it, Plan and CanLaunch do not yet.
type SSHServer struct {
	Host     string
	Port     uint16
	User     string
	Password string
	// PrivateKey is a PEM private key; PrivateKeyPassphrase opens an encrypted one.
	PrivateKey           string
	PrivateKeyPassphrase string
	// HostKeys are the accepted server keys in authorized_keys form. Without them the core accepts any key, as Qt
	// does (Qt marks the profile weak).
	HostKeys          []string
	HostKeyAlgorithms []string
	ClientVersion     string
}

type sshOutbound struct {
	Type                 string   `json:"type"`
	Tag                  string   `json:"tag"`
	Server               string   `json:"server"`
	ServerPort           uint16   `json:"server_port"`
	User                 string   `json:"user,omitempty"`
	Password             string   `json:"password,omitempty"`
	PrivateKey           string   `json:"private_key,omitempty"`
	PrivateKeyPassphrase string   `json:"private_key_passphrase,omitempty"`
	HostKey              []string `json:"host_key,omitempty"`
	HostKeyAlgorithms    []string `json:"host_key_algorithms,omitempty"`
	ClientVersion        string   `json:"client_version,omitempty"`
}

// TypeID is the registry row of the server.
func (SSHServer) TypeID() string { return "ssh" }

// build is ssh::Build without private_key_path.
func (s SSHServer) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	if err := checkSecret(CodeUser, "user", s.User, false); err != nil {
		return nil, err
	}
	if strings.ContainsFunc(s.User, isSpaceOrControl) {
		return nil, refuse(CodeUser, "user", "a user name with spaces or control characters")
	}
	if err := checkSecret(CodePassword, "password", s.Password, false); err != nil {
		return nil, err
	}
	if len(s.PrivateKey) > maxKey {
		return nil, refuse(CodePassword, "private_key", "longer than %d bytes", maxKey)
	}
	if s.PrivateKey != "" && !strings.Contains(s.PrivateKey, "PRIVATE KEY") {
		return nil, refuse(CodeOption, "private_key", "not a PEM private key; a key file path is not read")
	}
	if err := checkSecret(CodePassword, "private_key_passphrase", s.PrivateKeyPassphrase, false); err != nil {
		return nil, err
	}
	if s.PrivateKeyPassphrase != "" && s.PrivateKey == "" {
		return nil, refuse(CodeConflict, "private_key_passphrase", "a passphrase without a private key")
	}
	if s.Password == "" && s.PrivateKey == "" {
		return nil, refuse(CodePassword, "password", "neither a password nor a private key")
	}
	hostKeys, err := nonBlankItems("host_key", s.HostKeys)
	if err != nil {
		return nil, err
	}
	algorithms, err := nonBlankItems("host_key_algorithms", s.HostKeyAlgorithms)
	if err != nil {
		return nil, err
	}
	if s.ClientVersion != "" && (!strings.HasPrefix(s.ClientVersion, "SSH-2.0-") || len(s.ClientVersion) > 255 ||
		strings.ContainsFunc(s.ClientVersion, isSpaceOrControl)) {
		return nil, refuse(CodeOption, "client_version", "not an SSH-2.0- identification string")
	}
	return sshOutbound{Type: "ssh", Tag: tagProxy, Server: host, ServerPort: s.Port, User: s.User, Password: s.Password,
		PrivateKey: s.PrivateKey, PrivateKeyPassphrase: s.PrivateKeyPassphrase, HostKey: hostKeys,
		HostKeyAlgorithms: algorithms, ClientVersion: s.ClientVersion}, nil
}

// maxKey bounds a PEM key or a host key list item: an RSA 16384 key in PEM is under 13 KiB.
const maxKey = 16 << 10

// nonBlankItems is sshNonBlankItems of Qt: trimmed items, blank ones dropped. An item with a line break is refused:
// it would be two items to the core.
func nonBlankItems(field string, items []string) ([]string, error) {
	var out []string
	for i, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if len(item) > maxKey || strings.ContainsAny(item, "\r\n\x00") {
			return nil, refuse(CodeOption, field, "item %d is not one line", i+1)
		}
		out = append(out, item)
	}
	return out, nil
}

// checkDuration accepts an empty value or a positive duration the core reads, such as "30s".
func checkDuration(field, value string) error {
	if value == "" {
		return nil
	}
	if d, err := time.ParseDuration(value); err != nil || d <= 0 {
		return refuse(CodeOption, field, "not a positive duration")
	}
	return nil
}
