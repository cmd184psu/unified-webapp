package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A project builds several efforts side by side, up to its limit, as long as no two touch the same file (Q3). An
// effort that has to wait is "ready" and has no tasks: its requirements are cleared up and planned at once, and the
// plan is set aside until the build it shares a file with is finished. It is then planned again against the finished
// code. One that was planned and then parked by hand is "ready" too, but has its tasks.

const eventTurn = "effort.turn"

// WaitsItsTurn says whether an effort waits to be planned until those before it are finished.
func (e *Engine) WaitsItsTurn(ctx context.Context, ef model.Effort) (bool, error) {
	if ef.Status != model.EffortReady {
		return false, nil
	}
	_, err := e.deps.Store.GetQueue(ctx, ef.ID)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	return false, err
}

// buildsInFront are the earlier efforts of the same folder that are not finished or abandoned, oldest first.
func (e *Engine) buildsInFront(ctx context.Context, ef model.Effort) ([]model.Effort, error) {
	efforts, err := e.deps.Store.EffortsHere(ctx, ef.Project)
	if err != nil {
		return nil, err
	}
	var out []model.Effort
	for _, o := range efforts {
		if o.ID < ef.ID && model.IsActiveEffortStatus(o.Status) {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, oldestFirst)
	return out, nil
}

// effortFiles are the files the effort's plan will touch.
func (e *Engine) effortFiles(ctx context.Context, ef model.Effort) ([]string, error) {
	q, err := e.deps.Store.GetQueue(ctx, ef.ID)
	if err == nil {
		var out []string
		for _, t := range q.Tasks {
			out = turnsAddFiles(out, t.FilesTouched)
		}
		return out, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	plans, err := e.effortPlans(ctx, ef.ID)
	if err != nil || len(plans) == 0 {
		return nil, err
	}
	return turnsPlanFiles(plans[len(plans)-1]), nil
}

// turnsPlanFiles are the files the tasks of a plan name, without repeats.
func turnsPlanFiles(plan planRec) []string {
	var out []string
	for _, t := range plan.Tasks {
		out = turnsAddFiles(out, t.FilesTouched)
	}
	return out
}

// turnsAddFiles adds the files that are not there already.
func turnsAddFiles(out []string, files []string) []string {
	for _, f := range files {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// turnsSharedFiles are the files both lists name, in the order of the first.
func turnsSharedFiles(own, other []string) []string {
	var out []string
	for _, f := range own {
		if slices.Contains(other, f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// turnsOwnFilesUnknown is the reason an effort waits when its own files are not known yet.
func turnsOwnFilesUnknown(blocker model.Effort) string {
	return fmt.Sprintf("The files of this build are not known yet, so it waits for every build in front, starting with “%s”.", blocker.Title)
}

// canBuildNow says whether the effort can build beside the builds in front of it.
func (e *Engine) canBuildNow(ctx context.Context, ef model.Effort, plan *planRec) (bool, model.Effort, string, error) {
	inFront, err := e.buildsInFront(ctx, ef)
	if err != nil {
		return false, model.Effort{}, "", err
	}
	var own []string
	if plan != nil {
		own = turnsPlanFiles(*plan)
	} else if own, err = e.effortFiles(ctx, ef); err != nil {
		return false, model.Effort{}, "", err
	}
	if len(own) == 0 {
		if len(inFront) == 0 {
			return true, model.Effort{}, "", nil
		}
		blocker := inFront[0]
		return false, blocker, turnsOwnFilesUnknown(blocker), nil
	}
	for _, o := range inFront {
		files, err := e.effortFiles(ctx, o)
		if err != nil {
			return false, model.Effort{}, "", err
		}
		if len(files) == 0 {
			return false, o, fmt.Sprintf("The files of “%s” are not known yet.", o.Title), nil
		}
		if shared := turnsSharedFiles(own, files); len(shared) > 0 {
			return false, o, fmt.Sprintf("It shares %s with “%s”.", strings.Join(shared, ", "), o.Title), nil
		}
	}
	return true, model.Effort{}, "", nil
}

// turnsCountsAsBuild reports whether an effort in this status holds a slot: it is being planned or built.
func turnsCountsAsBuild(status string) bool {
	switch status {
	case model.EffortPlanning, model.EffortQueueDraft, model.EffortQueueAppr, model.EffortRunning:
		return true
	}
	return false
}

// advanceTurns takes the next step for every effort of a project that waits its turn, oldest first.
func (e *Engine) advanceTurns(ctx context.Context, p store.Project) error {
	efforts, err := e.deps.Store.EffortsHere(ctx, p.Slug)
	if err != nil {
		return err
	}
	slices.SortFunc(efforts, oldestFirst)
	limit := max(p.MaxRunningEfforts, 1)
	running := 0
	var ready []model.Effort
	for _, ef := range efforts {
		waits, err := e.WaitsItsTurn(ctx, ef)
		if err != nil {
			return err
		}
		if waits {
			ready = append(ready, ef)
		} else if turnsCountsAsBuild(ef.Status) && !e.waitsToMerge(ef.ID) {
			running++
		}
	}
	for _, ef := range ready {
		took, err := e.offerTurn(ctx, p, ef, running < limit)
		if err != nil {
			return fmt.Errorf("effort %d: %w", ef.ID, err)
		}
		if took {
			running++
		}
	}
	return nil
}

// offerTurn gives a waiting effort its turn when a slot is free and its files allow it. Otherwise its
// requirements are cleared up, and the build screen says what it waits for. It reports whether the effort
// took a slot.
func (e *Engine) offerTurn(ctx context.Context, p store.Project, ef model.Effort, free bool) (bool, error) {
	agreed, err := e.requirementsAgreed(ctx, ef.ID)
	if err != nil {
		return false, err
	}
	blocker, reason, err := e.waitsFor(ctx, ef, agreed)
	if err != nil {
		return false, err
	}
	if free && blocker.ID == 0 {
		if err := e.takeTurn(ctx, p, ef); err != nil {
			return false, err
		}
		now, err := e.deps.Store.GetEffort(ctx, ef.ID)
		return err == nil && turnsCountsAsBuild(now.Status), err
	}
	if !agreed {
		return false, nil // the owner has the next word, not another build
	}
	if err := e.clearUp(ctx, p, ef); err != nil {
		return false, err
	}
	if halted, err := e.planHalted(ctx, ef.ID); err != nil || halted {
		return false, err // the reason it stopped stays on the screen
	}
	return false, e.waitForTurn(ctx, ef, blocker, reason)
}

// requirementsAgreed says whether the owner agreed to the requirements and their planning has not stopped.
func (e *Engine) requirementsAgreed(ctx context.Context, effort int64) (bool, error) {
	sess, err := e.loadPlanSession(ctx, effort)
	if err != nil || sess.start.FRDRevision == 0 {
		return false, err
	}
	halted, err := e.planHalted(ctx, effort)
	return !halted, err
}

// waitsFor is the build an effort has to wait for, and why; none when it may go on. Without a plan its files are
// not known, and it is planned at once to find out. Requirements nobody agreed to wait for every build in front.
func (e *Engine) waitsFor(ctx context.Context, ef model.Effort, agreed bool) (model.Effort, string, error) {
	if !agreed {
		inFront, err := e.buildsInFront(ctx, ef)
		if err != nil || len(inFront) == 0 {
			return model.Effort{}, "", err
		}
		return inFront[0], "", nil
	}
	plans, err := e.effortPlans(ctx, ef.ID)
	if err != nil || len(plans) == 0 {
		return model.Effort{}, "", err
	}
	_, blocker, reason, err := e.canBuildNow(ctx, ef, &plans[len(plans)-1])
	return blocker, reason, err
}

func oldestFirst(a, b model.Effort) int { return int(a.ID - b.ID) }

// clearUp goes on reading the requirements of an effort whose turn has not come, once the owner has agreed
// to them. A reading that stopped is left alone until the owner starts it again, and a plan that was
// reviewed and set aside is left alone until the way is clear.
func (e *Engine) clearUp(ctx context.Context, p store.Project, ef model.Effort) error {
	sess, err := e.loadPlanSession(ctx, ef.ID)
	if err != nil || sess.start.FRDRevision == 0 || sess.setAside() {
		return err
	}
	if halted, err := e.planHalted(ctx, ef.ID); err != nil || halted {
		return err
	}
	return e.advancePlan(ctx, p, ef)
}

// setAside says whether the session's newest plan went through its review, so that only its turn is missing.
func (s *planSession) setAside() bool {
	last, ok := s.last()
	return ok && last.Role == rolePlanReviewer && !isReading(last) && last.State == model.StageDone && last.Outcome == OutcomePass
}

// takeTurn makes a waiting effort one of the project's active ones. What the owner has agreed to is planned now,
// from the code as it is; the rest becomes an ordinary draft. A plan it has already is made anew when
// files it names have changed since, and otherwise used as it is.
func (e *Engine) takeTurn(ctx context.Context, p store.Project, ef model.Effort) error {
	sess, err := e.loadPlanSession(ctx, ef.ID)
	if err != nil || sess.running() {
		return err
	}
	halted, err := e.planHalted(ctx, ef.ID)
	if err != nil {
		return err
	}
	next := model.EffortPlanning
	if sess.start.FRDRevision == 0 || halted {
		next = model.EffortDraft
	}
	base, _ := e.SetFreshBase(ctx, ef.ID) // without an answer from the remote it starts from the base it knows
	changed, err := e.deps.Store.UpdateEffortStatusIf(ctx, SystemActor, ef.ID, model.EffortReady, next)
	if err != nil || !changed {
		return err
	}
	if err := e.noteEffort(ctx, SystemActor, eventTurn, ef.ID, map[string]string{"status": next}); err != nil {
		return err
	}
	e.setPlanWaiting(ef.ID, "")
	e.changed()
	if next == model.EffortDraft {
		return nil
	}
	if plan, ok := sess.latestPlan(0); ok {
		old, err := e.planIsOld(ctx, ef, sess, plan, base)
		if err != nil {
			return err
		}
		if old {
			if err := e.openPlanSession(ctx, SystemActor, ef.ID); err != nil {
				return err
			}
		}
	}
	ef.Status = next
	return e.advancePlan(ctx, p, ef)
}

// planIsOld says whether files that a waiting effort plans to touch changed since its plan was made: in the code it
// starts from, or by another build that finished in the meantime. A plan that only waited for a free place is kept.
func (e *Engine) planIsOld(ctx context.Context, ef model.Effort, sess *planSession, plan planRec, base string) (bool, error) {
	own := turnsPlanFiles(plan)
	if len(own) == 0 {
		return true, nil
	}
	if moved, err := e.baseTouches(ctx, ef, base, own); err != nil || moved {
		return moved, err
	}
	made := sess.startOf(plan.Stage)
	efforts, err := e.deps.Store.ListEfforts(ctx, ef.Project)
	if err != nil {
		return false, err
	}
	for _, o := range efforts {
		if o.Status != model.EffortComplete || o.Updated < made {
			continue
		}
		files, err := e.effortFiles(ctx, o)
		if err != nil {
			return false, err
		}
		if len(files) == 0 || len(turnsSharedFiles(own, files)) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// baseTouches says whether the commits between an effort's base and its new one change one of the files.
func (e *Engine) baseTouches(ctx context.Context, ef model.Effort, base string, files []string) (bool, error) {
	if base == "" || base == ef.BaseCommit {
		return false, nil
	}
	if ef.BaseCommit == "" || e.deps.Git == nil {
		return true, nil
	}
	p, err := e.deps.Store.GetProject(ctx, ef.Project)
	if err != nil {
		return false, err
	}
	changed, err := e.deps.Git.ChangedFiles(ctx, p.RepoPath, ef.BaseCommit, base)
	if err != nil {
		return true, nil // without the old commit nothing is known, so it is planned again
	}
	return len(turnsSharedFiles(files, changed)) > 0, nil
}

// startOf is when a stage of the session started, or 0 when it has no such stage.
func (s *planSession) startOf(stage int64) int64 {
	for _, st := range s.stages {
		if st.ID == stage {
			return st.Started
		}
	}
	return 0
}

// planHalted says whether planning stopped and has not been started again since.
func (e *Engine) planHalted(ctx context.Context, effort int64) (bool, error) {
	halted, err := e.lastEventID(ctx, effort, eventPlanHalted)
	if err != nil || halted == 0 {
		return false, err
	}
	started, err := e.lastEventID(ctx, effort, eventPlanStart)
	return halted > started, err
}

func (e *Engine) lastEventID(ctx context.Context, effort int64, action string) (int64, error) {
	events, err := e.effortEvents(ctx, effort, action)
	if err != nil || len(events) == 0 {
		return 0, err
	}
	return events[len(events)-1].ID, nil
}

// waitForTurn says what an effort with cleared up requirements waits for: a build in front of it, or a free place.
func (e *Engine) waitForTurn(ctx context.Context, ef model.Effort, blocker model.Effort, reason string) error {
	if blocker.ID != 0 {
		e.setPlanWaiting(ef.ID, fmt.Sprintf("The requirements are clear. It waits for “%s”: %s", blocker.Title, reason))
		return nil
	}
	p, err := e.deps.Store.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	e.setPlanWaiting(ef.ID, fmt.Sprintf("The requirements are clear. It waits for a build in front of it to finish: this project builds %d at a time.", max(p.MaxRunningEfforts, 1)))
	return nil
}

// turnPhase says where an effort stands that waits its turn.
func (e *Engine) turnPhase(ctx context.Context, effort int64) (Phase, error) {
	sess, err := e.loadPlanSession(ctx, effort)
	if err != nil {
		return "", err
	}
	if sess.start.FRDRevision == 0 {
		return PhaseDocuments, nil
	}
	if halted, err := e.planHalted(ctx, effort); err != nil {
		return "", err
	} else if halted {
		return PhaseStopped, nil
	}
	phase, err := e.planningPhase(ctx, effort)
	if err != nil || phase == PhaseQuestions {
		return phase, err
	}
	if _, clear := sess.latestPlan(0); clear {
		return PhaseQueued, nil
	}
	return PhaseReading, nil
}
