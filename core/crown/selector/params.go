package selector

import "time"

// Params are the numbers of the model. The defaults are a start: the final ones come from the measurements on the stand
// (#203, stage 2 of the epic #201). A zero field takes its default.
type Params struct {
	// ProbeTimeout is how long one check of a server may take; a server silent past it failed the check. The default is
	// autotune.ProbeTimeout of today's «Авто».
	ProbeTimeout time.Duration
	// WatchInterval is how often, in «Работа», the selected server and the best backup of each tier are checked. A server
	// that answered within it (a check, or traffic) is not checked again.
	WatchInterval time.Duration
	// RefreshInterval is how often every other server is checked, in the background: such checks give way to any urgent
	// one and are cancelled by it.
	RefreshInterval time.Duration
	// RecoverInterval is how often a recovering server is checked.
	RecoverInterval time.Duration
	// RecoverChecks is how many good results in a row a recovering server needs before it works again, and a working
	// server before it wins the return to a higher tier or the move to a faster server; Settle must also have passed
	// since its last bad result.
	RecoverChecks int
	// Settle is the hold (выдержка): a recovering server works again, and a working server wins the return to a higher
	// tier or the move to a faster server, only Settle after its last bad result.
	Settle time.Duration
	// RetryPause is the first pause before a failed server is checked again; every bad result of a failed server
	// doubles it, up to RetryPauseMax. It starts over when the server works again.
	RetryPause    time.Duration
	RetryPauseMax time.Duration
	// WaveSize is how many servers of each tier one wave of the search checks; WaveGap is how soon the next wave starts
	// when the servers of the last one are still silent.
	WaveSize int
	WaveGap  time.Duration
	// SilentPause is the first pause between the rounds of checks while no server answers; it doubles each round, up to
	// SilentPauseMax.
	SilentPause    time.Duration
	SilentPauseMax time.Duration
	// Tolerance is how much faster a server of the same tier must be, steadily, to take the selection.
	Tolerance time.Duration
	// LossWindow is how late the Crown core may report a lost network: NetworkLost takes back the bad results of that
	// long before it.
	LossWindow time.Duration
	// MaxInFlight caps the checks in flight; BackgroundInFlight caps the background ones among them.
	MaxInFlight        int
	BackgroundInFlight int
	// UDPTimeout is how long one UDP check may take. UDPInterval is how often the UDP of the server for UDP of a policy
	// is checked again, and the UDP of a selected server whose UDP is broken: a silent UDP flow checks it at once.
	UDPTimeout  time.Duration
	UDPInterval time.Duration
	// UDPRecheck is how soon a backup whose UDP was found broken is checked again while UDP flows wait on a broken
	// server with no other server to go to.
	UDPRecheck time.Duration
}

// probeGrace is how long past ProbeTimeout the model waits for the result of a check before it counts the check failed
// itself: the integration is to report every check within ProbeTimeout.
const probeGrace = time.Second

// DefaultParams are the starting numbers.
func DefaultParams() Params {
	return Params{
		ProbeTimeout:       3500 * time.Millisecond,
		WatchInterval:      5 * time.Second,
		RefreshInterval:    10 * time.Minute,
		RecoverInterval:    5 * time.Second,
		RecoverChecks:      3,
		Settle:             time.Minute,
		RetryPause:         5 * time.Second,
		RetryPauseMax:      5 * time.Minute,
		WaveSize:           3,
		WaveGap:            time.Second,
		SilentPause:        5 * time.Second,
		SilentPauseMax:     2 * time.Minute,
		Tolerance:          100 * time.Millisecond,
		LossWindow:         3 * time.Second,
		MaxInFlight:        16,
		BackgroundInFlight: 4,
		UDPTimeout:         3 * time.Second,
		UDPInterval:        time.Minute,
		UDPRecheck:         15 * time.Second,
	}
}

// withDefaults fills the zero fields of p.
func (p Params) withDefaults() Params {
	d := DefaultParams()
	fill := func(v *time.Duration, def time.Duration) {
		if *v <= 0 {
			*v = def
		}
	}
	fillInt := func(v *int, def int) {
		if *v <= 0 {
			*v = def
		}
	}
	fill(&p.ProbeTimeout, d.ProbeTimeout)
	fill(&p.WatchInterval, d.WatchInterval)
	fill(&p.RefreshInterval, d.RefreshInterval)
	fill(&p.RecoverInterval, d.RecoverInterval)
	fillInt(&p.RecoverChecks, d.RecoverChecks)
	fill(&p.Settle, d.Settle)
	fill(&p.RetryPause, d.RetryPause)
	fill(&p.RetryPauseMax, d.RetryPauseMax)
	fillInt(&p.WaveSize, d.WaveSize)
	fill(&p.WaveGap, d.WaveGap)
	fill(&p.SilentPause, d.SilentPause)
	fill(&p.SilentPauseMax, d.SilentPauseMax)
	fill(&p.Tolerance, d.Tolerance)
	fill(&p.LossWindow, d.LossWindow)
	fillInt(&p.MaxInFlight, d.MaxInFlight)
	fillInt(&p.BackgroundInFlight, d.BackgroundInFlight)
	fill(&p.UDPTimeout, d.UDPTimeout)
	fill(&p.UDPInterval, d.UDPInterval)
	fill(&p.UDPRecheck, d.UDPRecheck)
	if p.RetryPauseMax < p.RetryPause {
		p.RetryPauseMax = p.RetryPause
	}
	if p.SilentPauseMax < p.SilentPause {
		p.SilentPauseMax = p.SilentPause
	}
	return p
}
