package engine

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// An account that says it is used up rests with all its models. AF asks it something tiny every few minutes
// and carries on as soon as it answers, whatever reset it stated (R11, R17, R19). Nothing stands in for it,
// and what does not need it goes on (R12).

const (
	eventUsedUp = "backend.used_up"
	eventBack   = "backend.back"
)

func usageCheckEvery(set store.Settings) time.Duration {
	return time.Duration(set.Tuned(store.TuneUsageCheck)) * time.Minute
}

func usedUpReason(backend string, set store.Settings) string {
	return fmt.Sprintf("%s is used up; AF asks it again every %d minutes and carries on when it answers", backend, set.Tuned(store.TuneUsageCheck))
}

// noteUsedUp notes that an account is used up and rests all its models. The rest outlasts the next two
// checks, so it ends by itself only when no check can be made.
func (e *Engine) noteUsedUp(ctx context.Context, backend, mdl, said string) error {
	now := e.deps.Clock()
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	l := store.UsageLimit{Backend: backend, Model: mdl, Said: clip(said, 300)}
	until := now.Add(2 * usageCheckEvery(set))
	if resets, ok := parseUsageReset(said, now); ok {
		l.Resets = resets.UnixMilli()
		if resets.After(until) {
			until = resets
		}
	}
	if err := e.deps.Store.NoteUsedUp(ctx, l, now); err != nil {
		return err
	}
	return e.deps.Store.RestBackendUntil(ctx, backend, store.RestUsedUp, until, now)
}

// accountBack ends the rest of an account that answered and lets waiting work go on.
func (e *Engine) accountBack(ctx context.Context, backend string) error {
	was, err := e.deps.Store.EndUsageLimit(ctx, backend, e.deps.Clock())
	if err != nil || !was {
		return err
	}
	e.noteBackend(ctx, eventBack, backend)
	if e.deps.Kick != nil {
		e.deps.Kick()
	}
	return nil
}

func (e *Engine) noteBackend(ctx context.Context, action, backend string) {
	err := e.deps.Store.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, SystemActor, action, "backend", backend, map[string]string{})
		return err
	})
	if err != nil {
		log.Printf("agentflow: note %s for %s: %v", action, backend, err)
	}
}

// checkUsedUp asks every used-up account that is due, each in the background. It runs on every tick.
func (e *Engine) checkUsedUp(ctx context.Context) {
	open, err := e.deps.Store.OpenUsageLimits(ctx)
	if err != nil || len(open) == 0 || e.deps.Runner == nil {
		return
	}
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return
	}
	for _, l := range open {
		if !usageCheckDue(l, usageCheckEvery(set), e.deps.Clock()) {
			continue
		}
		b, err := e.deps.Store.GetBackend(ctx, l.Backend)
		if err != nil || b.Retired || e.isSeatAPI(b.APIType) {
			continue // a seat cannot be asked without starting a session: its rest ends by itself
		}
		e.askUsedUp(ctx, b, l)
	}
}

// usageCheckDue reports whether an account is to be asked: every so often, and at its stated reset.
func usageCheckDue(l store.UsageLimit, every time.Duration, now time.Time) bool {
	at := now.UnixMilli()
	return at >= l.Checked+every.Milliseconds() || l.Resets > l.Checked && at >= l.Resets
}

// askUsedUp starts one tiny request in the background, unless the account is being asked already.
func (e *Engine) askUsedUp(ctx context.Context, b store.Backend, l store.UsageLimit) {
	if !e.claimCheck(b.Name, l.Model) {
		return
	}
	bg, finish, err := e.checkJobs.begin(ctx)
	if err != nil {
		e.releaseCheck(b.Name)
		return
	}
	go e.runUsageCheck(bg, finish, b, l)
}

func (e *Engine) runUsageCheck(ctx context.Context, finish func(), b store.Backend, l store.UsageLimit) {
	defer finish()
	c := e.checkOne(ctx, b, l.Model, false)
	var err error
	if c.OK {
		err = e.accountBack(ctx, b.Name)
	} else if ctx.Err() == nil {
		err = e.noteUsedUp(ctx, b.Name, l.Model, c.Message)
	}
	e.releaseCheck(b.Name)
	if err != nil {
		log.Printf("agentflow: usage check of %s: %v", b.Name, err)
	}
	if c.OK {
		_ = e.Advance(ctx)
		_ = e.AdvancePlans(ctx)
	}
}

// claimCheck marks an account as being checked; false means a check is running already.
func (e *Engine) claimCheck(backend, mdl string) bool {
	e.checks.mu.Lock()
	defer e.checks.mu.Unlock()
	if _, busy := e.checks.running[backend]; busy {
		return false
	}
	if e.checks.running == nil {
		e.checks.running = map[string]string{}
	}
	e.checks.running[backend] = mdl
	return true
}

func (e *Engine) releaseCheck(backend string) {
	e.checks.mu.Lock()
	defer e.checks.mu.Unlock()
	delete(e.checks.running, backend)
}

func (e *Engine) usageCheckRunning(backend string) bool {
	e.checks.mu.Lock()
	defer e.checks.mu.Unlock()
	_, busy := e.checks.running[backend]
	return busy
}

// answered clears what a model's failures left behind, now that it did a stage. An answer to a stage that
// began before the account was used up says nothing about the account.
func (e *Engine) answered(ctx context.Context, st model.Stage) error {
	open, err := e.deps.Store.OpenUsageLimits(ctx)
	if err != nil {
		return err
	}
	for _, l := range open {
		if l.Backend != st.Backend {
			continue
		}
		if st.Started < l.UsedUp {
			return nil
		}
		if err := e.accountBack(ctx, st.Backend); err != nil {
			return err
		}
	}
	_, err = e.deps.Store.ClearModelRest(ctx, st.Backend, st.Model)
	return err
}

// cutOffSession is the provider's session of the review just before st, when the account ran out in the
// middle of it and st is the same review again (R15). Only Claude Code keeps a session after its run.
func (e *Engine) cutOffSession(ctx context.Context, st model.Stage, apiType string) string {
	if st.Role != rolePlanReviewer || !runner.KeepsSessions(apiType) {
		return ""
	}
	stages, err := e.deps.Store.ListEffortStages(ctx, st.Effort)
	if err != nil {
		return ""
	}
	var before model.Stage
	for _, s := range stages {
		if s.ID < st.ID {
			before = s
		}
	}
	if before.Role != st.Role || before.PromptRef != st.PromptRef || before.Outcome != OutcomeInfraUsageTapped || before.Backend != st.Backend || before.Model != st.Model {
		return ""
	}
	session, err := e.deps.Store.StageSession(ctx, before.ID)
	if err != nil {
		return ""
	}
	return session
}

// resumePrompt is what a cut-off review is told when it carries on.
func resumePrompt() (string, error) { return prompts.Load(prompts.Resume) }
