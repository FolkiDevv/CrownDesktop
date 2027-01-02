package catalog

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"

	"ThroneCore/crown/desktop/routing"
	services "ThroneCore/crown/routing"
)

// Do not return input or decoder/SQL diagnostics. They can contain private
// settings, paths and subscription data.
var (
	ErrSettings = errors.New("catalog: invalid routing preferences in crown.json")
	ErrSnapshot = errors.New("catalog: inconsistent desktop snapshot")
)

type preferences struct {
	Method string `json:"connection_method"`
	// Qt's ServerChoice::SettingsKey is singular.
	Choice    string                          `json:"server_choice"`
	Mode      routing.Mode                    `json:"traffic_mode"`
	Smart     int32                           `json:"managed_route_smart"`
	Whitelist int32                           `json:"managed_route_whitelist"`
	Group     int32                           `json:"managed_group"`
	Profiles  map[string]routing.ManagedEntry `json:"managed_profiles"`
	Services  []string                        `json:"routing_service_choices"`
	Own       []routing.OwnRule               `json:"routing_own_rules"`
}

var (
	serviceID   = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,31}$")
	domainLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
)

// A saved domain is already canonical ASCII. Do not repair a damaged rule
// or silently remove one: either might send the affected traffic elsewhere.
func domain(s string) bool {
	if len(s) > 253 {
		return false
	}
	for {
		head, tail, more := strings.Cut(s, ".")
		if !domainLabel.MatchString(head) {
			return false
		}
		if !more {
			return strings.Trim(head, "0123456789") != ""
		}
		s = tail
	}
}

// Paths may have been stored on another OS. Validate the spelling Qt
// persists, independently of the OS of the current reader.
func program(s string) bool {
	if len(s) < 2 || s != strings.TrimSpace(s) || strings.HasSuffix(s, "/") || strings.HasSuffix(s, "\\") {
		return false
	}
	size := 0
	for _, r := range s {
		size += utf16.RuneLen(r)
		if size > 32767 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	if s[0] == '/' {
		return true
	}
	drive := len(s) > 3 && s[0] < 128 && unicode.IsLetter(rune(s[0])) && s[1:3] == ":\\"
	return (drive || strings.HasPrefix(s, "\\\\")) && !strings.Contains(s, "/")
}

func validDirection(d services.Direction) bool { return d == services.Direct || d == services.VPN }

func readPreferences(raw []byte) (preferences, routing.State, error) {
	var p preferences
	if raw != nil {
		data := bytes.TrimSpace(raw)
		// json/v2 rejects duplicate keys, including escaped and nested keys,
		// and matches only the exact Qt spelling of a setting.
		if len(data) == 0 || data[0] != '{' || json.Unmarshal(data, &p) != nil {
			return preferences{}, routing.State{}, ErrSettings
		}
	}
	choice := routing.ParseChoice(p.Choice)
	if (choice.Kind == routing.ChoiceAuto && p.Choice != "" && p.Choice != "auto") ||
		(choice.Kind == routing.ChoiceCountry && codes[choice.Code] == "") ||
		choice.Server > 1<<31-1 || choice.Group > 1<<31-1 ||
		(p.Mode != "" && !p.Mode.Selectable() && p.Mode != routing.ModeCustom) ||
		len(p.Own) > routing.MaxOwnRules {
		return preferences{}, routing.State{}, ErrSettings
	}
	state := routing.State{Version: 1, Choice: choice.Encode(), Mode: p.Mode, Own: p.Own}
	if len(p.Services) > 0 {
		state.Choices = make(map[string]services.Direction, len(p.Services))
	}
	for _, entry := range p.Services {
		id, dir, _ := strings.Cut(entry, ":")
		d := services.Direction(dir)
		if !serviceID.MatchString(id) || !validDirection(d) {
			return preferences{}, routing.State{}, ErrSettings
		}
		state.Choices[id] = d // Qt uses the last occurrence.
	}
	for _, r := range state.Own {
		if !validDirection(r.Direction) || !(r.Kind == routing.OwnProgram && program(r.Value) || r.Kind == routing.OwnDomain && domain(r.Value)) {
			return preferences{}, routing.State{}, ErrSettings
		}
	}
	return p, state, nil
}
