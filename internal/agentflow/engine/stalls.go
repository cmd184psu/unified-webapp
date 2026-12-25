package engine

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// stallUnit is what one stall minute is; tests make it short.
var stallUnit = time.Minute

var errStalled = errors.New("stalled")

// runWatched runs one model call and ends it as a timeout when the model says
// nothing for stallMinutes (H30): a stage that is hung or has lost its
// provider is told apart from one that is merely slow by its silence, not by
// the role's long timeout, and the usual rules then move the work to another
// model. lastSeen is updated by the request's OnEvent. A model that streams
// output is never stalled, however long it takes.
func (e *Engine) runWatched(ctx context.Context, req runner.Request, stallMinutes int, lastSeen *atomic.Int64) (runner.Result, error) {
	after := time.Duration(stallMinutes) * stallUnit
	if after <= 0 {
		return e.runBackend(ctx, req)
	}
	cctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	done := make(chan struct{})
	defer close(done)
	go func() {
		tick := time.NewTicker(max(after/10, time.Millisecond))
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-cctx.Done():
				return
			case <-tick.C:
				if time.Duration(e.deps.Clock().UnixNano()-lastSeen.Load()) >= after {
					cancel(errStalled)
					return
				}
			}
		}
	}()
	res, err := e.runBackend(cctx, req)
	if err != nil && errors.Is(context.Cause(cctx), errStalled) && ctx.Err() == nil {
		return res, &runner.Error{Class: runner.ErrTimeout, Msg: fmt.Sprintf("stalled: no output for %d minutes", stallMinutes), Cause: err}
	}
	return res, err
}

// IdleStall says an effort that should be moving has had nothing in flight
// and nothing happen for the stall time (H30), and why it is waiting. It
// returns the time of the last activity, or zero when the effort is not idle:
// it is finished, waiting for a person, in a backoff or resting under a duty
// cap, or has a stage in flight.
func (e *Engine) IdleStall(ctx context.Context, project string, ef model.Effort, set stallSettings) (time.Time, []string, error) {
	if !model.IsActiveEffortStatus(ef.Status) {
		return time.Time{}, nil, nil
	}

	planning := ef.Status == model.EffortPlanning
	if !planning && ef.RunState != model.RunRunning {
		return time.Time{}, nil, nil
	}
	if open, _, err := e.openQuestions(ctx, ef.ID); err != nil || open > 0 {
		return time.Time{}, nil, err // it waits for the owner's answers
	}
	busy, err := e.deps.Store.EffortInFlight(ctx, ef.ID)
	if err != nil || busy {
		return time.Time{}, nil, err
	}
	if set.minutes <= 0 {
		return time.Time{}, nil, nil
	}
	// Never block on e.mu: if another goroutine holds it (possibly forever),
	// treat the engine as not waiting on retry timers.
	waiting := false
	if e.mu.TryLock() {
		waiting = len(e.retryTimers) > 0
		e.mu.Unlock()
	}
	if waiting {
		return time.Time{}, nil, nil
	}
	// Only the duty-cap rests matter here; building the dispatcher's full view
	// also scans the whole strike history and every task's state, which made
	// Attention slow at production size.
	resting, err := e.anyBackendResting(ctx)
	if err != nil {
		return time.Time{}, nil, err
	}
	if resting {
		return time.Time{}, nil, nil
	}
	var reasons []string
	if !planning {
		tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
		if err != nil {
			return time.Time{}, nil, err
		}
		status, err := e.deps.Store.TaskStatuses(ctx, ef.ID, set.limits)
		if err != nil {
			return time.Time{}, nil, err
		}
		pending := false
		for _, t := range tasks {
			st := status[t.Key]
			if st.Done() || st.Halted() {
				continue
			}
			pending = true
			if t.WaitingReason != "" {
				reasons = append(reasons, t.Key+": "+t.WaitingReason)
			}
		}
		if !pending {
			return time.Time{}, nil, nil
		}
	}
	last, err := e.deps.Store.EffortLastActivity(ctx, ef.ID)
	if err != nil || last == 0 {
		return time.Time{}, nil, err
	}
	at := time.UnixMilli(last)
	if e.deps.Clock().Sub(at) < time.Duration(set.minutes)*stallUnit {
		return time.Time{}, nil, nil
	}
	return at, reasons, nil
}

// waitsForKnown says whether a queued stage waits for something that ends without the owner: its turn behind another stage,
// or a model that rests until its usage is back. A full disk is announced on its own.
func (e *Engine) waitsForKnown(ctx context.Context, stg model.Stage) bool {
	if stg.State != model.StageQueued {
		return false
	}
	if e.DiskLow(ctx) || e.othersRunOn(ctx, stg.Backend) {
		return true
	}
	rests, err := e.ModelRests(ctx)
	if err != nil {
		return false
	}
	now := e.deps.Clock().UnixMilli()
	for _, r := range rests {
		if r.Backend == stg.Backend && r.Model == stg.Model && r.Until > now {
			return true
		}
	}
	return false
}

// othersRunOn says whether some stage runs on the backend now.
func (e *Engine) othersRunOn(ctx context.Context, backend string) bool {
	open, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return false
	}
	for _, stg := range open {
		if stg.State == model.StageRunning && stg.Backend == backend {
			return true
		}
	}
	return false
}

// anyBackendResting says whether an active backend is resting under its duty
// cap (H20). It is the cheap subset of newView's resting map that IdleStall
// needs, without the snapshot, open stages and strike scan newView performs.
func (e *Engine) anyBackendResting(ctx context.Context) (bool, error) {
	backends, err := e.deps.Store.ListBackends(ctx)
	if err != nil {
		return false, err
	}
	now := e.deps.Clock()
	for _, b := range backends {
		if b.Retired {
			continue
		}
		until, err := e.deps.Store.BackendRestUntil(ctx, b.Name, b.DutyPercent, now)
		if err != nil {
			return false, err
		}
		if until > 0 {
			return true, nil
		}
	}
	return false, nil
}

// stallSettings is what IdleStall needs of the effective settings.
type stallSettings struct {
	minutes int
	limits  model.Limits
}

func (e *Engine) stallSettingsFor(ctx context.Context, project string) (stallSettings, error) {
	set, err := e.deps.Store.EffectiveSettings(ctx, project)
	if err != nil {
		return stallSettings{}, err
	}
	return stallSettings{minutes: set.StallMinutes, limits: e.limitsFor(set)}, nil
}

// watchStalls runs after every periodic reconcile: an effort that has sat idle
// for the stall time is nudged (the planning and dispatch passes run again,
// which cures a missed wakeup) and the stall is recorded once, with what each
// task is waiting for, so it shows on the attention list.
func (e *Engine) watchStalls(ctx context.Context) {
	projects, err := e.deps.Store.ListProjects(ctx)
	if err != nil {
		return
	}
	for _, p := range projects {
		efforts, err := e.deps.Store.ListEfforts(ctx, p.Slug)
		if err != nil {
			continue
		}
		set, err := e.stallSettingsFor(ctx, p.Slug)
		if err != nil {
			continue
		}
		for _, ef := range efforts {
			// D1: an effort whose persisted run_state still says running but
			// whose in-memory run controller is stopped (e.g. after an engine
			// restart) is restarted once, so its stages can be dispatched again.
			// A deliberate stop writes run_state stopped, so it stays stopped;
			// a run that is already running is left alone.
			if ef.RunState == model.RunRunning && e.runs.State(p.Slug) == model.RunStopped {
				_ = e.runs.Start(ctx, SystemActor, p.Slug)
				_ = e.AdvancePlans(ctx)
				_ = e.Advance(ctx)
				_ = e.DispatchOnce(ctx)
				continue
			}
			at, reasons, err := e.IdleStall(ctx, p.Slug, ef, set)
			if err != nil || at.IsZero() {
				continue
			}
			evs, _ := e.effortEvents(ctx, ef.ID, eventStallDetected)
			if len(evs) == 0 || evs[len(evs)-1].TS.Before(at) {
				_ = e.noteEffort(ctx, SystemActor, eventStallDetected, ef.ID, map[string]any{"idle_since": at.UnixMilli(), "minutes": set.minutes, "waiting": reasons})
			}
			_ = e.AdvancePlans(ctx)
			_ = e.Advance(ctx)
			_ = e.DispatchOnce(ctx)
		}
	}
}

const eventStallDetected = "stall.detected"
