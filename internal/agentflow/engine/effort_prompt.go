package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func compactJSON(raw []byte) string {
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return string(raw)
	}
	return b.String()
}

// verifyScopeText tells the critic and compiler which commands the project's verifier runs, so a
// plan whose tests fall outside them is caught while it is still a plan (effort 147).
func (e *Engine) verifyScopeText(ctx context.Context, project string) string {
	p, err := e.deps.Store.GetProject(ctx, project)
	if err != nil || len(p.FeedbackCmds) == 0 {
		return verify.DetectedChecks
	}
	var b strings.Builder
	for _, c := range p.FeedbackCmds {
		b.WriteString("- `" + c + "`\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// EffortPrompt builds the prompt of a stage that belongs to an effort and not to one task: the role's
// prompt with its inputs filled in, and the project's rulings after it. A model that opens files gets the
// long inputs as files.
func (e *Engine) EffortPrompt(ctx context.Context, st model.Stage, opensFiles bool) (string, error) {
	p, err := e.deps.Store.GetEffortProject(ctx, st.Effort)
	if err != nil {
		return "", err
	}
	if isCoordinator(st) {
		return e.coordinatorPrompt(ctx, st)
	}
	text, err := e.effortPromptText(ctx, st, opensFiles)
	if err != nil {
		return "", err
	}
	if h := e.rulingHeader(ctx, st, p, nil); h != "" {
		text += "\n\n" + h
	}
	return text, nil
}

func (e *Engine) effortPromptText(ctx context.Context, st model.Stage, opensFiles bool) (string, error) {
	switch {
	case draftPurpose(st) != "":
		return e.draftPrompt(ctx, st, draftPurpose(st))
	case isReleaseReview(st):
		return e.releaseReviewPrompt(ctx, st)
	case isAcceptance(st):
		return e.acceptancePrompt(ctx, st)
	case isJudge(st):
		return e.judgePrompt(ctx, st)
	case rewordOf(st) != 0:
		return e.rewordPrompt(ctx, st)
	case isReading(st):
		return e.readingPrompt(ctx, st)
	}
	return e.planPrompt(ctx, st, opensFiles)
}

// planPrompt is the prompt of the planner or the plan reviewer.
func (e *Engine) planPrompt(ctx context.Context, st model.Stage, opensFiles bool) (string, error) {
	sess, err := e.loadPlanSession(ctx, st.Effort)
	if err != nil {
		return "", err
	}
	if st.ID > 0 && st.ID <= sess.start.After {
		return "", fmt.Errorf("stage %d belongs to an earlier planning session: %w", st.ID, store.ErrConflict)
	}
	ef, err := e.deps.Store.GetEffort(ctx, st.Effort)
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
	standards, err := e.houseRules(ctx, nil, false)
	if err != nil {
		return "", err
	}
	earlier, err := e.revisionContext(sess, st.ID, opensFiles)
	if err != nil {
		return "", err
	}
	reading, err := e.readingRules(ctx, st)
	if err != nil {
		return "", err
	}
	groups, err := e.groupSection(ctx, ef.Project, st.Role)
	if err != nil {
		return "", err
	}
	long, err := e.longFilesText(ctx, ef)
	if err != nil {
		return "", err
	}
	research, err := e.researchSection(ctx, ef.Project, st.Role)
	if err != nil {
		return "", err
	}
	fill := map[string]string{
		"{{READ_REQUIREMENTS}}": reading,
		"{{FRD}}":               model.RequirementLines(f),
		"{{SETTLED}}":           settled,
		"{{REVISION_CONTEXT}}":  earlier,
		"{{GROUPS}}":            groups + long,
		"{{RESEARCH}}":          research,
		"{{PLAN_JSON}}":         "null",
		"{{CHECK_SCOPE}}":       e.verifyScopeText(ctx, ef.Project),
		"{{STANDARDS}}":         standards,
		"{{DELIBERATE_RULES}}":  "",
		"{{DELIBERATE_CHECKS}}": "",
	}
	if pl, ok := sess.latestPlan(st.ID); ok {
		fill["{{PLAN_JSON}}"] = planJSON(pl.PlanOut)
	}
	if ef.Deliberate {
		fill["{{DELIBERATE_RULES}}"], fill["{{DELIBERATE_CHECKS}}"] = deliberatePlannerRules, deliberateReviewChecks
	}
	return fillPrompt(st.Role, fill)
}

func (e *Engine) rewordPrompt(ctx context.Context, st model.Stage) (string, error) {
	q, err := e.deps.Store.GetQuestion(ctx, rewordOf(st))
	if err != nil {
		return "", err
	}
	f, _, err := e.effortFRDRevision(ctx, st.Effort, 0)
	if err != nil {
		return "", err
	}
	return fillPrompt("reword", map[string]string{
		"{{FRD}}": model.RequirementLines(f), "{{QUESTION}}": questionText(q), "{{ANSWER}}": q.Answer,
	})
}

func questionText(q model.FRDQuestion) string {
	var b strings.Builder
	b.WriteString(q.Problem + "\n")
	for _, l := range q.Lines {
		fmt.Fprintf(&b, "\n%s %s", l.Requirement, l.Text)
	}
	b.WriteString("\n\nThe wording you proposed:\n")
	for _, c := range q.Changes {
		if c.Text == "" {
			fmt.Fprintf(&b, "\n%s (taken out)", c.Requirement)
			continue
		}
		fmt.Fprintf(&b, "\n%s %s", c.Requirement, c.Text)
	}
	return b.String()
}

// fillPrompt loads a role's prompt and puts its inputs in.
func fillPrompt(name string, fill map[string]string) (string, error) {
	text, err := prompts.Load(name)
	if err != nil {
		return "", err
	}
	for k, v := range fill {
		text = strings.ReplaceAll(text, k, v)
	}
	return text, nil
}

func planJSON(p schema.PlanOut) string {
	b, _ := json.MarshalIndent(p, "", " ")
	return string(b)
}

// revisionContext gives a planner the plan it starts from and what was found wrong with it. A plan made
// before the owner settled the requirements comes with that said.
func (e *Engine) revisionContext(sess *planSession, stage int64, opensFiles bool) (string, error) {
	prev, ok := sess.planBefore(stage)
	if !ok {
		return "", nil
	}
	var b strings.Builder
	b.WriteString("## Your earlier plan\n\n")
	if prev.Stage <= sess.start.After {
		b.WriteString("You made this plan before the requirements changed. Keep what still fits, change what does not, and give the whole plan again.\n")
	} else {
		b.WriteString("Keep every part that is fine, change only what the faults below ask for, and give the whole plan again.\n")
	}
	if opensFiles {
		file := filepath.Join(e.StageDir(stage), earlierPlanFile)
		if err := writeStageFile(file, planToRead(prev.PlanOut)); err != nil {
			return "", err
		}
		b.WriteString("\nIt is in the file " + file + ". Open it first. Long task texts stand below the plan there; in your reply, put each one back into its task's `prompt`, in full.\n")
	} else {
		b.WriteString("\n```json\n" + planJSON(prev.PlanOut) + "\n```\n")
	}
	faults := slices.Concat(prev.Problems, prev.TooWide)
	for _, r := range sess.reviewsOf(prev.Revision) {
		for _, is := range r.Issues {
			faults = append(faults, fmt.Sprintf("Requirement %s says %q. %s %s", is.Requirement, is.Quote, is.Problem, is.Fix))
		}
	}
	if len(faults) > 0 {
		b.WriteString("\n## Faults to fix\n\n" + joinLines(faults) + "\n")
	}
	return b.String(), nil
}

// earlierPlanFile is the plan a seat starts from, beside the prompt that names it.
const earlierPlanFile = "earlier-plan.md"

func writeStageFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o600)
}

// Deliberate mode (RP5) asks the planner for a pre-mortem and tells the plan reviewer to check it.
const deliberatePlannerRules = "## Before you finish: how could this plan fail?\n\nAdd `premortem`: exactly three ways in which this plan could fail. Each is one string that names the cause, the effect and the task that prevents it.\n"

const deliberateReviewChecks = "Also check `premortem`: it holds three ways the plan could fail, and each names a cause, an effect and a task that prevents it. Report a hollow one as an issue on the requirement it would break.\n"
