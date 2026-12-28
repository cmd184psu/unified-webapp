package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The planning loop. A planner reads the requirements and either asks about them or writes a plan. Code
// checks the plan. One plan reviewer from another model family then reads the requirements and the plan
// (R1, F5). What it proves goes back to the planner; what it finds in the requirements goes to the
// owner. A plan with nothing left against it becomes the task queue and starts at once (P1).

// GeneratePlan starts planning an effort that has requirements. The loop then runs by itself. On an
// effort that is already planning it only takes the next step.
func (e *Engine) GeneratePlan(ctx context.Context, actor string, effort int64) error {
	e.planMu.Lock()
	defer e.planMu.Unlock()
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	p, err := e.deps.Store.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	switch ef.Status {
	case model.EffortPlanning:
		return e.advancePlan(ctx, p, ef)
	case model.EffortDraft:
	case model.EffortReady:
		waits, err := e.WaitsItsTurn(ctx, ef)
		if err != nil {
			return err
		}
		if !waits {
			return fmt.Errorf("effort %d has its tasks already: %w", effort, store.ErrConflict)
		}
	default:
		return fmt.Errorf("effort %d is %s, a plan cannot be generated: %w", effort, ef.Status, store.ErrConflict)
	}
	if cur, err := e.DraftState(ctx, effort); err != nil {
		return err
	} else if cur.State == "running" {
		return fmt.Errorf("effort %d is still drafting its FRD: %w", effort, store.ErrConflict)
	}
	if err := e.openPlanSession(ctx, actor, effort); err != nil {
		return err
	}
	if ef.Status == model.EffortDraft {
		planning := model.EffortPlanning
		if ef, err = e.deps.Store.UpdateEffort(ctx, actor, effort, store.EffortPatch{Status: &planning}); err != nil {
			return err
		}
	}
	e.changed()
	return e.advancePlan(ctx, p, ef)
}

// openPlanSession marks the start of planning from the newest requirements. A plan made from earlier
// ones is what the planner starts from.
func (e *Engine) openPlanSession(ctx context.Context, actor string, effort int64) error {
	revision, err := e.frdRevision(ctx, effort)
	if err != nil {
		return err
	}
	after, err := e.maxStageID(ctx, effort)
	if err != nil {
		return err
	}
	plans, err := e.effortPlans(ctx, effort)
	if err != nil {
		return err
	}
	start := planStart{After: after, FRDRevision: revision}
	if n := len(plans); n > 0 && len(plans[n-1].Tasks) > 0 {
		start.From = plans[n-1].Revision
	}
	return e.noteEffort(ctx, actor, eventPlanStart, effort, start)
}

// AdvancePlans moves every effort that is being drafted, planned or started one step. It is driven by
// stage completion, the reconcile tick, Start and Retire, and repeating it changes nothing.
func (e *Engine) AdvancePlans(ctx context.Context) error {
	e.planMu.Lock()
	defer e.planMu.Unlock()
	// A service drain (AF-10) lets running stages finish but starts none.
	if h, err := e.deps.Store.ServiceHold(ctx); err != nil || h.Active {
		return err
	}
	projects, err := e.deps.Store.ListProjects(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range projects {
		if err := e.advanceProject(ctx, p); err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", p.Slug, err))
		}
	}
	return errors.Join(errs...)
}

// advanceProject moves every active effort of the project, oldest first, and then those that wait behind
// them. More than one effort can be open at a time, so no effort is left to wait for another.
func (e *Engine) advanceProject(ctx context.Context, p store.Project) error {
	efforts, err := e.deps.Store.ActiveEfforts(ctx, p.Slug)
	if err != nil {
		return err
	}
	var errs []error
	for _, ef := range efforts {
		if err := e.advanceBeforeRun(ctx, p, ef); err != nil {
			errs = append(errs, fmt.Errorf("effort %d: %w", ef.ID, err))
		}
	}
	errs = append(errs, e.advanceTurns(ctx, p))
	return errors.Join(errs...)
}

func (e *Engine) advanceBeforeRun(ctx context.Context, p store.Project, ef model.Effort) error {
	switch ef.Status {
	case model.EffortDraft:
		return e.advanceDraft(ctx, p, ef)
	case model.EffortPlanning:
		return e.advancePlan(ctx, p, ef)
	case model.EffortQueueDraft:
		return e.healQueueStatus(ctx, ef)
	case model.EffortQueueAppr:
		return e.startPlanned(ctx, ef)
	}
	return nil
}

// advancePlan takes the next step of a planning effort. planMu is held.
func (e *Engine) advancePlan(ctx context.Context, p store.Project, ef model.Effort) error {
	sess, err := e.loadPlanSession(ctx, ef.ID)
	if err != nil || sess.running() {
		return err
	}
	if waits, err := e.settleQuestions(ctx, p, ef, sess); err != nil || waits {
		return err
	}
	last, ok := sess.last()
	if !ok {
		return e.startEffortStage(ctx, p, ef.ID, rolePlanner, nil, "")
	}
	if isReading(last) {
		return e.afterReading(ctx, p, ef, sess, last)
	}
	if IsInfra(last.Outcome) {
		return e.retryPlanStage(ctx, p, ef, sess, last)
	}
	if last.Outcome != OutcomePass {
		return e.haltPlan(ctx, ef, last, "stage ended "+last.Outcome)
	}
	if last.Role == rolePlanner {
		return e.afterPlan(ctx, p, ef, sess, last)
	}
	return e.afterPlanReview(ctx, p, ef, sess, last)
}

// retryPlanStage repeats a stage that failed for a reason outside the work, on a model that did not just fail.
func (e *Engine) retryPlanStage(ctx context.Context, p store.Project, ef model.Effort, sess *planSession, last model.Stage) error {
	step, err := e.effortInfra(ctx, p, sess.sameRun(last), last)
	switch {
	case err != nil:
		return err
	case step.Halt != "":
		return e.haltPlan(ctx, ef, last, step.Halt)
	case step.Retry:
		return e.startEffortStageRef(ctx, p, ef.ID, last.Role, sess.others(last.Role), step.Avoid, last.PromptRef)
	}
	return nil
}

func failedRun(run []model.Stage) []model.Stage {
	var out []model.Stage
	for _, st := range run {
		if IsInfra(st.Outcome) {
			out = append(out, st)
		}
	}
	return out
}

// afterPlan handles the planner's answer: questions go to the owner, a faulty plan goes back, and a
// sound one goes to the plan reviewer.
func (e *Engine) afterPlan(ctx context.Context, p store.Project, ef model.Effort, sess *planSession, st model.Stage) error {
	plan, ok := sess.planOf(st.ID)
	if !ok {
		out, err := schema.Parse[schema.PlanOut](st.Parsed)
		if err != nil {
			return fmt.Errorf("stage %d: %w", st.ID, err)
		}
		if len(out.Questions) > 0 {
			if reading, err := e.startReading(ctx, p, ef, sess); err != nil || reading {
				return err
			}
		}
		asked, err := e.askOwner(ctx, ef.ID, st, sess.start.FRDRevision, out.Questions)
		if err != nil || asked {
			return err
		}
		if plan, err = e.savePlan(ctx, p, ef, sess, st, out); err != nil {
			return err
		}
	}
	if ef.Status == model.EffortReady {
		return nil // its turn decides what happens to the plan (advanceTurns)
	}
	limit, err := e.planRoundLimit(ctx, p)
	if err != nil {
		return err
	}
	last := sess.round() >= limit
	if len(plan.Problems) == 0 && (len(plan.TooWide) == 0 || last) {
		return e.startEffortStage(ctx, p, ef.ID, rolePlanReviewer, sess.others(rolePlanReviewer), "")
	}
	if last {
		return e.haltPlan(ctx, ef, st, fmt.Sprintf("the plan still has faults after %d rounds: %s", limit, strings.Join(plan.Problems, "; ")))
	}
	return e.startEffortStage(ctx, p, ef.ID, rolePlanner, sess.others(rolePlanner), "")
}

func (e *Engine) planRoundLimit(ctx context.Context, p store.Project) (int, error) {
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	return set.PlanMaxRounds, err
}

// savePlan stores a plan with what code finds wrong with it.
func (e *Engine) savePlan(ctx context.Context, p store.Project, ef model.Effort, sess *planSession, st model.Stage, out schema.PlanOut) (planRec, error) {
	f, _, err := e.effortFRDRevision(ctx, ef.ID, sess.start.FRDRevision)
	if err != nil {
		return planRec{}, err
	}
	out.Questions = nil
	out = tidyTests(out)
	doc := planDoc{PlanOut: out, FRDRevision: sess.start.FRDRevision, Round: sess.round(), Stage: st.ID}
	if doc.Problems, err = e.planProblems(ctx, p, ef.ID, f, out); err != nil {
		return planRec{}, err
	}
	if doc.TooWide, err = e.wideTasks(ctx, p, ef.ID, out); err != nil {
		return planRec{}, err
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return planRec{}, err
	}
	saved, err := e.deps.Store.SaveDoc(ctx, st.Role+":"+st.Model, ef.ID, model.DocPlan, raw)
	return planRec{Revision: saved.Revision, planDoc: doc}, err
}

// afterPlanReview handles the plan reviewer's answer.
func (e *Engine) afterPlanReview(ctx context.Context, p store.Project, ef model.Effort, sess *planSession, st model.Stage) error {
	plan, ok := sess.latestPlan(st.ID)
	if !ok {
		return e.haltPlan(ctx, ef, st, "the plan it reviewed is gone")
	}
	review, ok := sess.reviewOf(st.ID)
	if !ok {
		var err error
		if review, err = e.savePlanReview(ctx, ef, sess, st, plan); err != nil {
			return err
		}
	}
	switch review.Verdict {
	case planQuestions:
		return e.advancePlan(ctx, p, ef) // they are saved: this waits for the owner
	case planUnproven:
		if len(sess.reviewsOf(plan.Revision)) < 2 { // ask once more: it may only have copied the words badly
			return e.startEffortStage(ctx, p, ef.ID, rolePlanReviewer, sess.others(rolePlanReviewer), "")
		}
	case planRevise:
		return e.reviseOrBuild(ctx, p, ef, sess, st, plan, review)
	}
	return e.buildQueue(ctx, p, ef, plan, nil)
}

// reviseOrBuild sends a plan back for the proven issues. After the last round it is built as it is, with
// the issues shown to the owner and the workers: the work reviewers and the final check still stand between it and the owner.
func (e *Engine) reviseOrBuild(ctx context.Context, p store.Project, ef model.Effort, sess *planSession, st model.Stage, plan planRec, review PlanReview) error {
	limit, err := e.planRoundLimit(ctx, p)
	if err != nil {
		return err
	}
	if sess.round() < limit {
		return e.startEffortStage(ctx, p, ef.ID, rolePlanner, sess.others(rolePlanner), "")
	}
	for _, is := range review.Issues {
		msg := fmt.Sprintf("Built with this still open after %d rounds: requirement %s, %s", limit, is.Requirement, is.Problem)
		if err := e.warnOnce(ctx, ef.ID, msg); err != nil {
			return err
		}
	}
	return e.buildQueue(ctx, p, ef, plan, review.Issues)
}

// savePlanReview keeps the issues whose quoted words are really in the requirements, passes the questions
// on to the owner, and works out the verdict.
func (e *Engine) savePlanReview(ctx context.Context, ef model.Effort, sess *planSession, st model.Stage, plan planRec) (PlanReview, error) {
	out, err := schema.Parse[schema.PlanReviewOut](st.Parsed)
	if err != nil {
		return PlanReview{}, fmt.Errorf("stage %d: %w", st.ID, err)
	}
	f, _, err := e.effortFRDRevision(ctx, ef.ID, plan.FRDRevision)
	if err != nil {
		return PlanReview{}, err
	}
	r := PlanReview{Role: st.Role, Round: plan.Round, PlanRevision: plan.Revision, Stage: st.ID, Summary: out.Summary}
	r.Issues, r.Unproven = provenIssues(f, out.Issues)
	asked, err := e.askOwner(ctx, ef.ID, st, plan.FRDRevision, out.Questions)
	if err != nil {
		return r, err
	}
	switch {
	case asked:
		r.Verdict, r.Questions = planQuestions, len(out.Questions)
	case len(r.Issues) > 0:
		r.Verdict = planRevise
	case len(r.Unproven) > 0:
		r.Verdict = planUnproven
	default:
		r.Verdict = planApproved
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return r, err
	}
	saved, err := e.deps.Store.SaveDoc(ctx, st.Role+":"+st.Model, ef.ID, model.DocReview, raw)
	r.Revision = saved.Revision
	sess.reviews = append(sess.reviews, r)
	return r, err
}

// provenIssues splits the issues by whether the words they quote stand in the requirements (F10).
func provenIssues(f model.FRD, issues []schema.PlanIssue) (proven, unproven []schema.PlanIssue) {
	proven = []schema.PlanIssue{}
	for _, is := range issues {
		if model.WordsStand(f, is.Quote) {
			proven = append(proven, is)
		} else {
			unproven = append(unproven, is)
		}
	}
	return proven, unproven
}

// haltPlan gives up a planning session that cannot go on. The effort returns to draft, with the reason,
// and planning can be started again.
func (e *Engine) haltPlan(ctx context.Context, ef model.Effort, last model.Stage, reason string) error {
	defer e.changed()
	if ef.Status != model.EffortReady { // one that waits its turn goes on waiting
		draft := model.EffortDraft
		if _, err := e.deps.Store.UpdateEffort(ctx, SystemActor, ef.ID, store.EffortPatch{Status: &draft}); err != nil {
			return err
		}
	}
	e.setPlanWaiting(ef.ID, "planning stopped: "+reason)
	return e.noteEffort(ctx, SystemActor, eventPlanHalted, ef.ID, map[string]any{"stage": last.ID, "role": last.Role, "reason": reason})
}
