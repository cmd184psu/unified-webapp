package engine

import (
	"context"
	"log"
)

// debugMode reports whether the owner's debug switch is on. While it is on nothing is cleaned up on its own:
// every automatic removal asks first and keeps what it would have deleted. Normal operation keeps nothing;
// the switch exists for the times everything has to be kept to see what happened. A manual action by the
// owner (prune stage homes now, clean an effort) is not an automatic removal and still works.
func (e *Engine) debugMode(ctx context.Context) bool {
	if e == nil || e.deps.Store == nil {
		return false
	}
	set, err := e.deps.Store.GetSettings(ctx)
	return err == nil && set.DebugMode
}

// keptForDebug logs one line for a removal that debug mode skipped, so the log says what was left in place.
func keptForDebug(what string) {
	log.Printf("agentflow: debug mode: kept %s", what)
}
