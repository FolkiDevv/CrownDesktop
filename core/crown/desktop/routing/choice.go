package routing

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ThroneCore/crown/keywords"
	"ThroneCore/crown/subscription"
)

// ChoiceKind is what the user chose in «Серверы».
type ChoiceKind int

const (
	// ChoiceAuto is «Авто»: Автовыбор сервера over every subscription.
	ChoiceAuto ChoiceKind = iota
	// ChoiceCountry is the best server of one subscription's country.
	ChoiceCountry
	// ChoiceServer is one server, by its record ID.
	ChoiceServer
)

// Choice is the server choice, stored as Qt stores it in CrownSettings "servers_choice": "auto",
// "country:<group>:<CC>" or "server:<id>".
type Choice struct {
	Kind   ChoiceKind
	Group  int64
	Code   string
	Server int64
}

// AutoChoice is «Авто».
func AutoChoice() Choice { return Choice{} }

// CountryChoice is the country code of subscription group.
func CountryChoice(group int64, code string) Choice {
	return Choice{Kind: ChoiceCountry, Group: group, Code: strings.ToUpper(code)}
}

// ServerChoice is one server.
func ServerChoice(id int64) Choice { return Choice{Kind: ChoiceServer, Server: id} }

// Encode is the stored text.
func (c Choice) Encode() string {
	switch c.Kind {
	case ChoiceCountry:
		return fmt.Sprintf("country:%d:%s", c.Group, c.Code)
	case ChoiceServer:
		return fmt.Sprintf("server:%d", c.Server)
	}
	return "auto"
}

// ParseChoice reads Encode's text; anything unreadable is «Авто», as Qt's Choice::Parse.
func ParseChoice(text string) Choice {
	parts := strings.Split(strings.TrimSpace(text), ":")
	switch {
	case len(parts) == 3 && parts[0] == "country":
		group, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || group < 0 || !isCountryCode(parts[2]) {
			return AutoChoice()
		}
		return CountryChoice(group, parts[2])
	case len(parts) == 2 && parts[0] == "server":
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || id <= 0 {
			return AutoChoice()
		}
		return ServerChoice(id)
	}
	return AutoChoice()
}

func isCountryCode(code string) bool {
	if len(code) != 2 {
		return false
	}
	for _, r := range strings.ToUpper(code) {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

// Server is one server of the catalog, as the list and the choice see it. It holds no secret.
type Server struct {
	ID    int64
	Group int64
	Name  string
	// Country is the ISO code the name tells (Qt's CountryFromName), "" when it tells none.
	Country string
	// Whitelist marks a «Сервер для БС»: its name holds a keyword of the Конфигурация проверок.
	Whitelist bool
	// Type is the launchplan registry row ("shadowsocks", "vless"...); "" when the record did not parse into one.
	Type string
	// Key is the fingerprint of the server's plan (subscription.Availability.Key): two servers with the same Key run
	// the same server. "" for an unavailable one; the managed selectors take a Key once.
	Key string
	// Reason and Detail say why an unavailable server cannot run (subscription reason codes); "" for one that can.
	Reason string
	Detail string
}

// Catalog is the servers of every subscription in their order, and the own servers («Мои серверы»), which have no
// subscription. Subscriptions and Own hold only servers whose plan launchplan builds now; Unavailable holds the other
// records of both, with their reason, so the list can show them and a choice of one is reported, never run.
type Catalog struct {
	Subscriptions []Server
	Own           []Server
	Unavailable   []Server
}

// CatalogOptions are what the catalog needs from outside the subscription state.
type CatalogOptions struct {
	// OwnGroup is the group of «Мои серверы»: its servers are not a subscription's. A group marked Own in the state
	// is one as well.
	OwnGroup int64
	// WLKeywords are checkconfig.Config.WLKeywords of the configuration in effect.
	WLKeywords []string
	// CountryOf tells the country of a server's name; nil tells none.
	CountryOf func(name string) string
}

// CatalogFrom builds the catalog from the subscription state, in the state's order. Each record is checked as it is
// read (subscription.Entry.Check): its raw text is parsed again and launchplan must build its plan, so a record of a
// type whose launch is not approved, with a rejected field, or changed on disk since it was parsed is unavailable
// whatever its stored fields say. The record IDs are those subscription.Reconcile keeps across updates, so a choice by
// ID survives a rename or a new key.
func CatalogFrom(state subscription.State, o CatalogOptions) Catalog {
	var c Catalog
	for _, g := range state.Groups {
		for _, r := range g.Records {
			name := r.Name
			if name == "" && r.Server != nil {
				name = r.Server.Name
			}
			a := r.Check()
			s := Server{ID: r.ID, Group: g.ID, Name: name, Type: a.Type, Key: a.Key, Reason: a.Reason, Detail: a.Detail,
				Whitelist: keywords.IsWhitelistServer(name, o.WLKeywords)}
			if o.CountryOf != nil {
				s.Country = strings.ToUpper(o.CountryOf(name))
			}
			switch {
			case !a.Available():
				if s.Reason == "" {
					s.Reason = subscription.ReasonMalformed
				}
				c.Unavailable = append(c.Unavailable, s)
			case g.Own || g.ID == o.OwnGroup:
				c.Own = append(c.Own, s)
			default:
				c.Subscriptions = append(c.Subscriptions, s)
			}
		}
	}
	return c
}

// Find returns a server that can run, by ID.
func (c Catalog) Find(id int64) (Server, bool) {
	for _, list := range [][]Server{c.Subscriptions, c.Own} {
		if i := slices.IndexFunc(list, func(s Server) bool { return s.ID == id }); i >= 0 {
			return list[i], true
		}
	}
	return Server{}, false
}

// FindUnavailable returns a server that is listed but cannot run, by ID, with its reason.
func (c Catalog) FindUnavailable(id int64) (Server, bool) {
	if i := slices.IndexFunc(c.Unavailable, func(s Server) bool { return s.ID == id }); i >= 0 {
		return c.Unavailable[i], true
	}
	return Server{}, false
}

// Country returns the servers of one subscription's country, in order.
func (c Catalog) Country(group int64, code string) []Server {
	var out []Server
	for _, s := range c.Subscriptions {
		if s.Group == group && s.Country != "" && s.Country == strings.ToUpper(code) {
			out = append(out, s)
		}
	}
	return out
}

// LossReason says why the stored choice does not run as stored.
type LossReason string

const (
	// LossNone: the choice runs as stored.
	LossNone LossReason = ""
	// LossServerGone: the chosen server left its subscription; «Авто» runs until the user chooses again or the
	// server comes back under its ID.
	LossServerGone LossReason = "server-gone"
	// LossServerUnavailable: the chosen server is still listed but cannot run now (its type's launch is not approved,
	// it came back with a refused option, it is a placeholder). «Авто» runs, as for a gone server; the server is chosen
	// again once it can run under its ID.
	LossServerUnavailable LossReason = "server-unavailable"
	// LossCountryEmpty: no server of the chosen country is left; nothing runs until the user chooses again.
	LossCountryEmpty LossReason = "country-empty"
)

// Resolved is the choice in effect: what runs for the stored choice.
type Resolved struct {
	Stored    Choice
	Effective Choice
	Lost      LossReason
}

// Resolve applies the agreed rule for a choice whose servers left (Qt ServerChoice::current, #301 SelectionLost):
// the stored choice is never rewritten, so a server that comes back under its ID is chosen again; a gone server reads
// as «Авто» and the loss is reported for the UI to tell; an empty country runs nothing (no silent move to another
// country, never «Напрямую»).
func Resolve(stored Choice, c Catalog) Resolved {
	r := Resolved{Stored: stored, Effective: stored}
	switch stored.Kind {
	case ChoiceServer:
		if _, ok := c.Find(stored.Server); !ok {
			r.Effective, r.Lost = AutoChoice(), LossServerGone
			if _, listed := c.FindUnavailable(stored.Server); listed {
				r.Lost = LossServerUnavailable
			}
		}
	case ChoiceCountry:
		if len(c.Country(stored.Group, stored.Code)) == 0 {
			r.Lost = LossCountryEmpty
		}
	}
	return r
}
