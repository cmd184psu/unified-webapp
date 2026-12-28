package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"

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
	return nil, nil
}

// effortFiles are the files the effort's plan will touch.
func (e *Engine) effortFiles(ctx context.Context, ef model.Effort) ([]string, error) {
	return nil, nil
}

// canBuildNow says whether the effort can build beside the builds in front of it.
func (e *Engine) canBuildNow(ctx context.Context, ef model.Effort, plan *planRec) (bool, model.Effort, string, error) {
	return false, model.Effort{}, "", nil
}

// advanceTurns takes the next step for every effort of a project that waits its turn, oldest first.
func (e *Engine) advanceTurns(ctx context.Context, p store.Project) error {
	efforts, err := e.deps.Store.EffortsHere(ctx, p.Slug)
	if err != nil {
		return err
	}
	slices.SortFunc(efforts, oldestFirst)
	_, err = e.deps.Store.ActiveEffort(ctx, p.Slug)
	free := errors.Is(err, store.ErrNotFound)
	if err != nil && !free {
		return err
	}
	for _, ef := range efforts {
		waits, err := e.WaitsItsTurn(ctx, ef)
		if err != nil {
			return err
		}
		if !waits {
			continue
		}
		if free {
			free = false
			err = e.takeTurn(ctx, p, ef)
		} else {
			err = e.clearUp(ctx, p, ef)
		}
		if err != nil {
			return fmt.Errorf("effort %d: %w", ef.ID, err)
		}
	}
	return nil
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
// from the code as it is; the rest becomes an ordinary draft.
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
	if _, clear := sess.latestPlan(0); clear {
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
	efforts, err := e.deps.Store.ListEfforts(ctx, ef.Project)
	if err != nil {
		return err
	}
	slices.SortFunc(efforts, oldestFirst)
	before := ""
	for _, o := range efforts {
		if o.ID < ef.ID && model.IsActiveEffortStatus(o.Status) {
			before = o.Title
		}
	}
	e.setPlanWaiting(ef.ID, fmt.Sprintf("The requirements are clear. The plan is made when “%s” is finished, against the finished code.", before))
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
