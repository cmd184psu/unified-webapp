package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// What the planner and the plan reviewer need settled about the requirements goes to the owner, one
// question at a time (F3 to F7). A model proposes wording and never changes the requirements itself.
// The owner accepts the wording, answers in their own words, which the planner turns into new wording
// to accept, or leaves the lines as they are. When all are settled, planning starts from the new text.

// rewordPrefix marks the planner's stage that turns the owner's words into requirement lines.
const rewordPrefix = "reword:"

// rewordOf is the question a stage finds new wording for, or 0.
func rewordOf(st model.Stage) int64 {
	id, ok := strings.CutPrefix(st.PromptRef, rewordPrefix)
	if !ok {
		return 0
	}
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

func parseReword(final string) (json.RawMessage, string, error) {
	raw, err := schema.ExtractFinal(final)
	if err != nil {
		return nil, "", err
	}
	if _, err := schema.Parse[schema.RewordOut](raw); err != nil {
		return nil, "", err
	}
	return raw, OutcomePass, nil
}

// askOwner saves a stage's questions and says whether any are left for the owner: one about lines the
// owner has already decided to keep is dropped.
func (e *Engine) askOwner(ctx context.Context, effort int64, st model.Stage, revision int, asked []schema.PlanQuestion) (bool, error) {
	if len(asked) == 0 {
		return false, nil
	}
	f, _, err := e.effortFRDRevision(ctx, effort, revision)
	if err != nil {
		return false, err
	}
	settled, err := e.deps.Store.ListQuestions(ctx, effort)
	if err != nil {
		return false, err
	}
	var qs []model.FRDQuestion
	for _, a := range asked {
		q := model.FRDQuestion{Kind: a.Kind, Problem: a.Problem, Lines: standingLines(f, a.Lines, a.Changes), Changes: a.Changes}
		if !alreadyAsked(settled, q) {
			qs = append(qs, q)
		}
	}
	if len(qs) == 0 {
		return false, nil
	}
	e.changed()
	return true, e.deps.Store.AddQuestions(ctx, effort, st.ID, revision, st.Role+":"+st.Model, qs)
}

// standingLines gives the lines that a question quotes, and then the others that it would change, each once and with its
// full text from the requirements, whatever the model copied. The owner sees what a change takes out only beside the old
// line. A line that does not exist is left out.
func standingLines(f model.FRD, quoted []model.QuotedLine, changes []model.LineChange) []model.QuotedLine {
	var names []string
	for _, q := range quoted {
		names = append(names, q.Requirement)
	}
	for _, c := range changes {
		names = append(names, c.Requirement)
	}
	out := []model.QuotedLine{}
	for _, name := range names {
		line := model.QuotedLine{Requirement: strings.TrimSpace(name), Text: lineText(f, name)}
		if line.Text != "" && !slices.Contains(out, line) {
			out = append(out, line)
		}
	}
	return out
}

// alreadyAsked says a question is one the owner has: the same words about the same lines, or lines the
// owner has said to leave as they are.
func alreadyAsked(before []model.FRDQuestion, q model.FRDQuestion) bool {
	for _, b := range before {
		if len(b.Lines) == 0 || !slices.Equal(b.Lines, q.Lines) {
			continue
		}
		if b.State == store.QuestionLeft || b.Problem == q.Problem {
			return true
		}
	}
	return false
}

// settleQuestions takes the next step on this session's questions. waits is true while planning cannot
// go on, or has just started again from the settled requirements.
func (e *Engine) settleQuestions(ctx context.Context, p store.Project, ef model.Effort, sess *planSession) (waits bool, err error) {
	asked, err := e.sessionQuestions(ctx, ef.ID, sess)
	if err != nil {
		return true, err
	}
	open := 0
	for _, q := range asked {
		switch q.State {
		case store.QuestionRewording:
			return true, e.rewordStep(ctx, p, ef, sess, q)
		case store.QuestionOpen:
			open++
		}
	}
	switch {
	case len(asked) == 0:
		return false, nil
	case open > 0:
		e.setPlanWaiting(ef.ID, questionsWait(open))
		return true, nil
	}
	return true, e.planAgain(ctx, p, ef)
}

// sessionQuestions are the questions asked since planning last started.
func (e *Engine) sessionQuestions(ctx context.Context, effort int64, sess *planSession) ([]model.FRDQuestion, error) {
	all, err := e.deps.Store.ListQuestions(ctx, effort)
	var asked []model.FRDQuestion
	for _, q := range all {
		if q.Stage > sess.start.After {
			asked = append(asked, q)
		}
	}
	return asked, err
}

// openQuestions counts the questions that wait for the owner, and says since when.
func (e *Engine) openQuestions(ctx context.Context, effort int64) (int, time.Time, error) {
	qs, err := e.deps.Store.ListQuestions(ctx, effort)
	n, since := 0, time.Time{}
	for _, q := range qs {
		if q.State != store.QuestionOpen {
			continue
		}
		if n == 0 {
			since = time.UnixMilli(q.Created)
		}
		n++
	}
	return n, since, err
}

func questionsWait(n int) string {
	if n == 1 {
		return "1 question about the requirements waits for you"
	}
	return fmt.Sprintf("%d questions about the requirements wait for you", n)
}

// planAgain starts planning from the requirements the owner has just settled.
func (e *Engine) planAgain(ctx context.Context, p store.Project, ef model.Effort) error {
	revision, err := e.frdRevision(ctx, ef.ID)
	if err != nil {
		return err
	}
	if _, err := e.deps.Store.ApproveDoc(ctx, SystemActor, ef.ID, model.DocFRD, revision); err != nil {
		return err
	}
	if err := e.openPlanSession(ctx, SystemActor, ef.ID); err != nil {
		return err
	}
	return e.advancePlan(ctx, p, ef)
}

// rewordStep has the planner put the owner's words into requirement lines, then shows them to the owner.
func (e *Engine) rewordStep(ctx context.Context, p store.Project, ef model.Effort, sess *planSession, q model.FRDQuestion) error {
	ref := rewordPrefix + strconv.FormatInt(q.ID, 10)
	var last model.Stage
	for _, st := range sess.stages {
		if st.PromptRef == ref && st.ID > q.RewordAfter {
			last = st
		}
	}
	switch {
	case last.ID == 0:
		return e.startEffortStageRef(ctx, p, ef.ID, rolePlanner, nil, "", ref)
	case IsInfra(last.Outcome):
		return e.retryPlanStage(ctx, p, ef, sess, last)
	case last.Outcome != OutcomePass:
		return e.haltPlan(ctx, ef, last, "stage ended "+last.Outcome)
	}
	out, err := schema.Parse[schema.RewordOut](last.Parsed)
	if err != nil {
		return fmt.Errorf("stage %d: %w", last.ID, err)
	}
	revision, err := e.frdRevision(ctx, ef.ID)
	if err != nil {
		return err
	}
	if err := e.deps.Store.ReproposeQuestion(ctx, q.ID, revision, out.Changes); err != nil {
		return err
	}
	e.changed()
	return e.advancePlan(ctx, p, ef)
}

// QuestionAnswer is what the owner decided: take the proposed wording, keep the lines as they are, or
// words of their own.
type QuestionAnswer struct {
	Accept bool   `json:"accept"`
	Keep   bool   `json:"keep"`
	Text   string `json:"text"`
}

// AnswerQuestion records the owner's answer to one question and takes the next step.
func (e *Engine) AnswerQuestion(ctx context.Context, actor string, effort, id int64, a QuestionAnswer) error {
	e.planMu.Lock()
	defer e.planMu.Unlock()
	q, err := e.deps.Store.GetQuestion(ctx, id)
	if err != nil {
		return err
	}
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	if q.Effort != effort || q.State != store.QuestionOpen || ef.Status != model.EffortPlanning && ef.Status != model.EffortReady {
		return fmt.Errorf("question %d is not waiting for an answer: %w", id, store.ErrConflict)
	}
	p, err := e.deps.Store.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(a.Text)
	switch {
	case a.Accept:
		err = e.acceptWording(ctx, actor, q)
	case a.Keep:
		err = e.deps.Store.AnswerQuestion(ctx, actor, id, store.QuestionLeft, text, 0)
	case text != "":
		err = e.rewordQuestion(ctx, actor, q, text)
	default:
		err = store.Invalid("text", "accept the wording, keep the lines, or say what they should be")
	}
	if err != nil {
		return err
	}
	e.changed()
	return e.advancePlan(ctx, p, ef)
}

func (e *Engine) rewordQuestion(ctx context.Context, actor string, q model.FRDQuestion, text string) error {
	after, err := e.maxStageID(ctx, q.Effort)
	if err != nil {
		return err
	}
	return e.deps.Store.AnswerQuestion(ctx, actor, q.ID, store.QuestionRewording, text, after)
}

// acceptWording puts the agreed wording into the requirements. When another answer has changed the same
// line since the wording was written, the planner first brings the two together.
func (e *Engine) acceptWording(ctx context.Context, actor string, q model.FRDQuestion) error {
	asked, _, err := e.effortFRDRevision(ctx, q.Effort, q.FRDRevision)
	if err != nil {
		return err
	}
	now, _, err := e.effortFRDRevision(ctx, q.Effort, 0)
	if err != nil {
		return err
	}
	if moved := clashingLines(asked, now, q.Changes); len(moved) > 0 {
		return e.rewordQuestion(ctx, actor, q, "Yes to the wording you proposed. Another answer has changed "+
			strings.Join(moved, ", ")+" since. Bring the two together and lose neither.")
	}
	changed, err := model.ChangeFRD(now, q.Changes)
	if err != nil {
		return store.Invalid("accept", err.Error())
	}
	raw, err := json.Marshal(changed)
	if err != nil {
		return err
	}
	if _, err := e.deps.Store.SaveDoc(ctx, actor, q.Effort, model.DocFRD, raw); err != nil {
		return err
	}
	if err := e.deps.Store.AnswerQuestion(ctx, actor, q.ID, store.QuestionAgreed, "", 0); err != nil {
		return err
	}
	return e.quoteLinesAgain(ctx, q.Effort, changed)
}

// clashingLines are the lines of a change that another answer has changed since it was proposed, and whose
// new wording does not hold what that answer put there.
func clashingLines(asked, now model.FRD, changes []model.LineChange) []string {
	var out []string
	for _, c := range changes {
		text := lineText(now, c.Requirement)
		if lineText(asked, c.Requirement) != text && !model.KeepsWording(text, c.Text) {
			out = append(out, c.Requirement)
		}
	}
	return out
}

// quoteLinesAgain has the questions that are not settled yet quote their lines as they read now.
func (e *Engine) quoteLinesAgain(ctx context.Context, effort int64, f model.FRD) error {
	qs, err := e.deps.Store.ListQuestions(ctx, effort)
	if err != nil {
		return err
	}
	for _, q := range qs {
		if q.State != store.QuestionOpen && q.State != store.QuestionRewording {
			continue
		}
		lines := standingLines(f, q.Lines, q.Changes)
		if slices.Equal(lines, q.Lines) {
			continue
		}
		if err := e.deps.Store.SetQuestionLines(ctx, q.ID, lines); err != nil {
			return err
		}
	}
	return nil
}

// lineText is what a requirement or an acceptance criterion says, or "" when there is none of that name.
func lineText(f model.FRD, id string) string {
	id = strings.TrimSpace(id)
	for _, r := range f.Requirements {
		if r.ID == id {
			return r.Description
		}
	}
	for _, c := range f.AcceptanceCriteria {
		if c.ID == id {
			return c.Criterion
		}
	}
	return ""
}

// settledPoints tells a model what the owner has decided, so that it is not asked again.
func (e *Engine) settledPoints(ctx context.Context, effort int64) (string, error) {
	qs, err := e.deps.Store.ListQuestions(ctx, effort)
	if err != nil {
		return "", err
	}
	var points []string
	for _, q := range qs {
		switch q.State {
		case store.QuestionAgreed:
			points = append(points, q.Problem+" Settled: the requirements above already say what the owner decided.")
		case store.QuestionLeft:
			points = append(points, strings.TrimSpace(q.Problem+" Settled: the owner wants the lines as they are. "+q.Answer))
		}
	}
	if len(points) == 0 {
		return "", nil
	}
	return "## Points the owner has settled\n\nDo not ask about these again.\n\n" + joinLines(points) + "\n", nil
}
