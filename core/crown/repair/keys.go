package repair

import "fmt"

// Step is one check of «Починка»; its value is the key of the API contract.
type Step string

// The checks in the order they run (Order).
const (
	// Internet: «Интернет без VPN», the configured addresses through the physical network (core).
	Internet Step = "internet"
	// Whitelists: «Белые списки в сети», the same answers told apart by regime.Classify (core).
	Whitelists Step = "whitelists"
	// Clock: «Время на устройстве», the Date header of a trusted host against the clock (core).
	Clock Step = "clock"
	// OtherVPN: «Другие VPN и прокси-клиенты» (client).
	OtherVPN Step = "other_vpn"
	// Service: «Служба TUN» (client).
	Service Step = "service"
	// ProxyPort: «Системный прокси и порт» (client).
	ProxyPort Step = "proxy_port"
	// Firewall: «Брандмауэр» (client).
	Firewall Step = "firewall"
	// DNSDirect: «DNS напрямую», the direct DNS server of the settings through the physical network (core).
	DNSDirect Step = "dns_direct"
	// Subscription: «Подписка», what the provider said about it on the last update (client).
	Subscription Step = "subscription"
	// Servers: «Доступность серверов», a URL test of every server; chooses the server for the checks through the
	// VPN (client).
	Servers Step = "servers"
	// DNSVPN: «DNS через VPN» (core).
	DNSVPN Step = "dns_vpn"
	// SitesVPN: «Сайты через VPN», a URL test of the running connection (client).
	SitesVPN Step = "sites_vpn"
	// RUDirect: «Российские сайты напрямую» (core).
	RUDirect Step = "ru_direct"
)

// Status is what a check found (design.md D8: ok / warn / fail / skipped(причина) / fixed(что сделано)).
type Status string

const (
	OK Status = "ok"
	// Warn: works, but something may get in the way (a foreign system proxy, the subscription ends soon).
	Warn Status = "warn"
	Fail Status = "fail"
	// Skipped: «Не проверено» with a Skip reason, never an error (connection-repair «Зависимые проверки»).
	Skipped Status = "skipped"
	// Fixed: a problem the app fixed by itself; StepResult.Fix says how.
	Fixed Status = "fixed"
	// Client: not a result. Only the core's answer to CrownRepairCheck: the step is the client's to run.
	Client Status = "client"
)

// Passed reports whether the checks that depend on a check with this status can run.
func (s Status) Passed() bool { return s == OK || s == Warn || s == Fixed }

// Skip is why a check was not done.
type Skip string

const (
	// SkipNoInternet: «Интернет без VPN» failed.
	SkipNoInternet Skip = "no_internet"
	// SkipNoWorkingServer: no server answered «Доступность серверов».
	SkipNoWorkingServer Skip = "no_working_server"
	// SkipOtherVPN: another TUN, VPN or Crown/Throne client is active, so Crown does not raise its own.
	SkipOtherVPN Skip = "other_vpn"
	// SkipVPNOff: Crown's connection is off and could not be started for the checks.
	SkipVPNOff Skip = "vpn_off"
	// SkipVPNStartFailed: «Починка» started the connection on the chosen server for the checks, but it did not connect.
	SkipVPNStartFailed Skip = "vpn_start_failed"
	// SkipNoSubscription: no subscription added, nothing to check.
	SkipNoSubscription Skip = "no_subscription"
	// SkipUnsupportedDNS: the direct DNS server is of a kind the check does not speak (DoT, DoQ, DHCP…).
	SkipUnsupportedDNS Skip = "unsupported_dns"
	// SkipNoTimeSource: none of the trusted hosts told the time.
	SkipNoTimeSource Skip = "no_time_source"
	// SkipTestsBusy: another test kept the test engine busy.
	SkipTestsBusy Skip = "tests_busy"
	// SkipTimedOut: the check took longer than its time limit.
	SkipTimedOut Skip = "timed_out"
	// SkipError: the check itself failed unexpectedly.
	SkipError Skip = "error"
	// SkipStopped: the user stopped «Починка» before this check.
	SkipStopped Skip = "stopped"
	// SkipNotApplicable: the check does not apply to the chosen connection method (the TUN service in the system
	// proxy mode). It blocks none of the checks that depend on it.
	SkipNotApplicable Skip = "not_applicable"
	// SkipUnsupportedOS: not available on this OS. Like SkipNotApplicable, it blocks none of the checks after it.
	SkipUnsupportedOS Skip = "unsupported_os"
	// SkipServiceDown: the TUN service does not work, Crown cannot raise its own VPN.
	SkipServiceDown Skip = "service_down"
	// SkipPortBusy: Crown's port is taken by another process.
	SkipPortBusy Skip = "port_busy"
)

// Finding is a detail of a result that the explanation, the verdict and the report need.
type Finding string

const (
	// Internet.
	FindingNoNetwork      Finding = "no_network"
	FindingNothingAnswers Finding = "nothing_answers"

	// Whitelists.
	FindingWhitelistsFound Finding = "whitelists_found"
	FindingNoWhitelists    Finding = "no_whitelists"

	// Clock.
	FindingClockOff Finding = "clock_off"

	// OtherVPN.
	FindingOtherVPN Finding = "other_vpn"
	// FindingOtherTUN: another TUN or VPN adapter is active.
	FindingOtherTUN Finding = "other_tun"
	// FindingOtherClient: Throne or another Crown is running.
	FindingOtherClient Finding = "other_client"

	// ProxyPort.
	// FindingForeignProxy: the system proxy is another app's. A warning, never a cause.
	FindingForeignProxy Finding = "foreign_proxy"
	// FindingStaleProxy: the system proxy points at a local port nobody listens on.
	FindingStaleProxy Finding = "stale_proxy"
	// FindingPortBusy: Crown's port is taken by another process.
	FindingPortBusy Finding = "port_busy"

	// Service.
	FindingServiceMissing Finding = "service_missing"
	FindingServiceStopped Finding = "service_stopped"

	// Firewall.
	// FindingFirewallBlock: a firewall rule blocks Crown's core.
	FindingFirewallBlock Finding = "firewall_block"

	// DNSDirect.
	FindingDNSNoAnswer Finding = "dns_no_answer"

	// Subscription.
	FindingSubscriptionExpired  Finding = "subscription_expired"
	FindingTrafficExhausted     Finding = "traffic_exhausted"
	FindingSubscriptionEmpty    Finding = "subscription_empty"
	FindingSubscriptionEndsSoon Finding = "subscription_ends_soon"
	FindingTrafficLow           Finding = "traffic_low"

	// Servers.
	FindingNoServers         Finding = "no_servers"
	FindingNoServerAnswers   Finding = "no_server_answers"
	FindingCurrentServerDown Finding = "current_server_down"

	// DNSVPN, SitesVPN.
	FindingVPNDNSNoAnswer Finding = "vpn_dns_no_answer"
	FindingVPNSitesDown   Finding = "vpn_sites_down"

	// RUDirect.
	FindingRUSitesDown Finding = "ru_sites_down"
)

// Fix is a reversible fix (connection-repair «Безопасные автоматические исправления»). Crown changes only its own
// settings and its own OS state; another app's VPN, proxy or firewall rule is the user's to change.
type Fix string

const (
	FixSwitchedServer       Fix = "switched_server"
	FixDirectDNSWhitelisted Fix = "direct_dns_whitelisted"
	FixVPNDNSAlternative    Fix = "vpn_dns_alternative"
	FixSubscriptionUpdated  Fix = "subscription_updated"
	// FixMTULowered: TUN only.
	FixMTULowered Fix = "mtu_lowered"
	// FixServiceStarted: Crown's service was installed but stopped and was started.
	FixServiceStarted Fix = "service_started"
	// FixStaleProxyCleared: the system proxy to a dead local port was turned off.
	FixStaleProxyCleared Fix = "stale_proxy_cleared"
	// FixPortChanged: Crown's port was changed to a free one.
	FixPortChanged Fix = "port_changed"
)

// Owner says who runs a step: the core (network checks) or the client (OS checks, the subscription, the servers and
// the sites through the VPN).
type Owner string

const (
	OwnerCore   Owner = "core"
	OwnerClient Owner = "client"
)

// Kind is the kind of the Вердикт «Починки».
type Kind string

const (
	// KindFixed: «Исправили сами», every problem found was fixed.
	KindFixed Kind = "fixed"
	// KindCauseFound: «Причина найдена», a known cause with what the user can do about it.
	KindCauseFound Kind = "cause_found"
	// KindUnknown: «Причину определить не удалось»; the report export is the main action.
	KindUnknown Kind = "unknown"
)

// Cause is a known cause of the verdict. The causes are looked for in the order of Causes: the first that applies is
// the verdict.
type Cause string

const (
	// CauseClock: the clock is off by more than a minute, TLS and most protocols fail.
	CauseClock Cause = "clock"
	// CauseNoInternet: «Интернет без VPN» failed, the problem is not the VPN.
	CauseNoInternet Cause = "no_internet"
	// CauseOtherVPN: another TUN or VPN adapter is active, or another Crown/Throne client runs.
	CauseOtherVPN Cause = "other_vpn"
	// CauseServiceDown: the TUN service is missing or stopped and was not started.
	CauseServiceDown Cause = "service_down"
	// CausePortBusy: Crown's port is taken by another process and was not changed.
	CausePortBusy Cause = "port_busy"
	// CauseFirewall: a firewall rule blocks Crown's core.
	CauseFirewall Cause = "firewall"
	// CauseSubscriptionEnded: its term ended or its traffic is used up.
	CauseSubscriptionEnded Cause = "subscription_ended"
	// CauseSubscriptionEmpty: no server answers and a subscription has no servers at all.
	CauseSubscriptionEmpty Cause = "subscription_empty"
	// CauseNoServers: no server added at all.
	CauseNoServers Cause = "no_servers"
	// CauseWhitelistsNoServers: whitelists in the network, no server answers and none is a server for whitelists.
	CauseWhitelistsNoServers Cause = "whitelists_no_servers"
	// CauseWhitelistsServersDown: whitelists in the network, servers for them exist, but none answers.
	CauseWhitelistsServersDown Cause = "whitelists_servers_down"
	// CauseAllServersDown: no server answers (no whitelists in the network).
	CauseAllServersDown Cause = "all_servers_down"
	// CauseCurrentServerDown: the current server does not answer while others do.
	CauseCurrentServerDown Cause = "current_server_down"
)

var (
	allStatuses = []Status{OK, Warn, Fail, Skipped, Fixed, Client}
	allSkips    = []Skip{
		SkipNoInternet, SkipNoWorkingServer, SkipOtherVPN, SkipVPNOff, SkipVPNStartFailed, SkipNoSubscription,
		SkipUnsupportedDNS, SkipNoTimeSource, SkipTestsBusy, SkipTimedOut, SkipError, SkipStopped,
		SkipNotApplicable, SkipUnsupportedOS, SkipServiceDown, SkipPortBusy,
	}
	allFindings = []Finding{
		FindingNoNetwork, FindingNothingAnswers, FindingWhitelistsFound, FindingNoWhitelists, FindingClockOff,
		FindingOtherVPN, FindingOtherTUN, FindingOtherClient, FindingForeignProxy, FindingStaleProxy,
		FindingPortBusy, FindingServiceMissing, FindingServiceStopped, FindingFirewallBlock, FindingDNSNoAnswer,
		FindingSubscriptionExpired, FindingTrafficExhausted, FindingSubscriptionEmpty, FindingSubscriptionEndsSoon,
		FindingTrafficLow, FindingNoServers, FindingNoServerAnswers, FindingCurrentServerDown,
		FindingVPNDNSNoAnswer, FindingVPNSitesDown, FindingRUSitesDown,
	}
	allFixes = []Fix{
		FixSwitchedServer, FixDirectDNSWhitelisted, FixVPNDNSAlternative, FixSubscriptionUpdated, FixMTULowered,
		FixServiceStarted, FixStaleProxyCleared, FixPortChanged,
	}
	allOwners = []Owner{OwnerCore, OwnerClient}
	allKinds  = []Kind{KindFixed, KindCauseFound, KindUnknown}
	allCauses = []Cause{
		CauseClock, CauseNoInternet, CauseOtherVPN, CauseServiceDown, CausePortBusy, CauseFirewall,
		CauseSubscriptionEnded, CauseSubscriptionEmpty, CauseNoServers, CauseWhitelistsNoServers,
		CauseWhitelistsServersDown, CauseAllServersDown, CauseCurrentServerDown,
	}
)

// Statuses returns every status key, Client included.
func Statuses() []Status { return clone(allStatuses) }

// Skips returns every skip reason key.
func Skips() []Skip { return clone(allSkips) }

// Findings returns every finding key.
func Findings() []Finding { return clone(allFindings) }

// Fixes returns every fix key.
func Fixes() []Fix { return clone(allFixes) }

// Owners returns both owner keys.
func Owners() []Owner { return clone(allOwners) }

// Kinds returns every verdict kind key.
func Kinds() []Kind { return clone(allKinds) }

// Causes returns every cause key, in the order the verdict looks for them.
func Causes() []Cause { return clone(allCauses) }

// ParseStep returns the step with the key, or an error for an unknown one.
func ParseStep(key string) (Step, error) { return parse("step", allSteps, key) }

// ParseStatus returns the status with the key, or an error for an unknown one.
func ParseStatus(key string) (Status, error) { return parse("status", allStatuses, key) }

// ParseSkip returns the skip reason with the key, or an error for an unknown one.
func ParseSkip(key string) (Skip, error) { return parse("skip reason", allSkips, key) }

// ParseFinding returns the finding with the key, or an error for an unknown one.
func ParseFinding(key string) (Finding, error) { return parse("finding", allFindings, key) }

// ParseFix returns the fix with the key, or an error for an unknown one.
func ParseFix(key string) (Fix, error) { return parse("fix", allFixes, key) }

// ParseOwner returns the owner with the key, or an error for an unknown one.
func ParseOwner(key string) (Owner, error) { return parse("owner", allOwners, key) }

// ParseKind returns the verdict kind with the key, or an error for an unknown one.
func ParseKind(key string) (Kind, error) { return parse("verdict kind", allKinds, key) }

// ParseCause returns the cause with the key, or an error for an unknown one.
func ParseCause(key string) (Cause, error) { return parse("cause", allCauses, key) }

func parse[T ~string](what string, all []T, key string) (T, error) {
	for _, v := range all {
		if string(v) == key {
			return v, nil
		}
	}
	var zero T
	return zero, fmt.Errorf("repair: unknown %s %q", what, key)
}

func clone[T any](s []T) []T { return append([]T(nil), s...) }
