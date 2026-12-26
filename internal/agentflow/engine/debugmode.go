package engine

import (
	"context"
	"log"
)

// Private home folders are not debug material: they are caches and scratch files, and are pruned as usual.
//
// debugMode reports whether the owner's debug switch is on. While it is on nothing is cleaned up on its own
// until it is debug_keep_days old: every automatic removal asks first. Normal operation keeps nothing;
// the switch exists for the times everything has to be kept to see what happened. A manual action by the
// owner (prune stage homes now, clean an effort) is not an automatic removal and still works.
func (e *Engine) debugMode(ctx context.Context) bool {
	if e == nil || e.deps.Store == nil {
		return false
	}
	set, err := e.deps.Store.GetSettings(ctx)
	return err == nil && set.DebugMode
}

// debugHolds says whether debug mode still keeps material finished at the given time.
func (e *Engine) debugHolds(ctx context.Context, finished int64) bool {
	if e == nil || e.deps.Store == nil {
		return false
	}
	set, err := e.deps.Store.GetSettings(ctx)
	return err == nil && set.DebugHolds(finished, e.deps.Clock())
}

// keptForDebug logs one line for a removal that debug mode skipped, so the log says what was left in place.
func keptForDebug(what string) {
	log.Printf("agentflow: debug mode: kept %s", what)
}
