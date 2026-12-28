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

// A project builds one effort at a time. Requirements that come while one is open are read and cleared up at
// once, and planned when the effort before them is finished, so that the plan is made against the finished
// code (Q3). Such an effort is "ready" and has no tasks. One that was planned and then parked by hand is
// "ready" too, but has them.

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

// turnsCountsAsBuild reports whether the effort holds a slot: it is being planned or built, and is not paused.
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
	var ready []model.Effort
	for _, ef := range efforts {
		waits, err := e.WaitsItsTurn(ctx, ef)
		if err != nil {
			return err
		}
		if waits {
			ready = append(ready, ef)
		}
	}
	for _, ef := range ready {
		if err := e.clearUp(ctx, p, ef); err != nil {
			return fmt.Errorf("effort %d: %w", ef.ID, err)
		}
	}
	running := 0
	for _, ef := range efforts {
		if turnsCountsAsBuild(ef.Status) {
			running++
		}
	}
	limit := p.MaxRunningEfforts
	if limit < 1 {
		limit = 2
	}
	for _, ef := range ready {
		running, err = e.turnsOffer(ctx, p, ef, limit, running)
		if err != nil {
			return fmt.Errorf("effort %d: %w", ef.ID, err)
		}
	}
	return nil
}

// turnsOffer gives a ready effort its turn when a slot is free and its files allow it, else says what it waits for.
func (e *Engine) turnsOffer(ctx context.Context, p store.Project, ef model.Effort, limit, running int) (int, error) {
	plans, err := e.effortPlans(ctx, ef.ID)
	if err != nil {
		return running, err
	}
	free := running < limit
	if len(plans) == 0 {
		inFront, err := e.buildsInFront(ctx, ef)
		if err != nil {
			return running, err
		}
		if !free || len(inFront) > 0 {
			blocker, reason := model.Effort{}, ""
			if len(inFront) > 0 {
				blocker, reason = inFront[0], turnsOwnFilesUnknown(inFront[0])
			}
			return running, e.waitForTurn(ctx, ef, blocker, reason)
		}
		return e.turnsTake(ctx, p, ef, running)
	}
	plan := plans[len(plans)-1]
	ok, blocker, reason, err := e.canBuildNow(ctx, ef, &plan)
	if err != nil {
		return running, err
	}
	if !free || !ok {
		return running, e.waitForTurn(ctx, ef, blocker, reason)
	}
	return e.turnsTake(ctx, p, ef, running)
}

// turnsTake gives the effort its turn and counts the slot it takes when it holds one.
func (e *Engine) turnsTake(ctx context.Context, p store.Project, ef model.Effort, running int) (int, error) {
	if err := e.takeTurn(ctx, p, ef); err != nil {
		return running, err
	}
	updated, err := e.deps.Store.GetEffort(ctx, ef.ID)
	if err != nil {
		return running, err
	}
	if turnsCountsAsBuild(updated.Status) {
		running++
	}
	return running, nil
}

func oldestFirst(a, b model.Effort) int { return int(a.ID - b.ID) }

// clearUp goes on reading the requirements of an effort whose turn has not come, once the owner has agreed
// to them. A reading that stopped is left alone until the owner starts it again.
func (e *Engine) clearUp(ctx context.Context, p store.Project, ef model.Effort) error {
	sess, err := e.loadPlanSession(ctx, ef.ID)
	if err != nil || sess.start.FRDRevision == 0 {
		return err
	}
	if halted, err := e.planHalted(ctx, ef.ID); err != nil || halted {
		return err
	}
	return e.advancePlan(ctx, p, ef)
}

// takeTurn makes a waiting effort the project's active one. What the owner has agreed to is planned now,
// from the code as it is; an effort with a saved plan is planned again, against the code as it is now.
// The rest becomes an ordinary draft.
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
	_, _ = e.SetFreshBase(ctx, ef.ID) // without an answer from the remote it starts from the base it knows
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
	if len(sess.plans) > 0 {
		if err := e.openPlanSession(ctx, SystemActor, ef.ID); err != nil {
			return err
		}
	}
	ef.Status = next
	return e.advancePlan(ctx, p, ef)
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

// waitForTurn says what an effort with cleared up requirements waits for.
func (e *Engine) waitForTurn(ctx context.Context, ef model.Effort, blocker model.Effort, reason string) error {
	title := blocker.Title
	if title == "" {
		efforts, err := e.deps.Store.ListEfforts(ctx, ef.Project)
		if err != nil {
			return err
		}
		slices.SortFunc(efforts, oldestFirst)
		for _, o := range efforts {
			if o.ID < ef.ID && model.IsActiveEffortStatus(o.Status) {
				title = o.Title
			}
		}
	}
	msg := fmt.Sprintf("The requirements are clear. The plan is made when “%s” is finished, against the finished code.", title)
	if reason != "" {
		msg = fmt.Sprintf("The requirements are clear. It waits for “%s”: %s", title, reason)
	}
	e.setPlanWaiting(ef.ID, msg)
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
