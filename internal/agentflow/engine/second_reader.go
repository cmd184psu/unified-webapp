package engine

import (
	"context"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The owner answers questions about the requirements in one sitting (F3). So when the planner has some,
// the plan reviewer reads the requirements too before any question is shown (F5). It does so once for an
// effort. A reader that is not available holds nothing up: its plan review reads the requirements later.

// readingRef marks the plan reviewer's stage that reads the requirements and has no plan to review.
const readingRef = "second_reader"

func isReading(st model.Stage) bool { return st.Role == rolePlanReviewer && st.PromptRef == readingRef }

// startReading starts the second reading, once for an effort. It says whether it did.
func (e *Engine) startReading(ctx context.Context, p store.Project, ef model.Effort, sess *planSession) (bool, error) {
	stages, err := e.deps.Store.ListEffortStages(ctx, ef.ID)
	if err != nil {
		return false, err
	}
	for _, st := range stages {
		if st.Role == rolePlanReviewer {
			return false, nil
		}
	}
	others := sess.others(rolePlanReviewer)
	if _, _, reason, err := e.pickEffortStage(ctx, p, rolePlanReviewer, others, ""); err != nil || reason != "" {
		return false, err
	}
	return true, e.startEffortStageRef(ctx, p, ef.ID, rolePlanReviewer, others, "", readingRef)
}

// afterReading shows the owner what both models ask. A reading that failed adds nothing.
func (e *Engine) afterReading(ctx context.Context, p store.Project, ef model.Effort, sess *planSession, reading model.Stage) error {
	first, asked, err := sess.askedBefore(reading.ID)
	if err != nil {
		return err
	}
	if _, err := e.askOwner(ctx, ef.ID, first, sess.start.FRDRevision, asked); err != nil {
		return err
	}
	if reading.Outcome == OutcomePass {
		out, err := schema.Parse[schema.PlanReviewOut](reading.Parsed)
		if err != nil {
			return err
		}
		if _, err := e.askOwner(ctx, ef.ID, reading, sess.start.FRDRevision, out.Questions); err != nil {
			return err
		}
	}
	return e.advancePlan(ctx, p, ef)
}

// askedBefore is the planner's stage before a reading, with the questions it asked.
func (s *planSession) askedBefore(reading int64) (model.Stage, []schema.PlanQuestion, error) {
	for i := len(s.stages) - 1; i >= 0; i-- {
		st := s.stages[i]
		if st.ID > reading || st.Role != rolePlanner || st.Outcome != OutcomePass || rewordOf(st) != 0 {
			continue
		}
		out, err := schema.Parse[schema.PlanOut](st.Parsed)
		return st, out.Questions, err
	}
	return model.Stage{}, nil, nil
}

// readingPrompt is the second reader's prompt.
func (e *Engine) readingPrompt(ctx context.Context, st model.Stage) (string, error) {
	sess, err := e.loadPlanSession(ctx, st.Effort)
	if err != nil {
		return "", err
	}
	f, _, err := e.effortFRDRevision(ctx, st.Effort, sess.start.FRDRevision)
	if err != nil {
		return "", err
	}
	settled, err := e.settledPoints(ctx, st.Effort)
	if err != nil {
		return "", err
	}
	_, asked, err := sess.askedBefore(st.ID)
	if err != nil {
		return "", err
	}
	var points []string
	for _, q := range asked {
		points = append(points, askedPoint(q))
	}
	return fillPrompt(readingRef, map[string]string{
		"{{FRD}}": model.RequirementLines(f), "{{SETTLED}}": settled, "{{ASKED}}": joinLines(points),
	})
}

// askedPoint is a question already asked, with the wording proposed for it.
func askedPoint(q schema.PlanQuestion) string {
	lines := []string{strings.TrimSpace(q.Problem)}
	for _, c := range q.Changes {
		if c.Text == "" {
			lines = append(lines, "  Proposed: "+c.Requirement+" is taken out.")
			continue
		}
		lines = append(lines, "  Proposed: "+c.Requirement+" "+c.Text)
	}
	return strings.Join(lines, "\n")
}

const (
	keepTheRest   = " keep everything the line says that is not in question, because what you leave out is gone"
	readFromStart = "First the requirements, alone. Would anyone building from them have to guess? Look for two lines that cannot both be true, a line two careful people would build in two ways, and something that must be decided and is not. Report each one in `questions`, with the lines copied word for word and new wording in `changes` (the full new text of each line that changes;" + keepTheRest + "). The owner decides. Do not ask again about a point listed as settled."
	readBefore    = "The requirements were read before, and the owner has answered what was asked. Do not read them for new questions. Use `questions` only when two lines cannot both be true, or when the plan cannot be right without the owner's answer: copy the lines word for word and give the full new text of each line that changes in `changes`;" + keepTheRest + ". A detail that a sensible builder can settle without breaking a line is not a question."
)

// readingRules tell the plan reviewer whether the requirements still have to be read from the start.
func (e *Engine) readingRules(ctx context.Context, st model.Stage) (string, error) {
	stages, err := e.deps.Store.ListEffortStages(ctx, st.Effort)
	if err != nil {
		return "", err
	}
	for _, o := range stages {
		if o.ID != st.ID && o.Role == rolePlanReviewer && o.Outcome == OutcomePass && !isAcceptance(o) {
			return readBefore, nil
		}
	}
	return readFromStart, nil
}
