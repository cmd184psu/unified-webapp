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

// The history of one effort's planning. Everything the loop needs is read back from the store, so a
// restart, a lost stage or a second call repeats nothing.

const (
	rolePlanner      = "planner"
	rolePlanReviewer = "plan_reviewer"

	eventPlanStart  = "plan.start"
	eventPlanWarn   = "plan.warning"
	eventPlanHalted = "plan.halted"
)

// planDoc is one revision of a plan, with the round and stage that made it.
type planDoc struct {
	schema.PlanOut
	FRDRevision int   `json:"frd_revision,omitempty"`
	Round       int   `json:"round"`
	Stage       int64 `json:"stage"`
	// Problems are what code found wrong with the plan. Such a plan goes back without a review.
	Problems []string `json:"problems,omitempty"`
	// TooWide are the tasks that write several files. The plan goes back for them too, but not after the last round.
	TooWide []string `json:"too_wide,omitempty"`
}

// PlanReview is one review of a plan. The verdict is worked out by code from the issues that are proven.
type PlanReview struct {
	Revision     int                `json:"revision"`
	Role         string             `json:"role"`
	Round        int                `json:"round"`
	PlanRevision int                `json:"plan_revision"`
	Stage        int64              `json:"stage"`
	Verdict      string             `json:"verdict"`
	Summary      string             `json:"summary,omitempty"`
	Issues       []schema.PlanIssue `json:"issues"`
	// Unproven are issues dropped because the words they quote are not in the requirements (F10).
	Unproven  []schema.PlanIssue `json:"unproven,omitempty"`
	Questions int                `json:"questions,omitempty"`
}

// Plan review verdicts.
const (
	planApproved  = "approve"
	planRevise    = "revise"
	planQuestions = "questions"
	planUnproven  = "unproven" // it found fault but proved none of it
)

// planStart opens a planning session: the requirements it plans from, and the plan it starts from when
// the requirements changed under an earlier one.
type planStart struct {
	After       int64 `json:"after_stage"`
	FRDRevision int   `json:"frd_revision,omitempty"`
	From        int   `json:"from_plan,omitempty"`
}

type planRec struct {
	Revision int
	planDoc
}

// planSession is the part of an effort's history that is newer than its last plan.start.
type planSession struct {
	start   planStart
	stages  []model.Stage
	plans   []planRec // every plan of the effort, oldest first
	reviews []PlanReview
}

func (e *Engine) loadPlanSession(ctx context.Context, effort int64) (*planSession, error) {
	sess := &planSession{}
	events, err := e.effortEvents(ctx, effort, eventPlanStart)
	if err != nil {
		return nil, err
	}
	if n := len(events); n > 0 {
		if err := json.Unmarshal([]byte(events[n-1].DetailJSON), &sess.start); err != nil {
			return nil, err
		}
	}
	stages, err := e.deps.Store.ListEffortStages(ctx, effort)
	if err != nil {
		return nil, err
	}
	for _, st := range stages {
		if st.ID > sess.start.After && isPlanStage(st) {
			sess.stages = append(sess.stages, st)
		}
	}
	if sess.plans, err = e.effortPlans(ctx, effort); err != nil {
		return nil, err
	}
	sess.reviews, err = e.effortPlanReviews(ctx, effort)
	return sess, err
}

// isPlanStage is a stage of the planning loop: a plan, a review of one, or new wording for a requirement.
func isPlanStage(st model.Stage) bool {
	if isAcceptance(st) {
		return false
	}
	return st.Role == rolePlanReviewer || st.Role == rolePlanner && (st.PromptRef == "" || rewordOf(st) != 0)
}

func (e *Engine) effortPlans(ctx context.Context, effort int64) ([]planRec, error) {
	docs, err := e.allDocs(ctx, effort, model.DocPlan)
	if err != nil {
		return nil, err
	}
	var out []planRec
	for _, d := range docs {
		rec := planRec{Revision: d.Revision}
		if err := json.Unmarshal(d.JSON, &rec.planDoc); err != nil {
			return nil, fmt.Errorf("plan revision %d: %w", d.Revision, err)
		}
		out = append(out, rec)
	}
	return out, nil
}

func (e *Engine) effortPlanReviews(ctx context.Context, effort int64) ([]PlanReview, error) {
	docs, err := e.allDocs(ctx, effort, model.DocReview)
	if err != nil {
		return nil, err
	}
	var out []PlanReview
	for _, d := range docs {
		var r PlanReview
		if err := json.Unmarshal(d.JSON, &r); err != nil {
			return nil, fmt.Errorf("review revision %d: %w", d.Revision, err)
		}
		if r.Role == rolePlanReviewer {
			r.Revision = d.Revision
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *planSession) running() bool {
	for _, st := range s.stages {
		if st.State != model.StageDone {
			return true
		}
	}
	return false
}

// last is the newest stage that made or reviewed a plan.
func (s *planSession) last() (model.Stage, bool) {
	for i := len(s.stages) - 1; i >= 0; i-- {
		if rewordOf(s.stages[i]) == 0 {
			return s.stages[i], true
		}
	}
	return model.Stage{}, false
}

// sameRun are the stages of the loop that did the same job as st.
func (s *planSession) sameRun(st model.Stage) []model.Stage {
	var out []model.Stage
	for _, o := range s.stages {
		if o.Role == st.Role && o.PromptRef == st.PromptRef {
			out = append(out, o)
		}
	}
	return out
}

func (s *planSession) planOf(stage int64) (planRec, bool) {
	for _, p := range s.plans {
		if p.Stage == stage {
			return p, true
		}
	}
	return planRec{}, false
}

func (s *planSession) reviewOf(stage int64) (PlanReview, bool) {
	for _, r := range s.reviews {
		if r.Stage == stage {
			return r, true
		}
	}
	return PlanReview{}, false
}

// latestPlan is the newest plan this session made before a stage (0: at all).
func (s *planSession) latestPlan(before int64) (planRec, bool) {
	for i := len(s.plans) - 1; i >= 0; i-- {
		if p := s.plans[i]; p.Stage > s.start.After && (before == 0 || p.Stage < before) {
			return p, true
		}
	}
	return planRec{}, false
}

// planBefore is the plan a planner's stage starts from: this session's newest, else the one the session
// was opened with.
func (s *planSession) planBefore(stage int64) (planRec, bool) {
	if p, ok := s.latestPlan(stage); ok {
		return p, true
	}
	for _, p := range s.plans {
		if s.start.From != 0 && p.Revision == s.start.From {
			return p, true
		}
	}
	return planRec{}, false
}

func (s *planSession) reviewsOf(plan int) []PlanReview {
	var out []PlanReview
	for _, r := range s.reviews {
		if r.PlanRevision == plan {
			out = append(out, r)
		}
	}
	return out
}

// round counts the planner's readable answers so far.
func (s *planSession) round() int {
	n := 0
	for _, st := range s.stages {
		if st.Role == rolePlanner && rewordOf(st) == 0 && st.Outcome == OutcomePass {
			n++
		}
	}
	return n
}

// others are the models the other role of the loop used last, which this one must differ from (F5).
func (s *planSession) others(role string) map[string]Pick {
	out := map[string]Pick{}
	for _, st := range s.stages {
		if st.Role != role {
			out[st.Role] = Pick{Backend: st.Backend, Model: st.Model}
		}
	}
	return out
}

// PlanView is what the pages show about an effort's plan.
type PlanView struct {
	Effort    int64               `json:"effort"`
	Status    string              `json:"status"`
	Rounds    int                 `json:"rounds"`
	Revision  int                 `json:"revision"`
	Plan      *planDoc            `json:"plan,omitempty"`
	Reviews   []PlanReview        `json:"reviews"`
	Questions []model.FRDQuestion `json:"questions"`
	Warnings  []string            `json:"warnings"`
	// Waiting is why the loop cannot take its next step now.
	Waiting string `json:"waiting,omitempty"`
}

// PlanView reports the effort's newest plan, its reviews and the questions about its requirements.
func (e *Engine) PlanView(ctx context.Context, effort int64) (PlanView, error) {
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return PlanView{}, err
	}
	sess, err := e.loadPlanSession(ctx, effort)
	if err != nil {
		return PlanView{}, err
	}
	v := PlanView{Effort: effort, Status: ef.Status, Rounds: sess.round(), Reviews: sess.reviews}
	if v.Reviews == nil {
		v.Reviews = []PlanReview{}
	}
	if n := len(sess.plans); n > 0 {
		v.Revision, v.Plan = sess.plans[n-1].Revision, &sess.plans[n-1].planDoc
	}
	if v.Questions, err = e.deps.Store.ListQuestions(ctx, effort); err != nil {
		return v, err
	}
	if v.Warnings, err = e.planWarnings(ctx, effort); err != nil {
		return v, err
	}
	v.Waiting = e.planWaitingFor(effort, v.Questions)
	return v, nil
}

// planWaitingFor says why planning cannot go on. Open questions come first: they are in the database,
// so the answer is right after a restart too.
func (e *Engine) planWaitingFor(effort int64, qs []model.FRDQuestion) string {
	open := 0
	for _, q := range qs {
		if q.State == store.QuestionOpen {
			open++
		}
	}
	if open > 0 {
		return questionsWait(open)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.planWaiting[effort]
}

// planWarnings are the notes about an effort's plan and its build that still hold.
func (e *Engine) planWarnings(ctx context.Context, effort int64) ([]string, error) {
	out := []string{}
	events, err := e.effortEvents(ctx, effort, eventPlanWarn)
	if err != nil {
		return out, err
	}
	checked, err := e.finalCheckMade(ctx, effort)
	if err != nil {
		return out, err
	}
	for _, ev := range events {
		var d struct {
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(ev.DetailJSON), &d) != nil || d.Message == "" {
			continue
		}
		if checked && strings.HasPrefix(d.Message, noFinalCheck) {
			continue
		}
		out = append(out, d.Message)
	}
	return out, nil
}

// frdRevision is the revision to plan from, or ErrConflict when there are no requirements.
func (e *Engine) frdRevision(ctx context.Context, effort int64) (int, error) {
	d, err := e.deps.Store.GetDoc(ctx, effort, model.DocFRD, 0)
	if errors.Is(err, store.ErrNotFound) {
		return 0, fmt.Errorf("effort %d has no FRD: %w", effort, store.ErrConflict)
	}
	return d.Revision, err
}

func joinLines(items []string) string { return "- " + strings.Join(items, "\n- ") }
