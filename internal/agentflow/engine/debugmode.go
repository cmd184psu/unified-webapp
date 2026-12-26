package engine

import (
	"context"
	"log"
	"time"
)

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

// removableBefore moves cutoff back, when debug mode is on, to the age up to which it keeps everything.
func (e *Engine) removableBefore(ctx context.Context, cutoff time.Time) time.Time {
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil || !set.DebugMode {
		return cutoff
	}
	held := e.deps.Clock().Add(-time.Duration(set.DebugKeepDays) * 24 * time.Hour)
	if held.Before(cutoff) {
		return held
	}
	return cutoff
}

// keptForDebug logs one line for a removal that debug mode skipped, so the log says what was left in place.
func keptForDebug(what string) {
	log.Printf("agentflow: debug mode: kept %s", what)
}
