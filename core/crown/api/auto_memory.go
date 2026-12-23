package api

import (
	"context"
	"log"
	"time"

	"ThroneCore/crown/selector/experience"
)

// autoMemory is what «Авто» learned (ADR 0014), for as long as the process lives: it survives a reconnect, and the
// client keeps it over a restart of the core.
var autoMemory = experience.New()

// recallAuto adds what the client kept to autoMemory. A broken copy is no reason to fail a Start: «Авто» learns anew.
func recallAuto(kept []byte) {
	if err := autoMemory.Import(kept, time.Now()); err != nil {
		log.Printf("crown auto-select: the kept memory is not read: %v", err)
	}
}

// QueryAutoMemory answers CrownQueryAutoMemory.
func QueryAutoMemory(_ context.Context, request *QueryAutoMemoryRequest) (*AutoMemory, error) {
	// A new core has nothing to tell before it learned something, whatever the client knows of the one before it.
	if revision := autoMemory.Revision(); revision == 0 || revision == request.GetKnownRevision() {
		return &AutoMemory{Revision: revision}, nil
	}
	memory, revision := autoMemory.Export(time.Now())
	return &AutoMemory{Revision: revision, Memory: memory}, nil
}
