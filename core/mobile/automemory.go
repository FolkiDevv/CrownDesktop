package mobile

import (
	stdlog "log"
	"slices"
	"time"

	"ThroneCore/crown/selector/crownauto"
	"ThroneCore/crown/selector/experience"

	"github.com/sagernet/sing-box/option"
)

// autoMemory is what «Авто» learned (ADR 0014), for as long as the process lives: it survives a reconnect, and the app
// keeps it over a restart of the process (StartOptions.AutoMemory, QueryAutoMemory).
var autoMemory = experience.New()

// LearnAutoSelector makes the crown-auto-selector tag learn from its servers. name tells it apart from the others in
// the memory and stays the same over every build of the config; the tag does not.
func (o *StartOptions) LearnAutoSelector(tag, name string) {
	if o.learning == nil {
		o.learning = map[string]string{}
	}
	o.learning[tag] = name
}

// learnAuto is what the selectors of LearnAutoSelector need before the box is made. A broken memory is no reason to
// fail a start: «Авто» learns anew.
func learnAuto(boxOptions *option.Options, options *StartOptions) {
	if len(options.learning) == 0 {
		return
	}
	if err := autoMemory.Import(options.AutoMemory, time.Now()); err != nil {
		stdlog.Println("crown auto-select: the kept memory is not read:", err)
	}
	xrayConfigs := append(slices.Clone(options.xrayFullConfigs), options.XrayConfig)
	crownauto.Learn(boxOptions, options.learning, autoMemory, xrayConfigs...)
}

// AutoMemory is what «Авто» learned as the app keeps it. It names no network, selector or server.
type AutoMemory struct {
	Revision int64
	// Memory is empty when it is at the revision the app knows, or when there is nothing to keep.
	Memory []byte
}

// QueryAutoMemory is the memory to keep if it is not at knownRevision. Revisions start over with the process: ask with
// 0 first. With or without a running instance: closing one may add to the memory.
func QueryAutoMemory(knownRevision int64) *AutoMemory {
	if revision := autoMemory.Revision(); revision == 0 || revision == knownRevision {
		return &AutoMemory{Revision: revision}
	}
	memory, revision := autoMemory.Export(time.Now())
	return &AutoMemory{Revision: revision, Memory: memory}
}
