package launchplan

import (
	"encoding/base64"
	"strings"
	"unicode/utf8"
)

// OTPPlaceholder is Qt's case-sensitive kOtpPlaceholder.
const OTPPlaceholder = "{otp}"

// OpenVPNAuth is the sign-in part of an existing TLS profile with a verified local OTP link.
// It cannot build a Server. The rest of the endpoint still needs its own validation and generator.
type OpenVPNAuth struct {
	Username            string `json:"username"`
	Password            string `json:"password"`
	AuthRetry           string `json:"auth_retry"`
	StaticChallenge     string `json:"static_challenge"`
	StaticChallengeEcho bool   `json:"static_challenge_echo"`
}

// OpenVPNAuthFields is the sign-in fragment of sing-box's openvpn-client endpoint.
// Its JSON can contain credentials and must be treated like the rest of the plan.
type OpenVPNAuthFields struct {
	Username            string `json:"username,omitempty"`
	Password            string `json:"password,omitempty"`
	AuthRetry           string `json:"auth_retry,omitempty"`
	StaticChallenge     string `json:"static_challenge,omitempty"`
	StaticChallengeEcho bool   `json:"static_challenge_echo,omitempty"`
	AuthNoCache         bool   `json:"auth_nocache,omitempty"`
	QueryCredentials    bool   `json:"query_credentials,omitempty"`
}

func (OpenVPNAuth) String() string           { return "OpenVPNAuth{[redacted]}" }
func (a OpenVPNAuth) GoString() string       { return a.String() }
func (OpenVPNAuthFields) String() string     { return "OpenVPNAuthFields{[redacted]}" }
func (f OpenVPNAuthFields) GoString() string { return f.String() }

func (a OpenVPNAuth) validate() error {
	for _, field := range []struct{ name, value string }{
		{"username", a.Username}, {"password", a.Password}, {"static_challenge", a.StaticChallenge},
	} {
		if err := checkSecret(CodePassword, field.name, field.value, false); err != nil {
			return err
		}
		if !utf8.ValidString(field.value) || strings.ContainsRune(field.value, 0) {
			return refuse(CodePassword, field.name, "invalid UTF-8 or embedded NUL")
		}
	}
	switch a.AuthRetry {
	case "", "none", "nointeract", "interact":
		return nil
	}
	return refuse(CodeOption, "auth_retry", "unknown retry mode")
}

// LiveFields follows openvpn::Build. A baked-in code would be replayed on reconnect.
func (a OpenVPNAuth) LiveFields() (OpenVPNAuthFields, error) {
	if err := a.validate(); err != nil {
		return OpenVPNAuthFields{}, err
	}
	f := OpenVPNAuthFields{
		Username: a.Username, Password: a.Password, AuthRetry: a.AuthRetry,
		StaticChallenge: a.StaticChallenge, StaticChallengeEcho: a.StaticChallengeEcho,
	}
	if strings.Contains(a.Username, OTPPlaceholder) || strings.Contains(a.Password, OTPPlaceholder) {
		f.QueryCredentials = true
		f.Password = ""
		// With a static challenge even a prefilled username makes the core ask only for a secret.
		if a.StaticChallenge != "" || strings.Contains(a.Username, OTPPlaceholder) {
			f.Username = ""
		}
	}
	if f.QueryCredentials || a.StaticChallenge != "" {
		f.AuthNoCache = true
		if f.AuthRetry == "" {
			f.AuthRetry = "interact"
		}
	}
	return f, nil
}

// TestFields is only for a one-shot test box without a prompt handler. It never acquires
// a code. Migration checks, exports and live plans must never call it.
func (a OpenVPNAuth) TestFields(code string) (OpenVPNAuthFields, error) {
	if err := a.validate(); err != nil {
		return OpenVPNAuthFields{}, err
	}
	if len(code) < 4 || len(code) > 10 || strings.Trim(code, "0123456789") != "" {
		return OpenVPNAuthFields{}, refuse(CodePassword, "otp", "expected 4 to 10 digits")
	}
	f := OpenVPNAuthFields{
		Username:  strings.ReplaceAll(a.Username, OTPPlaceholder, code),
		Password:  strings.ReplaceAll(a.Password, OTPPlaceholder, code),
		AuthRetry: a.AuthRetry,
	}
	if a.StaticChallenge != "" {
		f.Password = "SCRV1:" + base64.StdEncoding.EncodeToString([]byte(f.Password)) +
			":" + base64.StdEncoding.EncodeToString([]byte(code))
	}
	return f, nil
}
