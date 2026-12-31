package selector

import (
	"fmt"
	"time"
)

// Event is an input of the machine. Its time is the argument of Machine.Handle.
type Event interface{ event() }

// Tick: time passed. The driver sends it at Machine.Next.
type Tick struct{}

// ProbeDone is the result of the check ID: the server answered within the timeout (OK, with its latency) or not.
type ProbeDone struct {
	ID      ProbeID
	OK      bool
	Latency time.Duration
}

// DialFailed: a connection through Server failed to open. It is a bad result for the server, not a command: the dial
// is retried through Machine.Fallback, and the selection and the other connections stay. A dial that opens is no
// result: the server has not carried anything yet. Started is when the dial began; zero means the time of the event.
// TimedOut: the dial ran out of time instead of being refused. Like a check that missed the whole ProbeTimeout, it may
// be a stall of the whole path, so it confirms a failure only with the proof Machine.failed asks for.
type DialFailed struct {
	Server   string
	Started  time.Time
	TimedOut bool
}

// ConnAnswered: a connection through Server got an answer to what it sent: a good result, with no latency, that puts
// off the next watch of the server (ADR 0013, «Работа»). Sent is when what was answered was sent: an answer to
// something sent no later than the last bad result of the server, before the network came back or changed, or while
// there is none, may have come from before them, and says nothing. At is when the answer came, the time the watch is
// put off from. Zero means the time of the event.
type ConnAnswered struct {
	Server   string
	Sent, At time.Time
}

// ConnStalled: traffic goes through Server and nothing has come back since Since, on any connection of the same kind
// (TCP or UDP) of the server (the driver tells a silent server from a silent address). One stall brings the check
// forward. A TCP one also makes the server suspect of letting the traffic freeze while it passes its checks, which a
// download tells (CheckDownload). Repeated independent UDP stalls move the UDP even if checks pass. UDP: the silent
// traffic is UDP, so the server's UDP is checked too. A zero Since means the time of the event.
type ConnStalled struct {
	Server string
	UDP    bool
	Since  time.Time
	// Brought is how many bytes came over the TCP connections of the server since the last download check of it: traffic
	// that brings much pays for checks (suspicion).
	Brought int64
}

// ConnRetried: an application connected to an address through Server again after its last connection there went silent
// within its first kilobytes. Where the network freezes every connection after so many bytes that is all there is to
// see: the application waits for the rest and sends nothing, so no ConnStalled comes.
type ConnRetried struct {
	Server  string
	Brought int64 // as in ConnStalled
}

// SiteSilent: a connection of Policy to the site Host through Server asked for something at Since and never got a byte,
// whatever else comes through the server: the site may be silent through this server alone (CheckSite). Only the servers of
// Policy may learn its name.
type SiteSilent struct {
	Server, Policy, Host string
	Since                time.Time
}

// SiteChecked is the result of a CheckSite, started at Started. Silent: Host did not answer. Answered: it did; a check
// that broke off, or was refused, found neither.
type SiteChecked struct {
	Server, Policy, Host string
	Silent, Answered     bool
	Started              time.Time
}

// DownloadChecked is the result of a download check of Server (CheckDownload), started at Started.
type DownloadChecked struct {
	Server  string
	Found   Download
	Started time.Time
}

// UDPChecked is the result of a UDP check of Server (CheckUDP), started at Started (zero: the time of the event). It
// sets the server's UDP flag only; a check that started before the network last came back or changed says nothing.
type UDPChecked struct {
	Server  string
	Works   bool
	Started time.Time
}

// NetworkLost: the Crown core reports the network unavailable (no physical network). No checks run and no bad result
// counts until NetworkBack or NetworkChanged.
type NetworkLost struct{}

// NetworkBack: the same physical network is available again. The health stays: no bad result was taken meanwhile.
type NetworkBack struct{}

// NetworkChanged: another physical network (the event also means it is available; send NetworkLost after it when it is
// not). Every server becomes Untested; the latencies only order them.
type NetworkChanged struct{}

// Woke: the device woke from sleep. Results from before the sleep are stale, whatever the clock says: it is handled as
// NetworkChanged, so it also means the network is available. Send NetworkLost after it when it is not.
type Woke struct{}

// Placed: the driver knows better which network it is in than when it said so (Experience): an address that names the
// network came up after the first one. The network is the same, so once a server answered in it the health stays, and soon
// after the arrival the server known here still takes the selection. Before an answer it is handled as NetworkChanged.
type Placed struct{}

// Returned: NetworkBack with a better name of the network, as Placed brings it. It is one arrival, handled as
// NetworkChanged, but the network is the same: a guess of the memory stays one.
type Returned struct{}

// Recheck: the client asks to check the servers again now («recheck»). It is NetworkChanged, except while every
// policy is in «Никто не отвечает»: then the next round starts now, within the cap, and the failures stay. The client
// asks it while nothing answers, and starting every server over would search them all again, past the cap.
type Recheck struct{}

// PreferTier: the tier Tier (an index of PolicyConfig.Tiers) goes first in Policy, the others follow in their order.
// The «Авто» watcher sends it: ordinary servers first, or the servers for whitelists first.
type PreferTier struct {
	Policy string
	Tier   int
}

func (Tick) event()            {}
func (ProbeDone) event()       {}
func (DialFailed) event()      {}
func (ConnAnswered) event()    {}
func (ConnStalled) event()     {}
func (UDPChecked) event()      {}
func (ConnRetried) event()     {}
func (DownloadChecked) event() {}
func (SiteSilent) event()      {}
func (SiteChecked) event()     {}
func (NetworkLost) event()     {}
func (NetworkBack) event()     {}
func (NetworkChanged) event()  {}
func (Recheck) event()         {}
func (Woke) event()            {}
func (Placed) event()          {}
func (Returned) event()        {}
func (PreferTier) event()      {}

// Action is an output of the machine, for the driver to carry out in order.
type Action interface {
	action()
	fmt.Stringer
}

// ProbeID names one check.
type ProbeID uint64

// Probe: check Server now, and report the result as ProbeDone{ID} within Timeout. Urgent checks serve a failover or a
// start; the others keep the health fresh.
type Probe struct {
	ID      ProbeID
	Server  string
	Timeout time.Duration
	Urgent  bool
}

// CheckUDP: check the UDP of Server now (a datagram through it that must be answered), and report the result as
// UDPChecked within Timeout.
type CheckUDP struct {
	Server  string
	Timeout time.Duration
}

// CheckDownload: load more data through Server now than a frozen connection lets through, and with Host start a TLS
// handshake with it too. Report as DownloadChecked within Timeout whether the data (and an answer of Host) came or
// stopped on the way.
// Again: the last download through Server froze, so this one takes another source first: two that freeze are no fault of a
// source.
type CheckDownload struct {
	Server, Host string
	Timeout      time.Duration
	Again        bool
}

// CheckSite: start a TLS handshake with Host through Server now, and report as SiteChecked within Timeout whether anything
// came back. Policy is whose connection got no answer from Host.
type CheckSite struct {
	Server, Policy, Host string
	Timeout              time.Duration
}

// MoveUDP: the UDP of Server is broken while its TCP may work: the UDP flows of Policy through Server open again through
// the server for UDP (Machine.ForUDP), now another one. The TCP connections stay.
type MoveUDP struct{ Policy, Server string }

// Cancel: stop the check ID. Its result is not wanted any more and is ignored if it still comes.
type Cancel struct{ ID ProbeID }

// Select: Policy now sends new connections through Server instead of From (the event «выбор сменился»). It moves no
// connection: those that must go come as CloseConns.
type Select struct {
	Policy, Server, From string
	Reason               Reason
	// Cause is set when the move ends a search that has moved the selection before, from a server that failed or froze to
	// the first one found: the reason of that first move.
	Cause Reason
}

// CloseConns: close the connections of Policy through Server. TCP closes at once, so the application reconnects; UDP
// opens again through the server for UDP (Machine.ForUDP) with its next packet, unless TCPOnly is set (TCP-only stall
// eviction leaves healthy UDP flows intact; UDP stalls are handled via MoveUDP).
type CloseConns struct {
	Policy, Server string
	TCPOnly        bool
}

// Notify is an event of Policy for the «Авто» watcher and the client.
type Notify struct {
	Policy string
	Kind   NotifyKind
	// Tier is the tier (an index of PolicyConfig.Tiers) of the selection, for TierChanged; the tier that answers, for
	// TierAnswers, or goes silent, for TierSilent.
	Tier int
}

func (Probe) action()         {}
func (Cancel) action()        {}
func (Select) action()        {}
func (CloseConns) action()    {}
func (Notify) action()        {}
func (CheckUDP) action()      {}
func (CheckDownload) action() {}
func (CheckSite) action()     {}
func (MoveUDP) action()       {}

func (a Probe) String() string {
	urgent := ""
	if a.Urgent {
		urgent = " urgent"
	}
	return fmt.Sprintf("probe #%d %s%s", a.ID, a.Server, urgent)
}
func (a Cancel) String() string        { return fmt.Sprintf("cancel #%d", a.ID) }
func (a CheckUDP) String() string      { return fmt.Sprintf("check udp %s", a.Server) }
func (a CheckDownload) String() string { return fmt.Sprintf("check download %s", a.Server) }
func (a CheckSite) String() string     { return fmt.Sprintf("check a site through %s", a.Server) }
func (a MoveUDP) String() string       { return fmt.Sprintf("move udp %s: %s", a.Policy, a.Server) }
func (a Select) String() string {
	return fmt.Sprintf("select %s: %s -> %s (%s)", a.Policy, a.From, a.Server, a.Reason)
}
func (a CloseConns) String() string { return fmt.Sprintf("close %s: %s", a.Policy, a.Server) }
func (a Notify) String() string {
	if a.Kind == TierChanged || a.Kind == TierAnswers || a.Kind == TierSilent {
		return fmt.Sprintf("notify %s: %s %d", a.Policy, a.Kind, a.Tier)
	}
	return fmt.Sprintf("notify %s: %s", a.Policy, a.Kind)
}

// Reason is why a selection changed.
type Reason string

const (
	// ReasonFailover: the selected server failed, and Server answered after the failure.
	ReasonFailover Reason = "failover"
	// ReasonStalls: real traffic stalled, downloads through the server froze, and one through a backup came through.
	ReasonStalls Reason = "stalls"
	// ReasonUp: a server of a higher tier answered in the same wave as the failover, or after a change of the preferred
	// tier.
	ReasonUp Reason = "up"
	// ReasonFailback: a server of a higher tier works steadily again.
	ReasonFailback Reason = "failback"
	// ReasonFaster: a server of the same tier is steadily faster by more than Params.Tolerance, or the one the memory was
	// taken instead of (ReasonKnown) is by guessTolerance.
	ReasonFaster Reason = "faster"
	// ReasonBetter: the selected server is recovering, and Server works; or it failed just before the start, and Server
	// answered then (Experience).
	ReasonBetter Reason = "better"
	// ReasonSteadier: the selected server froze the traffic in this network before, and that is worth more than what it is
	// faster by (Experience).
	ReasonSteadier Reason = "steadier"
	// ReasonKnown: the policy starts in this network with what is remembered of it, mostly the server it last worked with
	// here (Experience).
	ReasonKnown Reason = "known"
)

// NotifyKind is an event of a policy besides Select.
type NotifyKind string

const (
	// TierChanged: the selection moved to another tier.
	TierChanged NotifyKind = "tier_changed"
	// NoAnswer: no server answers; the selection stays, the checks grow rarer, nothing is closed.
	NoAnswer NotifyKind = "no_answer"
	// AnswersAgain: a server answers again after NoAnswer.
	AnswersAgain NotifyKind = "answers_again"
	// TierAnswers: while PreferTier put a later tier first, a server of Tier, a tier before it in PolicyConfig.Tiers,
	// works again after no server of Tier did: in «Авто» with the servers for whitelists first, the ordinary servers
	// answer again, so the whitelists may have ended. The selection does not move for it alone.
	TierAnswers NotifyKind = "tier_answers"
	// TierSilent: while PreferTier put a later tier first, no server of Tier, a tier before it, works any more after
	// one did: the mirror of TierAnswers, so the next TierAnswers is a return again.
	TierSilent NotifyKind = "tier_silent"
)
