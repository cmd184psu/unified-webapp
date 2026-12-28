package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/botchat"
	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The operator's actions on halted work (AT9). Each one is audited with the
// actor by the store call it makes (task.reset, queue.edit_task,
// task.override) or, for AbandonEffort, by an effort.abandon event.

// overrideDeliveryMu serialises override deliveries so two concurrent
// deliveries of the same (or different) tasks cannot interleave their
// commit/merge with each other.
var overrideDeliveryMu sync.Mutex

// overrideDeliveryByEngine records, per engine instance, the attempt IDs that
// were explicitly queued for delivery by Override with action "deliver". Only
// those attempts' merge stages are allowed to finish on a stopped project
// (see advanceAttempt). Keying by engine instance avoids cross-test pollution
// from package-global attempt IDs.
var overrideDeliveryByEngine = map[*Engine]map[int64]struct{}{}
var overrideDeliveryByEngineMu sync.Mutex

func markOverrideDelivery(e *Engine, attID int64) {
	overrideDeliveryByEngineMu.Lock()
	defer overrideDeliveryByEngineMu.Unlock()
	if overrideDeliveryByEngine[e] == nil {
		overrideDeliveryByEngine[e] = map[int64]struct{}{}
	}
	overrideDeliveryByEngine[e][attID] = struct{}{}
}

func isOverrideDelivery(e *Engine, attID int64) bool {
	overrideDeliveryByEngineMu.Lock()
	defer overrideDeliveryByEngineMu.Unlock()
	if overrideDeliveryByEngine[e] == nil {
		return false
	}
	_, ok := overrideDeliveryByEngine[e][attID]
	return ok
}

// locateTask finds a task in the active efforts of its project.
func (e *Engine) locateTask(ctx context.Context, id int64) (store.Project, model.Effort, model.Task, error) {
	s := e.deps.Store
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return store.Project{}, model.Effort{}, model.Task{}, err
	}
	for _, p := range projects {
		efforts, err := s.ActiveEfforts(ctx, p.Slug)
		if err != nil {
			return store.Project{}, model.Effort{}, model.Task{}, err
		}
		for _, ef := range efforts {
			tasks, err := s.ListTasks(ctx, ef.ID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return store.Project{}, model.Effort{}, model.Task{}, err
			}
			for _, t := range tasks {
				if t.ID == id {
					return p, ef, t, nil
				}
			}
		}
	}
	return store.Project{}, model.Effort{}, model.Task{}, fmt.Errorf("task %d in an active effort: %w", id, store.ErrNotFound)
}

// Retry resets a halted task's counters so the dispatcher starts it again
// (AT9). A clean retry also removes the task's worktree and branch, so its
// first attempt starts from the integration branch; otherwise the worktree is
// reused. Either way the first new attempt is a normal one.
func (e *Engine) Retry(ctx context.Context, actor string, task int64, clean bool) error {
	s := e.deps.Store
	proj, ef, t, err := e.locateTask(ctx, task)
	if err != nil {
		return err
	}
	set, err := s.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return err
	}
	atts, err := s.ListAttempts(ctx, task)
	if err != nil {
		return err
	}
	if clean {
		// Halted tasks have no open attempt, so nothing can start in the
		// worktree between its removal and the reset. Check halted first so a
		// refused retry removes nothing.
		status, err := s.TaskStatuses(ctx, ef.ID, e.limitsFor(set))
		if err != nil {
			return err
		}
		if st := status[t.Key]; !st.Halted() {
			return fmt.Errorf("task %d is %s, not halted: %w", task, st, store.ErrConflict)
		}
		// Rebuild and verify the worktree at the current integration head
		// (D9, FR6) instead of the legacy remove-and-reset path. A refused
		// retry parks the task in needs repair and returns its reason; the
		// counters are not reset and the dispatcher is not woken.
		if err := e.retryClean(ctx, task); err != nil {
			return err
		}
		// retryClean may have cleared a needs-repair reason that was the only
		// thing keeping a no-attempt task halted; in that case ResetTask has
		// nothing to reset and reports ErrConflict, which is success here.
	}
	if err := s.ResetTask(ctx, actor, task, clean, e.limitsFor(set)); err != nil {
		// Only a clean retry that just rebuilt the worktree may legitimately
		// find the task no longer halted (it had no attempts to reset).
		if !(clean && errors.Is(err, store.ErrConflict)) {
			return err
		}
	}
	// ResetTask abandoned any open attempt; its stages must not run on.
	for _, a := range atts {
		if a.Outcome == "" {
			if err := e.cancelAttemptStages(ctx, a.ID); err != nil {
				return err
			}
		}
	}
	if err := s.SetWaitingReason(ctx, task, ""); err != nil {
		return err
	}
	e.runs.kick()
	return nil
}

// EditTask saves a new definition of one task. The queue's hash is recomputed
// and the queue returns to draft, so stages carrying the old hash are
// discarded without counting (QA2). An effort that had an approved queue goes
// back to queue_draft until the new hash is approved.
func (e *Engine) EditTask(ctx context.Context, actor string, effort int64, def model.TaskDef) (model.Queue, error) {
	q, err := e.deps.Store.EditTask(ctx, actor, effort, def)
	if err != nil {
		return q, err
	}
	for range 3 {
		ef, err := e.deps.Store.GetEffort(ctx, effort)
		if err != nil {
			return q, err
		}
		switch ef.Status {
		case model.EffortQueueAppr, model.EffortRunning, model.EffortPaused:
		default:
			return q, nil
		}
		// Conditional on the status just read, so a concurrent transition is
		// re-read rather than overwritten.
		changed, err := e.deps.Store.UpdateEffortStatusIf(ctx, actor, effort, ef.Status, model.EffortQueueDraft)
		if err != nil || changed {
			return q, err
		}
	}
	return q, nil
}

// EditTaskAndResume is EditTask for a queue the person had already approved: the
// edit is itself the review of the new definition, so the new queue is approved at
// once (pinned to the hash the edit produced) and a run that was going carries on.
// An effort that was still in queue_draft is only edited: nothing was approved to renew.
func (e *Engine) EditTaskAndResume(ctx context.Context, actor string, effort int64, def model.TaskDef) (model.Queue, error) {
	before, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return model.Queue{}, err
	}
	q, err := e.EditTask(ctx, actor, effort, def)
	if err != nil {
		return q, err
	}
	switch before.Status {
	case model.EffortQueueAppr, model.EffortRunning, model.EffortPaused:
	default:
		return q, nil
	}
	if q, err = e.approveQueue(ctx, actor, effort, q.Hash); err != nil {
		return q, err
	}
	if err := e.stopStaleStages(ctx, before); err != nil {
		return q, err
	}
	if before.Status == model.EffortRunning {
		if err := e.runs.Start(ctx, actor, before.Project); err != nil {
			return q, err
		}
	}
	return q, nil
}

// stopStaleStages ends the running stages of an effort whose task was changed under them. What they make would be
// thrown away at the end, so the task starts again at once with its new text.
func (e *Engine) stopStaleStages(ctx context.Context, ef model.Effort) error {
	stages, err := e.deps.Store.OpenTaskStages(ctx, ef.ID)
	if err != nil {
		return err
	}
	for _, st := range stages {
		stale, err := e.stale(ctx, StagePayload{Stage: st.ID, Project: ef.Project, Effort: ef.ID})
		if err == nil && stale {
			err = e.cancelAttemptStages(ctx, st.Attempt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Override marks a halted task passed by a human decision (AT9). Its
// dependents unblock, and the effort completes if it was the last open task.
// The task's worktree and branch are removed; its work is not merged.
func (e *Engine) Override(ctx context.Context, actor string, task int64, reason string, action ...string) error {
	chosen := ""
	if len(action) > 0 && action[0] != "" {
		chosen = strings.ToLower(strings.TrimSpace(action[0]))
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "overridden by operator"
	}
	switch chosen {
	case "", "deliver", "skip", "cancel":
	default:
		return fmt.Errorf("task %d: unknown override action %q: %w", task, chosen, store.ErrConflict)
	}

	s := e.deps.Store
	proj, ef, t, err := e.locateTask(ctx, task)
	if err != nil {
		return err
	}
	set, err := s.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return err
	}
	status, err := s.TaskStatuses(ctx, ef.ID, e.limitsFor(set))
	if err != nil {
		return err
	}
	if st := status[t.Key]; !st.Halted() {
		return fmt.Errorf("task %d is %s, not halted: %w", task, st, store.ErrConflict)
	}

	// cancel: end the override request without changing task or work state.
	if chosen == "cancel" {
		return nil
	}

	// Dependents of this task.
	tasks, err := s.ListTasks(ctx, ef.ID)
	if err != nil {
		return err
	}
	var dependents []model.Task
	for _, o := range tasks {
		for _, d := range o.DependsOn {
			if d == t.Key {
				dependents = append(dependents, o)
				break
			}
		}
	}

	// Undelivered work: detected from Git state (pending worktree changes or
	// task commits absent from integration), not from attempt history.
	atts, err := s.ListAttempts(ctx, task)
	if err != nil {
		return err
	}
	hasUndelivered := false
	if e.deps.Git != nil {
		wt := e.taskWorktreePath(proj.Slug, ef.ID, t)
		if info, err := os.Stat(wt); err == nil && info.IsDir() {
			base := ""
			if b, rerr := os.ReadFile(e.baseCommitFile(t.ID)); rerr == nil {
				base = strings.TrimSpace(string(b))
			}
			if base == "" {
				hasUndelivered = true
			} else {
				clean, cerr := e.deps.Git.CleanAt(ctx, proj.RepoPath, wt, base)
				if cerr != nil || !clean {
					hasUndelivered = true
				}
			}
		}
		branch := gitsvc.TaskBranch(effortName(ef.ID), taskName(t))
		intBranch := joinBranch(ef, t)
		if intBranch != "" {
			anc, aerr := gitAncestor(ctx, proj.RepoPath, "refs/heads/"+branch, "refs/heads/"+intBranch)
			if aerr == nil && !anc {
				hasUndelivered = true
			}
		}
	} else {
		hasUndelivered = len(atts) > 0
		if hasUndelivered {
			last := atts[len(atts)-1]
			if last.Outcome == model.OutcomePassed || last.Outcome == model.OutcomeAbandoned {
				hasUndelivered = false
			}
		}
	}

	if hasUndelivered && len(dependents) > 0 && chosen == "" {
		return fmt.Errorf("task %d has undelivered work and dependents: choose deliver, skip or cancel: %w", task, store.ErrConflict)
	}

	// deliver: hand the last attempt's verified work to the engine's merge step
	// (submitMerge), which already serialises merges on the merge lane. Override
	// returns once the merge stage is queued; the normal pipeline finishes the
	// attempt. Delivery requires a passing verification for the work being
	// delivered, plus an unchanged (clean) worktree whose HEAD is the commit
	// verify ran on; otherwise refuse with a conflict error naming the
	// condition that failed.
	delivered := false
	if chosen == "deliver" {
		if e.deps.Git == nil || len(atts) == 0 {
			return fmt.Errorf("task %d: delivery requires a passing verification: %w", task, store.ErrConflict)
		}
		last := atts[len(atts)-1]
		stages, err := s.ListAttemptStages(ctx, last.ID)
		if err != nil {
			return err
		}
		// Only the last verify stage authorizes delivery; an earlier pass must
		// not authorize changes made afterward.
		lastVerifyIdx := -1
		for i, st := range stages {
			if st.Role == "verify" {
				lastVerifyIdx = i
			}
		}
		if lastVerifyIdx < 0 || !verifyPassed(stages[lastVerifyIdx]) {
			return fmt.Errorf("task %d: delivery requires a passing verification: %w", task, store.ErrConflict)
		}
		vs := stages[lastVerifyIdx]
		wt := e.taskWorktreePath(proj.Slug, ef.ID, t)
		if vs.InputHash == "" {
			return fmt.Errorf("task %d: delivery requires HEAD to be the verified commit: %w", task, store.ErrConflict)
		}
		// Worktree must be clean (no uncommitted changes).
		head, herr := e.deps.Git.Head(ctx, wt)
		if herr != nil {
			return fmt.Errorf("task %d: delivery requires a clean worktree: %w", task, store.ErrConflict)
		}
		clean, cerr := e.deps.Git.CleanAt(ctx, proj.RepoPath, wt, head.Commit)
		if cerr != nil || !clean {
			return fmt.Errorf("task %d: delivery requires a clean worktree: %w", task, store.ErrConflict)
		}
		// HEAD must be the commit that verify ran on.
		cur, ihErr := e.stageInputHash(ctx, proj.Slug, vs)
		if ihErr != nil || cur != vs.InputHash {
			return fmt.Errorf("task %d: delivery requires HEAD to be the verified commit: %w", task, store.ErrConflict)
		}

		// Reopen the (closed) attempt so the normal pipeline can advance it
		// through the merge stage. Preserve its prior state if queueing fails.
		reopened := false
		priorOutcome := last.Outcome
		priorFingerprint := last.Fingerprint

		// Serialize reopening the attempt and queuing the merge with the
		// engine's Advance lock so Advance cannot process the reopened
		// attempt's previous stage during the handoff.
		e.advMu.Lock()
		if priorOutcome != "" {
			if err := s.WithTx(ctx, func(tx *sql.Tx) error {
				res, err := tx.ExecContext(ctx, `UPDATE attempts SET outcome = '', fingerprint = '', finished = 0 WHERE id = ? AND outcome != ''`, last.ID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 0 {
					return fmt.Errorf("attempt %d: %w", last.ID, store.ErrConflict)
				}
				return nil
			}); err != nil {
				e.advMu.Unlock()
				return err
			}
			reopened = true
		}

		overrideDeliveryMu.Lock()
		if _, _, err := e.ensureIntegration(ctx, proj, ef.ID); err != nil {
			if reopened {
				_ = s.FinishAttempt(ctx, last.ID, priorOutcome, priorFingerprint, last.ReviewerModel)
			}
			overrideDeliveryMu.Unlock()
			e.advMu.Unlock()
			return err
		}
		ch := &chain{proj: proj, eff: ef, task: t, att: last, stages: stages}
		if err := e.submitMerge(ctx, ch, vs); err != nil {
			if reopened {
				_ = s.FinishAttempt(ctx, last.ID, priorOutcome, priorFingerprint, last.ReviewerModel)
			}
			overrideDeliveryMu.Unlock()
			e.advMu.Unlock()
			return err
		}
		markOverrideDelivery(e, last.ID)
		overrideDeliveryMu.Unlock()
		e.advMu.Unlock()

		delivered = true

		// Queueing succeeded: return success before any fallible post-queue
		// update or synchronous advancement. The normal pipeline finishes the
		// attempt and merges.
		_ = s.SetWaitingReason(ctx, task, "")
		e.runs.kick()
		return nil
	}

	// skip: record a work-not-delivered marker shown to dependents and in the
	// release notes, atomically with the override.
	skipRecorded := false
	if chosen == "skip" {
		depIDs := make([]int64, 0, len(dependents))
		for _, dep := range dependents {
			depIDs = append(depIDs, dep.ID)
		}
		marker := "work not delivered (overridden): " + reason
		note := "Note: dependency " + t.Key + " was overridden with work not delivered."
		if err := s.WithTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `INSERT INTO progress_log (task, attempt, entry, at) VALUES (?, ?, ?, ?)`, task, nil, marker, time.Now().UnixMilli()); err != nil {
				return err
			}
			for _, depID := range depIDs {
				res, err := tx.ExecContext(ctx, `UPDATE tasks SET prompt = prompt || ? WHERE id = ?`, "\n\n"+strings.TrimSpace(note), depID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 0 {
					return fmt.Errorf("task %d: %w", depID, store.ErrNotFound)
				}
				if _, err := store.AppendEvent(tx, actor, "task.prompt_amended", "task", strconv.FormatInt(depID, 10), map[string]any{"text": note}); err != nil {
					return err
				}
			}
			var tc int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE id = ?`, task).Scan(&tc); err != nil {
				return err
			}
			if tc == 0 {
				return fmt.Errorf("task %d: %w", task, store.ErrNotFound)
			}
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM overrides WHERE task = ?`, task).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return fmt.Errorf("task %d is already overridden: %w", task, store.ErrConflict)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO overrides (task, actor, reason, at) VALUES (?, ?, ?, ?)`, task, actor, reason, time.Now().UnixMilli()); err != nil {
				return err
			}
			if _, err := store.AppendEvent(tx, actor, "task.override", "task", strconv.FormatInt(task, 10), map[string]any{
				"action": "skip", "marker": "work not delivered", "reason": reason,
			}); err != nil {
				return err
			}
			if _, err := store.AppendEvent(tx, actor, "task.work_skipped", "task", strconv.FormatInt(task, 10), map[string]any{
				"task": t.Key, "reason": reason,
			}); err != nil {
				return err
			}
			return nil
		}); err != nil {
			return err
		}
		skipRecorded = true
	}

	if !skipRecorded && !delivered {
		if err := s.OverrideTask(ctx, actor, task, reason); err != nil {
			return err
		}
	}
	if err := s.SetWaitingReason(ctx, task, ""); err != nil {
		return err
	}
	if chosen != "deliver" {
		if err := e.removeTaskWork(ctx, proj, ef, t); err != nil {
			return err
		}
	}
	// Completes the effort when this was the last task; a failure here is
	// repeated by the next reconcile tick.
	_ = e.Advance(ctx)
	e.runs.kick()
	return nil
}

// AbandonEffort gives up the effort (AT9): its run stops, in-flight stages are
// cancelled, every worktree and agentflow branch it made is removed as a guarded
// CleanPlan action executed by the in-process executor (FR0/D13) and the effort
// is marked abandoned, which frees the project for a new one.
func (e *Engine) AbandonEffort(ctx context.Context, actor string, effort int64) error {
	s := e.deps.Store
	if fenced, err := s.TransferFenced(ctx, effort); err != nil {
		return err
	} else if fenced {
		return store.ErrConflict
	}
	ef, err := s.GetEffort(ctx, effort)
	if errors.Is(err, store.ErrNotFound) {
		// Already abandoned and cleaned: nothing to do.
		return e.cleanEffort(ctx, effort)
	}
	if err != nil {
		return err
	}
	if ef.Status == model.EffortAbandoned {
		// A second abandon changes nothing but re-runs the idempotent pass.
		return e.cleanEffort(ctx, effort)
	}
	if !model.IsActiveEffortStatus(ef.Status) {
		return fmt.Errorf("effort %d is %s: %w", effort, ef.Status, store.ErrConflict)
	}
	proj, err := s.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	// Stop dispatch and cancel what is in flight while the effort is still open.
	if err := e.stopWork(ctx, actor, ef); err != nil {
		return err
	}
	tasks, err := s.ListTasks(ctx, effort)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err := e.abandonTeardown(ctx, proj, ef, tasks); err != nil {
		return err
	}
	if err := e.markAbandoned(ctx, actor, effort); err != nil {
		return err
	}
	err = s.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, actor, "effort.abandon", "effort", strconv.FormatInt(effort, 10),
			map[string]any{"project": proj.Slug, "was": ef.Status})
		return err
	})
	if err != nil {
		e.runs.kick()
		return err
	}
	if err := e.cleanEffort(ctx, effort); err != nil {
		e.runs.kick()
		return err
	}
	e.runs.kick()
	return nil
}

// markAbandoned closes an effort. The planning loop may have answered the stop with another planner in the meantime; from
// here on it starts none, so what is still running is stopped once more.
func (e *Engine) markAbandoned(ctx context.Context, actor string, effort int64) error {
	abandoned := model.EffortAbandoned
	e.planMu.Lock()
	_, err := e.deps.Store.UpdateEffort(ctx, actor, effort, store.EffortPatch{Status: &abandoned})
	e.planMu.Unlock()
	if err != nil {
		return err
	}
	e.Wake()
	return e.runs.cancelInFlight(ctx, effort)
}

// stopWork ends what runs for an effort that is given up. The project's other builds go on; it stops with its last one.
func (e *Engine) stopWork(ctx context.Context, actor string, ef model.Effort) error {
	if ef.Status == model.EffortReady {
		return e.runs.cancelInFlight(ctx, ef.ID)
	}
	started, err := e.runs.startedEfforts(ctx, ef.Project)
	if err != nil {
		return err
	}
	for _, o := range started {
		if o.ID != ef.ID {
			return e.runs.stopEffort(ctx, actor, ef.Project, ef, "")
		}
	}
	return e.runs.Stop(ctx, actor, ef.Project)
}

// CleanAbandonedEffort removes the local leftovers (worktrees, branches, baselines) of an effort
// that was abandoned without stopping the project's run, as when an owner cancels a move while
// another effort of the project is running. Each deletion is a guarded CleanPlan action executed
// by the in-process executor (FR0/D13) and each step tolerates having already happened.
func (e *Engine) CleanAbandonedEffort(ctx context.Context, effort int64) error {
	s := e.deps.Store
	ef, err := s.GetEffort(ctx, effort)
	if errors.Is(err, store.ErrNotFound) {
		// Already cleaned: nothing to do.
		return nil
	}
	if err != nil {
		return err
	}
	if ef.Status != model.EffortAbandoned {
		// Failed, blocked or active efforts are never touched.
		return nil
	}
	proj, err := s.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	tasks, err := s.ListTasks(ctx, effort)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err := e.abandonTeardown(ctx, proj, ef, tasks); err != nil {
		return err
	}
	// Ensure the abandon event that makes the effort obsolete is recorded, so
	// the cleanup pass can run even when the abandon happened out of band
	// (e.g. a cancelled move).
	if ev, err := s.LatestEffortEvent(ctx, effort, "effort.abandon"); err != nil {
		return err
	} else if ev.ID == 0 {
		if err := s.WithTx(ctx, func(tx *sql.Tx) error {
			_, err := store.AppendEvent(tx, SystemActor, "effort.abandon", "effort", strconv.FormatInt(effort, 10),
				map[string]any{"project": proj.Slug, "was": ef.Status})
			return err
		}); err != nil {
			return err
		}
	}
	return e.cleanEffort(ctx, effort)
}

// abandonTeardown removes an effort's worktrees, branches and local files as
// guarded CleanPlan actions executed by the in-process executor (FR0/D13),
// instead of direct git/os calls. Each step tolerates having already happened.
func (e *Engine) abandonTeardown(ctx context.Context, proj store.Project, ef model.Effort, tasks []model.Task) error {
	if e.debugMode(ctx) {
		keptForDebug("the worktrees, branches and baselines of abandoned effort " + strconv.FormatInt(ef.ID, 10))
		return nil
	}
	g := e.deps.Git
	e.dropPlanFolder(ctx, proj, ef.ID)
	var actions []CleanAction
	if g != nil {
		for _, t := range tasks {
			tt := t
			wt := e.taskWorktreePath(proj.Slug, ef.ID, tt)
			branch := gitsvc.TaskBranch(effortName(ef.ID), taskName(tt))
			actions = append(actions, CleanAction{
				Kind: CleanRemoveWorktree,
				Path: wt,
				Do: func(ctx context.Context) error {
					if err := g.RemoveWorktree(ctx, proj.RepoPath, wt); err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) && !keptDirty(err) {
						return fmt.Errorf("remove task worktree: %w", err)
					}
					return nil
				},
			})
			actions = append(actions, CleanAction{
				Kind:   CleanDeleteBranch,
				Branch: branch,
				Do: func(ctx context.Context) error {
					_ = g.DeleteBranch(ctx, proj.RepoPath, branch)
					return nil
				},
			})
		}
	}
	for _, t := range tasks {
		tt := t
		baseDir := filepath.Dir(e.baseCommitFile(tt.ID))
		actions = append(actions, CleanAction{
			Kind: CleanRemovePath,
			Path: baseDir,
			Do: func(ctx context.Context) error {
				return os.RemoveAll(baseDir)
			},
		})
	}
	if g != nil {
		intWT := filepath.Join(e.worktreeRoot(), proj.Slug, effortName(ef.ID), "_integration")
		if _, err := os.Stat(intWT); err == nil {
			actions = append(actions, CleanAction{
				Kind: CleanRemoveWorktree,
				Path: intWT,
				Do: func(ctx context.Context) error {
					if err := g.RemoveWorktree(ctx, proj.RepoPath, intWT); err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) && !keptDirty(err) {
						return fmt.Errorf("remove integration worktree: %w", err)
					}
					return nil
				},
			})
		}
		if ef.IntegrationBranch != "" {
			branch := ef.IntegrationBranch
			actions = append(actions, CleanAction{
				Kind:   CleanDeleteBranch,
				Branch: branch,
				Do: func(ctx context.Context) error {
					if g.IsAdopted(ctx, proj.RepoPath, branch) {
						_ = g.ReleaseAdoption(ctx, proj.RepoPath, branch)
					} else {
						_ = g.DeleteBranch(ctx, proj.RepoPath, branch)
					}
					return nil
				},
			})
		}
	}
	basePath := filepath.Join(e.deps.DataDir, "baselines", strconv.FormatInt(ef.ID, 10))
	actions = append(actions, CleanAction{
		Kind: CleanRemovePath,
		Path: basePath,
		Do: func(ctx context.Context) error {
			return os.RemoveAll(basePath)
		},
	})
	plan := CleanPlan{
		EffortID:   ef.ID,
		Actions:    actions,
		Repo:       proj.RepoPath,
		Repository: proj.RepoPath,
		RepoPath:   proj.RepoPath,
	}
	res, err := e.runCleanPlanResult(ctx, e.deps.DataDir, plan)
	if err != nil {
		return err
	}
	if len(res.Leftovers) > 0 {
		return fmt.Errorf("%s", res.Leftovers[0].Reason)
	}
	return nil
}

// removeTaskWork deletes a task's worktree, branch and recorded base commit
// (ST4). Each step tolerates having already happened.
func (e *Engine) removeTaskWork(ctx context.Context, proj store.Project, ef model.Effort, t model.Task) error {
	if g := e.deps.Git; g != nil {
		wt := e.taskWorktreePath(proj.Slug, ef.ID, t)
		if err := g.RemoveWorktree(ctx, proj.RepoPath, wt); err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) && !keptDirty(err) {
			return fmt.Errorf("remove task worktree: %w", err)
		}
		// A branch that is gone or not ours is nothing to clean up.
		_ = g.DeleteBranch(ctx, proj.RepoPath, gitsvc.TaskBranch(effortName(ef.ID), taskName(t)))
	}
	return os.RemoveAll(filepath.Dir(e.baseCommitFile(t.ID)))
}

// removeEffortWork deletes the effort's integration worktree and branch and
// its baselines. A user-named integration branch that agentflow did not
// create is kept (DeleteBranch refuses it).
func (e *Engine) removeEffortWork(ctx context.Context, proj store.Project, ef model.Effort) error {
	if g := e.deps.Git; g != nil {
		wt, err := g.IntegrationPath(proj.Slug, effortName(ef.ID))
		if err != nil {
			return err
		}
		if err := g.RemoveWorktree(ctx, proj.RepoPath, wt); err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) && !keptDirty(err) {
			return fmt.Errorf("remove integration worktree: %w", err)
		}
		if ef.IntegrationBranch != "" {
			if g.IsAdopted(ctx, proj.RepoPath, ef.IntegrationBranch) {
				// Somebody's own branch: hand it back with its commits, never delete it.
				_ = g.ReleaseAdoption(ctx, proj.RepoPath, ef.IntegrationBranch)
			} else {
				_ = g.DeleteBranch(ctx, proj.RepoPath, ef.IntegrationBranch)
			}
		}
	}
	return os.RemoveAll(filepath.Join(e.deps.DataDir, "baselines", strconv.FormatInt(ef.ID, 10)))
}

// cancelAttemptStages cancels the lane jobs of an attempt's open stages and
// closes the stages that never got to write an outcome.
func (e *Engine) cancelAttemptStages(ctx context.Context, attempt int64) error {
	stages, err := e.deps.Store.ListAttemptStages(ctx, attempt)
	if err != nil {
		return err
	}
	return e.cancelStages(ctx, stages, "task reset by operator")
}

// cancelStages ends those of some stages that are still open, and notes why.
func (e *Engine) cancelStages(ctx context.Context, stages []model.Stage, why string) error {
	e.submitMu.Lock() // no stage row without its job while we scan
	idx, err := e.indexJobs()
	e.submitMu.Unlock()
	if err != nil {
		return err
	}
	var errs []error
	for _, st := range stages {
		if st.State == model.StageDone {
			continue
		}
		e.cancelSeat(ctx, st)
		for _, ref := range idx[st.ID] {
			if !jobTerminal(ref.job.Status) {
				if _, err := ref.lane.Cancel(ref.job.ID); err != nil {
					errs = append(errs, err)
				}
			}
		}
		if err := e.deps.Store.FinishStage(ctx, st.ID, OutcomeInfraCancel, why, nil); err != nil && !errors.Is(err, store.ErrConflict) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Unregistered is what UnregisterProject leaves for the human: the project's
// branches that still exist in the repository, and the commands that delete
// them. The engine never deletes them.
type Unregistered struct {
	Branches []string
	Commands []string
}

// UnregisterProject removes a stopped project with no active effort: its
// AgentFlow records in one transaction, then (best effort, logged) its
// working files under the data directory and its stale worktree
// registrations. The repository and its branches are not touched.
func (e *Engine) UnregisterProject(ctx context.Context, actor, slug string) (Unregistered, error) {
	s := e.deps.Store
	proj, err := s.GetProject(ctx, slug)
	if err != nil {
		return Unregistered{}, err
	}
	defer e.runs.kick()
	e.runs.mu.Lock()
	defer e.runs.mu.Unlock()
	if st := e.runs.entry(slug).state; st != model.RunStopped {
		return Unregistered{}, fmt.Errorf("project %q is %s: stop the run first: %w", slug, st, store.ErrConflict)
	}
	// Collect what the rows will no longer tell us once they are gone.
	efforts, err := s.ListEfforts(ctx, slug)
	if err != nil {
		return Unregistered{}, err
	}
	stageIDs, err := s.ProjectStageIDs(ctx, slug)
	if err != nil {
		return Unregistered{}, err
	}
	var names []string
	var taskIDs []int64
	for _, ef := range efforts {
		if ef.IntegrationBranch != "" {
			names = append(names, ef.IntegrationBranch)
		} else {
			names = append(names, gitsvc.IntegrationBranch(effortName(ef.ID), ""))
		}
		tasks, err := s.ListTasks(ctx, ef.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return Unregistered{}, err
		}
		for _, t := range tasks {
			names = append(names, gitsvc.TaskBranch(effortName(ef.ID), taskName(t)))
			taskIDs = append(taskIDs, t.ID)
		}
	}
	if err := s.DeleteProject(ctx, actor, slug); err != nil {
		return Unregistered{}, err
	}
	delete(e.runs.runs, slug)

	e.mu.Lock()
	for _, ef := range efforts {
		delete(e.planWaiting, ef.ID)
	}
	for _, id := range stageIDs {
		if t := e.retryTimers[id]; t != nil {
			t.Stop()
			delete(e.retryTimers, id)
		}
	}
	e.mu.Unlock()

	// Best-effort file cleanup, only below the data directory.
	var paths []string
	paths = append(paths, filepath.Join(e.worktreeRoot(), slug))
	for _, ef := range efforts {
		paths = append(paths, filepath.Join(e.deps.DataDir, "baselines", strconv.FormatInt(ef.ID, 10)))
	}
	for _, id := range taskIDs {
		paths = append(paths, filepath.Join(e.deps.DataDir, "tasks", strconv.FormatInt(id, 10)))
	}
	for _, id := range stageIDs {
		paths = append(paths, e.StageDir(id))
	}
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil {
			log.Printf("agentflow: unregister %s: remove %s: %v", slug, p, err)
		}
	}
	out := Unregistered{Branches: []string{}, Commands: []string{}}
	if g := e.deps.Git; g != nil {
		if err := g.PruneWorktrees(ctx, proj.RepoPath); err != nil {
			log.Printf("agentflow: unregister %s: prune worktrees: %v", slug, err)
		}
		seen := map[string]bool{}
		var uniq []string
		for _, n := range names {
			if !seen[n] {
				seen[n] = true
				uniq = append(uniq, n)
			}
		}
		out.Branches = append(out.Branches, g.ExistingBranches(ctx, proj.RepoPath, uniq)...)
		for _, b := range out.Branches {
			out.Commands = append(out.Commands, gitsvc.DeleteBranchCommand(proj.RepoPath, b))
		}
	}
	return out, nil
}

// Dropped is what DropAllProjects removed: the slugs, the repository branches
// and delete commands left behind (nothing in a repository is touched), and
// the database copy taken first.
type Dropped struct {
	Projects []string
	Branches []string
	Commands []string
	Archive  string
}

// DropAllProjects removes every project and effort in one call, for a clean
// slate between trials. It first saves a copy of the whole database under the
// data directory's archive/ (history, statistics and strikes stay readable
// there), then for each project abandons its active effort, stops its run and
// unregisters it. Backends, models, tiers, keys, candidate lists and settings
// are kept. It stops at the first project it cannot remove and returns what it
// had dropped so far with the error.
func (e *Engine) DropAllProjects(ctx context.Context, actor string) (Dropped, error) {
	s := e.deps.Store
	out := Dropped{Projects: []string{}, Branches: []string{}, Commands: []string{}}
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return out, err
	}
	if len(projects) == 0 {
		return out, nil
	}
	dir := filepath.Join(e.deps.DataDir, "archive")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return out, err
	}
	path := filepath.Join(dir, "agentflow-"+e.deps.Clock().Format("20060102-150405")+"-drop-all.db")
	if _, err := s.DB().ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return out, fmt.Errorf("archive the database before dropping: %w", err)
	}
	out.Archive = path
	for _, p := range projects {
		efforts, err := s.ListEfforts(ctx, p.Slug)
		if err != nil {
			return out, err
		}
		for _, ef := range efforts {
			if model.IsActiveEffortStatus(ef.Status) {
				if err := e.AbandonEffort(ctx, actor, ef.ID); err != nil {
					return out, err
				}
			}
		}
		if err := e.runs.Stop(ctx, actor, p.Slug); err != nil {
			return out, err
		}
		left, err := e.UnregisterProject(ctx, actor, p.Slug)
		if err != nil {
			return out, err
		}
		out.Projects = append(out.Projects, p.Slug)
		out.Branches = append(out.Branches, left.Branches...)
		out.Commands = append(out.Commands, left.Commands...)
	}
	return out, nil
}

// AddRuling is the guarded action by which a coordinator or resolver stage
// proposes a new ruling. HTTP exposes it as POST /api/projects/{slug}/rulings.
// It inserts a pending entry into the decision_inbox (never writes the rulings
// file directly) and posts a notice to the effort's BotChat room as the
// Coordinator callsign so the owner or coord-fs3 can confirm or reject it.
func (e *Engine) AddRuling(ctx context.Context, actor, projectSlug string, effort, task int64, rulingID, proposedText string) error {
	s := e.deps.Store
	if err := s.InsertDecisionInbox(ctx, effort, task, rulingID, actor, proposedText); err != nil {
		return fmt.Errorf("add_ruling: insert decision_inbox: %w", err)
	}
	// Post to the effort's BotChat room as Coordinator.
	set, err := s.EffectiveSettings(ctx, projectSlug)
	if err != nil || set.BotchatURL == "" || set.BotchatKeyFile == "" {
		// No BotChat configured: the entry is still recorded; the post is best-effort.
		return nil
	}
	roomID := "agentflow-effort-" + strconv.FormatInt(effort, 10)
	text := fmt.Sprintf("add_ruling: %s proposed ruling %s for task (effort %d, status pending - owner/coord-fs3 confirm): %s", actor, rulingID, effort, proposedText)
	c := botchat.Client{BaseURL: set.BotchatURL, KeyFile: set.BotchatKeyFile}
	if err := c.Post(ctx, roomID, "coordinator", "everyone", text); err != nil {
		log.Printf("add_ruling: botchat post: %v", err)
	}
	return nil
}
