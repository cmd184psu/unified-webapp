package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/taskmaster/golane"
)

const defaultReconcileEvery = 60 * time.Second

// Lane job statuses as taskmaster reports them.
const (
	jobQueued   = "queued"
	jobSuccess  = "success"
	jobFailed   = "failed"
	jobCanceled = "canceled"
)

func jobTerminal(status string) bool {
	return status == jobSuccess || status == jobFailed || status == jobCanceled
}

// ReconcileReport says what one reconcile pass changed.
type ReconcileReport struct {
	// Lost are the stages closed as infra:lost.
	Lost []int64
	// Removed are the stale queued lane jobs deleted (start only).
	Removed []string
	// Abandoned are the attempts closed as non-counting because their last
	// stage was cancelled or lost.
	Abandoned []int64
}

type jobRef struct {
	lane golane.Lane
	job  golane.Job
}

// indexJobs lists every agentflow job on every agentflow lane, by stage id.
func (e *Engine) indexJobs() (map[int64][]jobRef, error) {
	e.mu.Lock()
	lanes := make([]golane.Lane, 0, len(e.handles))
	for _, l := range e.handles {
		lanes = append(lanes, l)
	}
	e.mu.Unlock()
	idx := map[int64][]jobRef{}
	for _, l := range lanes {
		jobs, err := l.List()
		if err != nil {
			return nil, fmt.Errorf("list lane %s: %w", l.Name(), err)
		}
		for _, j := range jobs {
			if !strings.HasPrefix(j.Kind, "agentflow.") {
				continue
			}
			var p struct {
				Stage int64 `json:"stage"`
			}
			if json.Unmarshal(j.Payload, &p) != nil || p.Stage == 0 {
				continue
			}
			idx[p.Stage] = append(idx[p.Stage], jobRef{lane: l, job: j})
		}
	}
	return idx, nil
}

// kindForRole is the lane kind that runs a stage role.
func kindForRole(role string) string {
	switch role {
	case "worker", "cleanup", "merger":
		return KindWork
	case "reviewer":
		return KindReview
	case "verify":
		return KindVerify
	case "merge":
		return KindMerge
	}
	return KindPlan
}

// submitAdmission is the load and disk gate every stage passes before it is
// created. Callers that open state first (an attempt) check it first. A seat of another node takes nothing from this
// computer but disk space.
func (e *Engine) submitAdmission(ctx context.Context, lane string) error {
	backend := strings.TrimPrefix(lane, lanePrefix)
	if e.isElsewhere(ctx, backend) {
		return e.checkStageDiskAdmission(ctx)
	}
	busy := e.busyFor(ctx, backend)
	e.gate.note(e.deps.Clock(), busy)
	if busy != "" {
		return errBusyComputer
	}
	return e.checkStageDiskAdmission(ctx)
}

// Submit creates the stage row and submits its lane job as one step with
// respect to reconciliation, which would otherwise see the new row without a
// job and close it as lost. p.Stage is filled in. If the job cannot be
// submitted the stage is closed as infra:crash.
func (e *Engine) Submit(ctx context.Context, laneName string, sp store.StageSpec, p StagePayload) (model.Stage, golane.Job, error) {
	if err := e.submitAdmission(ctx, laneName); err != nil {
		return model.Stage{}, golane.Job{}, err
	}
	e.submitMu.RLock()
	defer e.submitMu.RUnlock()
	l, ok := e.Lane(laneName)
	if !ok {
		return model.Stage{}, golane.Job{}, fmt.Errorf("no such lane %q", laneName)
	}
	if sp.InputHash == "" && sp.Attempt != 0 {
		// Scope invalidation to this stage's own task and inputs. A failure here
		// leaves the legacy queue-hash rule in place; it never blocks the stage.
		if ih, herr := e.stageInputHash(ctx, p.Project, model.Stage{Attempt: sp.Attempt, Role: sp.Role, PromptRef: sp.PromptRef}); herr == nil {
			sp.InputHash = ih
		}
	}
	st, err := e.deps.Store.CreateStage(ctx, sp)
	if err != nil {
		return st, golane.Job{}, err
	}
	p.Stage = st.ID
	job, err := l.Submit(kindForRole(sp.Role), fmt.Sprintf("%s stage %d", sp.Role, st.ID), p)
	if err != nil {
		_ = e.deps.Store.FinishStage(context.WithoutCancel(ctx), st.ID, OutcomeInfraCrash, "submit: "+err.Error(), nil)
		return st, job, err
	}
	return st, job, nil
}

// Reconcile compares every queued or running stage with the lane jobs and
// closes the ones whose job vanished or ended without an agentflow outcome as
// infra:lost (DBS5). It is safe to call at any time.
func (e *Engine) Reconcile(ctx context.Context) (ReconcileReport, error) {
	return e.reconcile(ctx, false)
}

// reconcile does one pass. At start (fromPrevious) every queued agentflow job
// belongs to a previous process and is removed first; the stage it carried is
// then closed like any other whose job is missing.
func (e *Engine) reconcile(ctx context.Context, fromPrevious bool) (ReconcileReport, error) {
	e.submitMu.Lock()
	defer e.submitMu.Unlock()
	var rep ReconcileReport
	idx, err := e.indexJobs()
	if err != nil {
		return rep, err
	}
	var errs []error
	if fromPrevious {
		for sid, refs := range idx {
			kept := refs[:0]
			for _, r := range refs {
				if r.job.Status != jobQueued {
					kept = append(kept, r)
					continue
				}
				if err := r.lane.Remove(r.job.ID); err != nil {
					errs = append(errs, fmt.Errorf("remove stale job %s: %w", r.job.ID, err))
					kept = append(kept, r)
					continue
				}
				rep.Removed = append(rep.Removed, r.job.ID)
			}
			idx[sid] = kept
		}
	}
	open, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return rep, err
	}
	for _, st := range open {
		reason := "lane job missing"
		alive := false
		for _, r := range idx[st.ID] {
			if !jobTerminal(r.job.Status) {
				alive = true
				break
			}
			reason = fmt.Sprintf("job %s ended %s without an outcome", r.job.ID, r.job.Status)
		}
		if alive {
			continue
		}
		// A seat survives a restart: its stage gets a new job and the runner adopts the
		// seat's session or task instead of starting again.
		if e.adoptSeat(ctx, st, idx[st.ID]) {
			continue
		}
		// The job list was read before this re-read, so a job that finished
		// since has its outcome written (write-before-return) and shows done.
		cur, err := e.deps.Store.GetStage(ctx, st.ID)
		if err != nil || cur.State == model.StageDone {
			continue
		}
		if err := e.deps.Store.FinishStage(ctx, st.ID, OutcomeInfraLost, reason, nil); err != nil {
			if !errors.Is(err, store.ErrConflict) {
				errs = append(errs, err)
			}
			continue
		}
		rep.Lost = append(rep.Lost, st.ID)
		e.dropBuildCaches(st.ID)
		if isReleaseVerify(st) || isReleaseReview(st) {
			project, err := e.deps.Store.GetEffortProject(ctx, st.Effort)
			if err == nil {
				err = e.removeReleaseWorktree(ctx, st, project)
			}
			errs = append(errs, err)
		}
		if fromPrevious && st.Role == "merge" {
			if err := e.undoLostMerge(ctx, st.ID); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if fromPrevious {
		if err := e.deps.Store.RecordInterruptedHostVerifications(ctx); err != nil {
			errs = append(errs, fmt.Errorf("recover host verification audit: %w", err))
		}
	}
	e.sweepSeats(ctx)
	ab, err := e.abandonInterrupted(ctx, fromPrevious)
	rep.Abandoned = ab
	if err != nil {
		errs = append(errs, err)
	}
	return rep, errors.Join(errs...)
}

// abandonInterrupted closes, as non-counting, every open attempt whose newest
// stage ended infra:cancel or infra:lost and has nothing left in flight: the
// operator or a restart interrupted it, and the task becomes eligible again.
// At start (orphans) it also closes every open attempt with nothing in flight,
// stage-less ones included, of an effort that stays stopped (RC1): such an
// attempt was left by the previous process and must not resume by itself. An
// effort that goes on keeps its attempts between two steps.
func (e *Engine) abandonInterrupted(ctx context.Context, orphans bool) ([]int64, error) {
	s := e.deps.Store
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	var out []int64
	for _, p := range projects {
		efforts, err := s.ActiveEfforts(ctx, p.Slug)
		if err != nil {
			return out, err
		}
		for _, ef := range efforts {
			closed, err := e.abandonInterruptedOf(ctx, ef, orphans)
			out = append(out, closed...)
			if err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

// abandonInterruptedOf does the work of abandonInterrupted for one effort.
func (e *Engine) abandonInterruptedOf(ctx context.Context, ef model.Effort, orphans bool) ([]int64, error) {
	s := e.deps.Store
	tasks, err := s.ListTasks(ctx, ef.ID)
	if err != nil {
		return nil, ignoreMissing(err)
	}
	var out []int64
	for _, t := range tasks {
		atts, err := s.ListAttempts(ctx, t.ID)
		if err != nil {
			return out, err
		}
		for _, a := range atts {
			if a.Outcome != "" {
				continue
			}
			stages, err := s.ListAttemptStages(ctx, a.ID)
			if err != nil {
				return out, err
			}
			if orphans && !goesOnAfterRestart(ef) {
				if !allDone(stages) {
					continue
				}
			} else if len(stages) == 0 && !orphans || len(stages) > 0 && !interrupted(stages) {
				continue
			}
			if err := s.FinishAttempt(ctx, a.ID, model.OutcomeAbandoned, "", ""); err != nil {
				if errors.Is(err, store.ErrConflict) {
					continue
				}
				return out, err
			}
			out = append(out, a.ID)
		}
	}
	return out, nil
}

func allDone(stages []model.Stage) bool {
	for _, st := range stages {
		if st.State != model.StageDone {
			return false
		}
	}
	return true
}

// interrupted says the newest stage was cut off and its attempt cannot go on: it was cancelled, or it was
// changing the files when the process ended. A check, a review or a merge that was lost is simply repeated.
func interrupted(stages []model.Stage) bool {
	if !allDone(stages) {
		return false
	}
	last := stages[len(stages)-1]
	return last.Outcome == OutcomeInfraCancel || last.Outcome == OutcomeInfraLost && !repeatable(last.Role)
}

// repeatable says a stage of this role leaves the attempt's files as they are, so it can be repeated. What a merge had
// done is taken back before (undoLostMerge).
func repeatable(role string) bool { return role == "verify" || role == "reviewer" || role == "merge" }

// goesOnAfterRestart says the effort was running when AF ended. The status decides only for old rows without
// a run state. A deliberate stop writes the run state stopped and survives a restart.
func goesOnAfterRestart(ef model.Effort) bool {
	return ef.RunState == model.RunRunning || ef.RunState == "" && ef.Status == model.EffortRunning
}

type tickerState struct {
	stop   chan struct{}
	done   chan struct{}
	cancel context.CancelFunc
}

// Start reconciles, and only then lifts the lane hold and starts the periodic
// reconcile (RC4, DBS5). Call it once after New.
func (e *Engine) Start(ctx context.Context) error {
	e.mu.Lock()
	running := e.ticker != nil
	e.mu.Unlock()
	if running {
		return errors.New("engine: already started")
	}
	if _, err := e.reconcile(ctx, true); err != nil {
		return fmt.Errorf("reconcile at start: %w", err)
	}
	if err := e.recoverStageHomeRetirement(ctx); err != nil {
		log.Printf("agentflow: recover stage home retirement: %v", err)
	}
	e.maintainStageHomePressure(ctx)
	if err := e.Resume(ctx); err != nil {
		return err
	}
	// Restored-running (FR1/D1): an effort that was running before the restart
	// keeps running, so its in-memory run controller is brought back up without a
	// user Start call. Stale runs stay stopped.
	projects, err := e.deps.Store.ListProjects(ctx)
	if err != nil {
		log.Printf("agentflow: list projects at start: %v", err)
	} else {
		for _, p := range projects {
			efforts, err := e.deps.Store.ActiveEfforts(ctx, p.Slug)
			if err != nil {
				log.Printf("agentflow: active efforts of %s at start: %v", p.Slug, err)
			}
			for _, ef := range efforts {
				if !goesOnAfterRestart(ef) {
					continue
				}
				if err := e.runs.StartEffort(ctx, SystemActor, p.Slug, ef.ID); err != nil {
					log.Printf("agentflow: restore run for %s: %v", p.Slug, err)
				}
			}
		}
	}
	// Re-run the health check once at startup for every non-retired backend
	// whose stored last result is failing, so a restart does not leave a
	// backend stuck 'failing' until an operator calls POST .../check (AF-1).
	e.recheckFailingBackends(ctx)
	// Planning and compile stages closed as lost by the reconcile above are
	// submitted again now, not a tick later.
	if err := e.AdvancePlans(ctx); err != nil {
		return fmt.Errorf("advance plans at start: %w", err)
	}
	bg, cancel := context.WithCancel(context.Background())
	ts := &tickerState{stop: make(chan struct{}), done: make(chan struct{}), cancel: cancel}
	e.mu.Lock()
	e.ticker = ts
	e.closed = false
	e.mu.Unlock()
	ticks := e.deps.Tick
	var stopTicker func()
	if ticks == nil {
		every := e.deps.ReconcileEvery
		if every <= 0 {
			every = defaultReconcileEvery
		}
		t := time.NewTicker(every)
		ticks, stopTicker = t.C, t.Stop
	}
	go func() {
		defer close(ts.done)
		if stopTicker != nil {
			defer stopTicker()
		}
		for {
			select {
			case <-ts.stop:
				return
			case <-e.look:
				e.advanceAndLog(bg)
				if err := e.AdvancePlans(bg); err != nil {
					log.Printf("agentflow: advance plans: %v", err)
				}
			case <-ticks:
				_, _ = e.Reconcile(bg)
				e.probeSuspended(bg)
				e.checkUsedUp(bg)
				e.askFailedAgain(bg)
				for _, h := range e.tickHooks {
					h(bg)
				}
			}
		}
	}()
	e.disp.start()
	return nil
}

// Wake has the engine carry on now what waits for its next round, for example the merge of a build that has come home.
func (e *Engine) Wake() {
	select {
	case e.look <- struct{}{}:
	default: // it is asked for already
	}
}

func (e *Engine) advanceAndLog(ctx context.Context) {
	if err := e.Advance(ctx); err != nil {
		e.logAdvanceError(err)
	}
}

// Close stops the periodic reconcile and cancels and drains backend checks.
// The composition root owns the taskmaster engine and the store.
func (e *Engine) Close() {
	checksDone := e.checkJobs.stop()
	defer waitForBackendChecks(checksDone, time.Now().Add(backendCheckShutdownTimeout))
	e.mu.Lock()
	ts := e.ticker
	e.ticker = nil
	e.closed = true
	for id, t := range e.retryTimers {
		t.Stop()
		delete(e.retryTimers, id)
	}
	e.mu.Unlock()
	if ts == nil {
		return
	}
	e.disp.halt()
	close(ts.stop)
	ts.cancel()
	<-ts.done
}
