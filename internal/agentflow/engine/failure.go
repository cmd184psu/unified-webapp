package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const (
	// DefaultMaxPolicyViolations is how many git-policy violations halt a
	// task as needs_attention (GIT5) unless Deps.MaxPolicyViolations says
	// otherwise. It is a constant, not a setting: the settings table has no
	// such key.
	DefaultMaxPolicyViolations = 3

	infraBackoffBase = 10 * time.Second
	infraBackoffCap  = 5 * time.Minute
)

// seatBusyRepickAfter is how long a stage turned away by a busy or resting seat waits before it
// is submitted again (a variable so a test can shorten it).
var seatBusyRepickAfter = 20 * time.Second

// limitsFor is the effective limits the task status is derived with. The
// dispatcher, the effort completion check and the failure policy must all use
// it, or they would disagree on when a task is halted.
func (e *Engine) limitsFor(set store.Settings) model.Limits {
	maxViol := e.deps.MaxPolicyViolations
	if maxViol == 0 {
		maxViol = DefaultMaxPolicyViolations
	}
	return model.Limits{
		MaxAttempts: set.MaxAttempts, StuckThreshold: set.StuckThreshold,
		MaxInfraRetries: set.MaxInfraRetries, MaxPolicyViolations: maxViol,
	}
}

// infraBackoff is the wait before the retry that follows strikes earlier
// infrastructure failures: 10 s, doubling, capped at 5 min (AT7).
func infraBackoff(strikes int) time.Duration {
	d := infraBackoffBase
	for i := 0; i < strikes && d < infraBackoffCap; i++ {
		d *= 2
	}
	return min(d, infraBackoffCap)
}

// failAttempt closes the attempt a failed chain stage ended (AT2, AT4, AT5,
// AT6, AT10, GIT5). The next attempt is not started here: the task derives
// repair (or a halted status) and the dispatcher takes it from there, honoring
// the project's run state.
func (e *Engine) failAttempt(ctx context.Context, c *chain, f Failure) error {
	outcome, fp, result := model.OutcomeFailed, "", "failed ("+string(f.Kind)+")"
	switch f.Kind {
	case FailBlocked:
		if nf := neededFiles(f.Stage, c.task); len(nf) > 0 {
			// A request for files outside the list is the owner's call, not another model's
			// (AF-13): the task stops as needs_input showing the files and reasons.
			outcome, result = model.OutcomeBlocked, "needs files outside its list: "+strings.Join(neededPaths(nf), ", ")
		} else if f.Stage.Role == "worker" && !e.blockedBefore(ctx, c) && !e.resolverOn(ctx, c.proj) {
			// A first claim of being blocked is often a weak model's mistake (an invented
			// path, a missing file that exists): another model gets the task before the
			// owner is asked (H12). It is a failed attempt with its own fingerprint.
			fp, result = "blocked", "claimed to be blocked; another model will check"
		} else {
			outcome, result = model.OutcomeBlocked, "blocked"
		}
	case FailViolation:
		outcome, result = model.OutcomePolicyViolation, "broke the git policy (reverted)"
	default:
		fp = fingerprintOf(f)
		if f.Kind == FailReview {
			if prev := e.repeatedReview(ctx, c, f.Stage); prev != "" {
				fp = prev // the same finding again, in other words
			}
		}
	}
	if err := e.appendProgress(ctx, c, result); err != nil {
		return err
	}
	if outcome == model.OutcomeBlocked {
		reason := blockedReason(f.Stage)
		if nf := neededFiles(f.Stage, c.task); len(nf) > 0 {
			reason = needsFilesReason(nf)
		}
		if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, reason); err != nil {
			return err
		}
	}
	if err := e.deps.Store.FinishAttempt(ctx, c.att.ID, outcome, fp, c.reviewerModel()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil
		}
		return err
	}
	// R4: a needed file whose only unfinished owners depend on this task cannot be done
	// by them first, so allow it without the owner.
	if outcome == model.OutcomeBlocked {
		if nf := neededFiles(f.Stage, c.task); len(nf) > 0 {
			var allow []string
			for _, n := range nf {
				owner, _, dependent, err := e.fileOwnerForAllow(ctx, c.eff, c.task, []schema.NeededFile{n})
				if err == nil && owner.ID == 0 && dependent {
					allow = append(allow, n.Path)
				}
			}
			if len(allow) > 0 {
				allowed, err := e.AllowFiles(ctx, SystemActor, c.task.ID, allow)
				if err == nil {
					_ = e.noteEffort(ctx, SystemActor, "auto_allow_files", c.eff.ID, map[string]any{"task": c.task.Key, "files": allowed, "dependent_owner": true})
					return nil
				}
			}
		}
	}
	// AF-17 auto-allow files: if the task stopped on needs_files and every
	// requested path is safe, allow them and retry in the same worktree.
	if outcome == model.OutcomeBlocked {
		if nf := neededFiles(f.Stage, c.task); len(nf) > 0 && e.autoAllowFiles(ctx, c.proj.Slug) && e.safeNeededFiles(ctx, c.eff.ID, c.task, nf) {
			allowed, err := e.AllowFiles(ctx, SystemActor, c.task.ID, nil)
			if err == nil {
				_ = e.noteEffort(ctx, SystemActor, "auto_allow_files", c.eff.ID, map[string]any{"task": c.task.Key, "files": allowed})
				return nil
			}
		}
	}
	// AF-17 auto-replan: a blocked task whose reason quotes an FRD constraint it
	// cannot satisfy becomes one attention item instead of retrying.
	if outcome == model.OutcomeBlocked && e.autoReplan(ctx, c.proj.Slug) {
		reason := blockedReason(f.Stage)
		if nf := neededFiles(f.Stage, c.task); len(nf) > 0 {
			reason = needsFilesReason(nf)
		}
		if frd, _, err := e.effortFRD(ctx, c.eff.ID); err == nil {
			if q := contradictionQuote(reason, frd); q != "" {
				_ = e.noteEffort(ctx, SystemActor, "auto_replan", c.eff.ID, map[string]any{"task": c.task.Key, "quote": q})
			}
		}
	}
	return e.explainHalt(ctx, c)
}

// blockedBefore says the attempt before this one already ended with a worker's
// claim of being blocked, so a second claim goes to the owner.
func (e *Engine) blockedBefore(ctx context.Context, c *chain) bool {
	atts, err := e.deps.Store.ListAttempts(ctx, c.task.ID)
	if err != nil {
		return true // cannot tell: do not hide a block from the owner
	}
	for _, a := range atts {
		if a.N == c.att.N-1 {
			return a.Fingerprint == string(FailBlocked)
		}
	}
	return false
}

// explainHalt puts the reason on a task that this attempt just halted, so the
// operator sees why without reading attempts (needs_input already carries the
// worker's own words).
func (e *Engine) explainHalt(ctx context.Context, c *chain) error {
	set, err := e.deps.Store.EffectiveSettings(ctx, c.proj.Slug)
	if err != nil {
		return err
	}
	lim := e.limitsFor(set)
	status, err := e.deps.Store.TaskStatuses(ctx, c.eff.ID, lim)
	if err != nil {
		return err
	}
	// A task parked in needs repair (for example a refused merge that dropped
	// lines) already carries its own reason; do not overwrite it with a generic
	// halt message.
	task, terr := e.deps.Store.GetTask(ctx, c.task.ID)
	if terr == nil && task.NeedsRepairReason != "" && status[c.task.Key] == model.StatusNeedsAttention {
		if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, task.NeedsRepairReason); err != nil {
			return err
		}
		if st := status[c.task.Key]; st == model.StatusStuck || st == model.StatusExhausted {
			return e.yoloRetry(ctx, c)
		}
		return nil
	}
	var reason string
	switch status[c.task.Key] {
	case model.StatusStuck:
		reason = fmt.Sprintf("stuck: the same failure %d times in a row", lim.StuckThreshold)
	case model.StatusExhausted:
		reason = fmt.Sprintf("exhausted: %d attempts used", lim.MaxAttempts)
	case model.StatusNeedsAttention:
		reason = fmt.Sprintf("needs attention: %d git policy violations", lim.MaxPolicyViolations)
	default:
		return nil
	}
	if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, reason); err != nil {
		return err
	}
	if st := status[c.task.Key]; st == model.StatusStuck || st == model.StatusExhausted {
		return e.yoloRetry(ctx, c)
	}
	return nil
}

// handleInfra deals with an attempt whose newest stage ended in an
// infrastructure failure (AT7). The attempt stays open and the stage is
// repeated, on another eligible backend when there is one, after an
// exponential backoff; each failure is one strike against max_infra_retries
// and the strike that reaches the limit halts the task as needs_attention.
// A stop, brake or restart (infra:cancel, infra:lost) is not the backend's
// fault: it counts nothing and is left to reconcile, which abandons the
// attempt. A stage rerouted off a retired backend (infra:rerouted) counts
// nothing either and is submitted again at once. It reports whether it changed anything.
func (e *Engine) handleInfra(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	if !e.autoRetry(ctx, c.proj.Slug) {
		return true, e.haltInfra(ctx, c, last, 0, 0)
	}
	if last.Outcome == OutcomeInfraCancel || last.Outcome == OutcomeInfraLost {
		return false, nil
	}
	if last.Outcome == OutcomeInfraRerouted {
		// Its backend was retired: not a failure, so no strike and no backoff.
		return true, e.resubmit(ctx, c, last)
	}
	if last.Outcome == OutcomeInfraSeatBusy {
		// A busy or resting seat is nobody's fault and not the task's: no strike, and the attempt
		// is kept (a cancel would abandon it and start a fresh one). The stage is submitted again
		// after a short wait.
		due := time.UnixMilli(last.Finished).Add(seatBusyRepickAfter)
		if wait := due.Sub(e.deps.Clock()); wait > 0 {
			e.advanceAfter(last.ID, wait)
			return false, nil
		}
		return true, e.resubmit(ctx, c, last)
	}
	if last.Outcome == OutcomeInfraSeatInUse {
		// In use elsewhere is nobody's fault: no strike, and the stage is resubmitted at once.
		return true, e.resubmit(ctx, c, last)
	}
	if last.Outcome == OutcomeInfraRateLimit || last.Outcome == OutcomeInfraUsageTapped {
		// A rate limit is nobody's fault and not the task's: the model is resting (noteRest),
		// so the stage goes to another model, or waits for one, and no strike is spent.
		return true, e.resubmit(ctx, c, last)
	}
	if last.Outcome == OutcomeInfraUnreachable || last.Outcome == OutcomeInfraCredential {
		// A host that does not answer is nobody's fault and not the task's:
		// no strike, no backoff and no halt (H8). The backend is suspended
		// until it answers, and the stage goes to another backend, or waits.
		if err := e.resubmit(ctx, c, last); err != nil {
			return false, err
		}
		stages, err := e.deps.Store.ListAttemptStages(ctx, c.att.ID)
		return err == nil && len(stages) > 0 && stages[len(stages)-1].ID != last.ID, err
	}
	s := e.deps.Store
	if last.Outcome == OutcomeInfraUnparseable && last.Role == "reviewer" {
		// An unreadable review is the reviewer model's fault: another reviewer
		// takes it at once and the infrastructure budget is not spent, but
		// not forever (H14).
		n := 0
		for _, st := range c.stages {
			if st.Role == "reviewer" && st.Outcome == OutcomeInfraUnparseable {
				n++
			}
		}
		if n <= 2 {
			if err := e.resubmit(ctx, c, last); err != nil {
				return false, err
			}
			stages, err := s.ListAttemptStages(ctx, c.att.ID)
			return err == nil && len(stages) > 0 && stages[len(stages)-1].ID != last.ID, err
		}
	}
	if last.Outcome == OutcomeInfraContext {
		// A model cut off by a full context window is not at fault and a retry
		// on the same model would fill it again: another model takes it at
		// once and the infrastructure budget is not spent, but not forever.
		n := 0
		for _, st := range c.stages {
			if st.Outcome == OutcomeInfraContext {
				n++
			}
		}
		if n <= 2 {
			if err := e.resubmit(ctx, c, last); err != nil {
				return false, err
			}
			stages, err := s.ListAttemptStages(ctx, c.att.ID)
			return err == nil && len(stages) > 0 && stages[len(stages)-1].ID != last.ID, err
		}
	}
	set, err := s.EffectiveSettings(ctx, c.proj.Slug)
	if err != nil {
		return false, err
	}
	strikes, err := e.infraStrikes(ctx, c)
	if err != nil {
		return false, err
	}
	limit := set.MaxInfraRetries
	if limit > 0 && strikes >= limit {
		return true, e.haltInfra(ctx, c, last, strikes, limit)
	}
	if limit > 0 && strikes+1 >= limit {
		if err := s.RecordInfraRetry(ctx, c.task.ID, last.ID, last.Outcome); err != nil {
			return false, err
		}
		return true, e.haltInfra(ctx, c, last, strikes+1, limit)
	}
	due := time.UnixMilli(last.Finished).Add(infraBackoff(strikes))
	if wait := due.Sub(e.deps.Clock()); wait > 0 {
		e.advanceAfter(last.ID, wait)
		return false, nil
	}
	if last.Role == "reviewer" || last.Role == "worker" {
		// A waiting candidate spends nothing. Queuing its successor also records
		// the strike, so a restart cannot separate these two writes.
		return e.resubmitModel(ctx, c, last, true)
	}
	if err := e.resubmit(ctx, c, last); err != nil {
		return false, err
	}
	return true, s.RecordInfraRetry(ctx, c.task.ID, last.ID, last.Outcome)
}

// infraStrikes counts the task's infrastructure retries since its last reset.
func (e *Engine) infraStrikes(ctx context.Context, c *chain) (int, error) {
	ins, err := e.deps.Store.TaskInputs(ctx, c.eff.ID)
	if err != nil {
		return 0, err
	}
	for _, in := range ins {
		if in.Key != c.task.Key {
			continue
		}
		var cut int64
		for _, r := range in.Resets {
			cut = max(cut, r.AfterInfraID)
		}
		n := 0
		for _, id := range in.InfraIDs {
			if id > cut {
				n++
			}
		}
		return n, nil
	}
	return 0, nil
}

// haltInfra gives up on the attempt: it is abandoned (it never counts) and the
// task derives needs_attention from the retry count.
func (e *Engine) haltInfra(ctx context.Context, c *chain, last model.Stage, strikes, limit int) error {
	reason := fmt.Sprintf("needs attention: %d infrastructure failures (limit %d); last: %s on %s: %s",
		strikes, limit, last.Outcome, last.Backend, clip(last.RawOutput, maxEntryDetail))
	if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, reason); err != nil {
		return err
	}
	return e.finishAttempt(ctx, c, model.OutcomeAbandoned)
}

// resubmit repeats a stage that ended in infra failure as a new stage of the
// same attempt, preferring a backend other than the one that failed.
func (e *Engine) resubmit(ctx context.Context, c *chain, last model.Stage) error {
	switch last.Role {
	case "verify":
		return e.submitVerify(ctx, c, last)
	case "merge":
		return e.submitMerge(ctx, c, last)
	case "merger":
		// A crashed merger is retried from the merger candidate list, never
		// from the worker list the generic path below would pick.
		return e.resubmitMerger(ctx, c, last)
	}
	_, err := e.resubmitModel(ctx, c, last, false)
	return err
}

// skipQueueSeats takes every terminal seat out of the pick when one of them was the backend that
// found the task too big: they all read a task the same way, so another one is no help.
func skipQueueSeats(v *view, failed string) {
	const seatType = "freebuff_seat"
	wasSeat := false
	for _, b := range v.snap.Backends {
		wasSeat = wasSeat || b.Name == failed && b.APIType == seatType
	}
	if !wasSeat {
		return
	}
	for _, b := range v.snap.Backends {
		if b.APIType == seatType {
			v.down[b.Name] = true
		}
	}
}

// failedBackends are the backends a retry of last stays away from: the one that just failed,
// then every other one that has failed this role in this attempt. A cancel is not a failure of
// the backend, so an earlier one does not count; the last stage's backend is always listed.
func failedBackends(stages []model.Stage, last model.Stage) []string {
	failed := []string{last.Backend}
	for _, st := range stages {
		if st.Role == last.Role && strings.HasPrefix(st.Outcome, "infra:") && st.Outcome != OutcomeInfraCancel &&
			!slices.Contains(failed, st.Backend) {
			failed = append(failed, st.Backend)
		}
	}
	return failed
}

// resubmitModel reports whether an eligible candidate was admitted.
func (e *Engine) resubmitModel(ctx context.Context, c *chain, last model.Stage, charge bool) (bool, error) {
	pick := func(avoid []string, skipModel bool) (Pick, string, error) {
		v, err := e.newView(ctx)
		if err != nil {
			return Pick{}, "", err
		}
		for _, name := range avoid {
			if name != "" {
				v.down[name] = true // like a backend in cooldown: try the others first
			}
		}
		if last.Outcome == OutcomeInfraContext {
			skipQueueSeats(v, last.Backend)
		}
		unusable := last.Outcome == OutcomeInfraUnparseable || last.Outcome == OutcomeInfraContext ||
			last.Outcome == OutcomeInfraTimeout // a model that stalled
		if skipModel && unusable && last.Model != "" {
			v.avoid = map[string]bool{last.Model: true} // an unreadable or stalled reply: another model, not another try of the same one
		}
		if last.Role == "reviewer" && skipModel {
			for _, st := range c.stages { // a panel member that failed is replaced by a model that has not yet passed
				if st.Role == "reviewer" && st.Outcome == OutcomePass && st.Model != "" {
					if v.avoid == nil {
						v.avoid = map[string]bool{}
					}
					v.avoid[st.Model] = true
				}
			}
		}
		if last.Role == "reviewer" {
			pk, why := reviewerFor(v, c.proj, c.workerBackend(), c.workerModel(), true)
			return pk, why, nil
		}
		e.needFor(v, c.proj, c.task)
		pk, why := pickWorker(v, c.proj, nil, 0, e.workerRequirements(c.proj.Slug, c.eff.ID, c.task))
		return pk, why, nil
	}
	failed := failedBackends(c.stages, last)
	pk, why, err := pick(failed, true)
	if err == nil && why != "" && len(failed) > 1 {
		pk, why, err = pick([]string{last.Backend}, true) // only failed ones left: avoid just the last
	}
	if err == nil && why != "" {
		pk, why, err = pick(nil, true) // nowhere else to go: try the same backend again
	}
	if err == nil && why != "" {
		pk, why, err = pick(nil, false) // no other model could serve: let the same one try again
	}
	if err != nil {
		return false, err
	}
	if why != "" {
		return false, e.deps.Store.SetWaitingReason(ctx, c.task.ID, why)
	}
	sp := store.StageSpec{Attempt: c.att.ID, Role: last.Role, Backend: pk.Backend, Model: pk.Model, QueueHash: last.QueueHash, ModelRetryOf: last.ID, ChargeInfraRetry: charge}
	if _, _, err := e.Submit(ctx, BackendLane(pk.Backend), sp, c.payload(last.QueueHash)); err != nil {
		return false, err
	}

	return true, nil
}

// resubmitMerger retries an infrastructure-failed merger with the next merger
// candidate, bounded by mergerTryLimit like a semantically failed merger:
// the generic resubmit below would pick from the worker list and retry
// without bound, crashing every time on the same conflict. When no merger
// candidate is left the task needs a human instead of another crash. The
// caller (handleInfra) already waited out the backoff before calling.
func (e *Engine) resubmitMerger(ctx context.Context, c *chain, last model.Stage) error {
	if c.eff.ID == 0 {
		return e.noteMergerSkipOnce(ctx, c, "no effort for merger")
	}
	started, waiting, err := e.startOneMerger(ctx, c, last)
	if err != nil {
		return err
	}
	if started || waiting {
		return nil
	}
	if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, "merge conflict needs a human: no merger candidate left"); err != nil {
		return err
	}
	return e.fail(ctx, c, Failure{Kind: FailMerge, Stage: last})
}

// advanceAfter schedules one Advance for when a backoff ends. The reconcile
// tick would pick the retry up anyway; this only keeps a 10 s backoff from
// costing a whole tick. Timers are stopped by Close.
func (e *Engine) advanceAfter(stage int64, d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.retryTimers == nil || e.retryTimers[stage] != nil {
		return
	}
	e.retryTimers[stage] = time.AfterFunc(d, func() {
		e.mu.Lock()
		delete(e.retryTimers, stage)
		e.mu.Unlock()
		_ = e.Advance(context.Background())
		_ = e.AdvancePlans(context.Background())
	})
}

// auditViolations records a policy violation in the audit log (GIT5).
func (e *Engine) auditViolations(ctx context.Context, st model.Stage, viols []gitsvc.Violation) error {
	items := make([]map[string]string, len(viols))
	for i, v := range viols {
		items[i] = map[string]string{"kind": v.Kind, "detail": v.Detail}
	}
	return e.deps.Store.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, SystemActor, "policy.violation", "stage", strconv.FormatInt(st.ID, 10),
			map[string]any{"attempt": st.Attempt, "role": st.Role, "backend": st.Backend, "violations": items})
		return err
	})
}
