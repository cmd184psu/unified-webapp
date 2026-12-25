package engine

import (
	"context"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// PlanAgreed makes the requirements that the owner has just agreed to count for a plan that is being made. Work on
// older ones is stopped, and planning starts again from the new ones. While a question waits for the owner nothing
// runs, and its answer starts planning from the newest requirements anyway.
func (e *Engine) PlanAgreed(ctx context.Context, actor string, effort int64) error {
	e.planMu.Lock()
	defer e.planMu.Unlock()
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil || ef.Status != model.EffortPlanning {
		return err
	}
	sess, err := e.loadPlanSession(ctx, effort)
	if err != nil {
		return err
	}
	revision, err := e.frdRevision(ctx, effort)
	if err != nil || revision <= sess.start.FRDRevision {
		return err
	}
	asked, err := e.sessionQuestions(ctx, effort, sess)
	if err != nil || len(asked) > 0 {
		return err
	}
	if err := e.cancelStages(ctx, sess.stages, "the requirements changed"); err != nil {
		return err
	}
	if err := e.openPlanSession(ctx, actor, effort); err != nil {
		return err
	}
	p, err := e.deps.Store.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	e.changed()
	return e.advancePlan(ctx, p, ef)
}
