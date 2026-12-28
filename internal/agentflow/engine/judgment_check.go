package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const (
	// judgeAttempts is how many of the last tries the planner is shown.
	judgeAttempts = 3
	// judgeStageText is how much of one stage's result it is shown, in bytes.
	judgeStageText = 6000
	// judgeStageLeast is how much of it is shown when there is little room.
	judgeStageLeast = 600
	// judgePromptMax is how long the whole text for the planner may get: a seat reads 40 KiB in one go, and the
	// project's rulings and closed folders come on top of it.
	judgePromptMax = 34 << 10
	// judgeDiffLeast is the shortest beginning of a change that is worth showing.
	judgeDiffLeast = 1 << 10
	// minQuote is the shortest quote that proves anything, in characters.
	minQuote = 8
)

// judgeEvidence is what the planner is shown about a failing task. A quote may come from any of it.
type judgeEvidence struct {
	task, requirement, attempts string
}

// judgeEvidence shows at most stageText bytes of each stage's result.
func (e *Engine) judgeEvidence(ctx context.Context, t model.Task, stageText int) (judgeEvidence, error) {
	def, err := json.Marshal(t.TaskDef)
	if err != nil {
		return judgeEvidence{}, err
	}
	atts, err := e.deps.Store.ListAttempts(ctx, t.ID)
	if err != nil {
		return judgeEvidence{}, err
	}
	var b strings.Builder
	for _, a := range atts[max(0, len(atts)-judgeAttempts):] {
		if err := e.writeAttempt(ctx, &b, a, stageText); err != nil {
			return judgeEvidence{}, err
		}
	}
	return judgeEvidence{task: string(def), requirement: e.frdSection(ctx, t), attempts: b.String()}, nil
}

func (e *Engine) writeAttempt(ctx context.Context, b *strings.Builder, a model.Attempt, stageText int) error {
	stages, err := e.deps.Store.ListAttemptStages(ctx, a.ID)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "### Try %d (%s): %s\n\n", a.N, a.WorkerModel, a.Outcome)
	for _, st := range stages {
		if len(st.Parsed) > 0 {
			fmt.Fprintf(b, "%s (%s):\n```json\n%s\n```\n\n", stageWords(st.Role), st.Outcome, clip(string(st.Parsed), stageText))
		}
	}
	return nil
}

func stageWords(role string) string {
	switch role {
	case "worker":
		return "The writer's report"
	case "reviewer":
		return "The work review"
	case "verify":
		return "The checks"
	}
	return role
}

// judgePrompt is what the planner is told about the task a judge stage names.
func (e *Engine) judgePrompt(ctx context.Context, st model.Stage) (string, error) {
	text, err := prompts.Load("judge")
	if err != nil {
		return "", err
	}
	j, err := e.judgmentOf(ctx, st)
	if err != nil {
		return "", err
	}
	ev, err := e.judgeEvidence(ctx, j.task, judgeStageText)
	if err != nil {
		return "", err
	}
	refs := referenceTrees(j.proj)
	if refs == "" {
		refs = "(none)"
	}
	refused, err := e.refusedAnswer(ctx, j, st)
	if err != nil {
		return "", err
	}
	// What the tries did gets two thirds of the room that is left, and the change the rest: the planner can read the files.
	room := judgePromptMax - len(text) - len(ev.task) - len(ev.requirement) - len(refs) - len(refused)
	for limit := judgeStageText / 2; len(ev.attempts) > room*2/3 && limit >= judgeStageLeast; limit /= 2 {
		if ev, err = e.judgeEvidence(ctx, j.task, limit); err != nil {
			return "", err
		}
	}
	fill := strings.NewReplacer("{{TASK}}", "```json\n"+ev.task+"\n```", "{{REQUIREMENT}}", ev.requirement, "{{ATTEMPTS}}", ev.attempts,
		"{{DIFF}}", e.judgeDiff(ctx, j, min(room-len(ev.attempts), maxRepairDiff)), "{{REFERENCES}}", refs, "{{REFUSED}}", refused)
	return fill.Replace(text), nil
}

// judgmentOf loads the task and attempt a judge stage is about.
func (e *Engine) judgmentOf(ctx context.Context, st model.Stage) (*judgment, error) {
	key, attempt := judgeTarget(st.PromptRef)
	s := e.deps.Store
	j := &judgment{}
	var err error
	if j.last, err = s.GetAttempt(ctx, attempt); err != nil {
		return nil, fmt.Errorf("judge stage %d, task %s: %w", st.ID, key, err)
	}
	if j.task, err = s.GetTask(ctx, j.last.Task); err != nil {
		return nil, err
	}
	if j.eff, err = s.GetEffort(ctx, st.Effort); err != nil {
		return nil, err
	}
	j.proj, err = s.GetProject(ctx, j.eff.Project)
	return j, err
}

func (e *Engine) judgeDiff(ctx context.Context, j *judgment, most int) string {
	const none = "(no change)"
	if most < judgeDiffLeast {
		return "(there is no room for it here: read the files the task names)"
	}
	d, err := e.taskDiff(ctx, j.proj, j.last, most)
	if err != nil || strings.TrimSpace(d) == "" {
		return none
	}
	return "```diff\n" + d + "\n```"
}

// refusedAnswer tells the planner what was wrong with its last answer to the same question.
func (e *Engine) refusedAnswer(ctx context.Context, j *judgment, st model.Stage) (string, error) {
	stages, err := e.deps.Store.ListEffortStages(ctx, st.Effort)
	if err != nil {
		return "", err
	}
	var refused error
	for _, prev := range judgeStages(stages, st.PromptRef) {
		if prev.ID >= st.ID || prev.Outcome != OutcomePass {
			continue
		}
		out, err := schema.Parse[schema.JudgeOut](prev.Parsed)
		if err != nil {
			continue
		}
		refused = e.checkJudgment(ctx, j, out)
	}
	if refused == nil {
		return "", nil
	}
	return "\n## Your last answer could not be used\n\n" + refused.Error() + "\n\nAnswer again, and put that right.\n", nil
}

// checkJudgment says what is wrong with an answer, or nothing when it stands up.
func (e *Engine) checkJudgment(ctx context.Context, j *judgment, out schema.JudgeOut) error {
	switch out.Decision {
	case judgeRewritten:
		if strings.TrimSpace(out.Prompt) == "" {
			return errors.New("a rewrite needs the whole new text of the task in prompt")
		}
		if j.task.ChecksOnBranch() {
			return errors.New("nobody writes for this task: use split, with one part for each file to correct")
		}
	case judgeSplit:
		if err := checkSplit(j.task, out); err != nil {
			return err
		}
	case judgeOverruled:
		if err := e.checkOverrule(ctx, j, out.Finding); err != nil {
			return err
		}
	}
	return e.checkQuotes(ctx, j, out.Quotes)
}

// checkSplit holds the parts to the task's own files.
func checkSplit(t model.Task, out schema.JudgeOut) error {
	if len(out.Tasks) == 0 {
		return errors.New("the split has no parts")
	}
	if onOneBranch(t) {
		if err := oneTaskForEachFile(t, out); err != nil {
			return err
		}
	}
	for i, part := range out.Tasks {
		if strings.TrimSpace(part.Title) == "" || strings.TrimSpace(part.Prompt) == "" || len(part.Acceptance) == 0 {
			return fmt.Errorf("part %d needs a title, a prompt and an acceptance", i+1)
		}
		if len(part.FilesTouched) == 0 {
			return fmt.Errorf("part %d names no file it may change", i+1)
		}
		for _, f := range part.FilesTouched {
			if !listsFile(t, path.Clean(strings.TrimSpace(f))) {
				return fmt.Errorf("part %d changes %s, which is not one of this task's files (%s)", i+1, f, strings.Join(t.FilesTouched, ", "))
			}
		}
	}
	return nil
}

// oneTaskForEachFile holds a split to one writer for each file (C3).
func oneTaskForEachFile(t model.Task, out schema.JudgeOut) error {
	defs := make([]model.TaskDef, len(out.Tasks))
	for i, part := range out.Tasks {
		defs[i] = model.TaskDef{Key: fmt.Sprintf("part %d", i+1), FilesTouched: part.FilesTouched}
	}
	if twice := model.FilesWithTwoTasks(defs); len(twice) > 0 {
		return errors.New(strings.Join(twice, " "))
	}
	if t.WritesOnBranch() && len(ownFilesOf(t.FilesTouched)) < 2 {
		return errors.New("this task writes one file, and a file is never split: use rewrite")
	}
	return nil
}

func ownFilesOf(files []string) []string {
	var out []string
	for _, f := range files {
		if isCodeFile(f) {
			out = append(out, f)
		}
	}
	return out
}

// checkOverrule holds an overruled finding to one the last review made.
func (e *Engine) checkOverrule(ctx context.Context, j *judgment, finding string) error {
	if strings.TrimSpace(finding) == "" {
		return errors.New("overruling needs the finding, copied into finding")
	}
	stages, err := e.deps.Store.ListAttemptStages(ctx, j.last.ID)
	if err != nil {
		return err
	}
	if len(stages) == 0 || stages[len(stages)-1].Role != "reviewer" {
		return errors.New("the last try failed a check, not the review, and a check cannot be overruled")
	}
	r, err := schema.Parse[schema.ReviewOut](stages[len(stages)-1].Parsed)
	if err != nil {
		return errors.New("the last review has no findings to overrule")
	}
	for _, is := range r.Issues {
		if strings.Contains(finding, is.Description) || wordOverlap(is.Description, finding) >= 0.5 {
			return nil
		}
	}
	return fmt.Errorf("the last review has no finding like %q", clip(finding, maxEntryDetail))
}

// checkQuotes looks every quote up.
func (e *Engine) checkQuotes(ctx context.Context, j *judgment, quotes []schema.Quote) error {
	ev, err := e.judgeEvidence(ctx, j.task, judgeStageText)
	if err != nil {
		return err
	}
	for _, q := range quotes {
		text, err := quotedText(ev, j, strings.TrimSpace(q.File))
		if err != nil {
			return err
		}
		want := plainText(q.Text)
		if len(want) < minQuote {
			return fmt.Errorf("the quote %q is too short to prove anything", q.Text)
		}
		if !strings.Contains(plainText(text), want) {
			return fmt.Errorf("%q is not in %s", clip(q.Text, maxEntryDetail), q.File)
		}
	}
	return nil
}

// quotedText is the text a quote claims to come from. The parts of the judge's page count as one: which of them a
// quote is from does not matter.
func quotedText(ev judgeEvidence, j *judgment, file string) (string, error) {
	switch file {
	case "task", "requirement", "attempts":
		return strings.Join([]string{ev.task, ev.requirement, ev.attempts}, "\n"), nil
	}
	full := filepath.Join(j.last.Worktree, file)
	if filepath.IsAbs(file) {
		full = filepath.Clean(file)
		if !strings.HasPrefix(full, filepath.Clean(j.last.Worktree)+"/") && !inReference(j.proj, full) {
			return "", fmt.Errorf("%s is outside the folders this task may read", file)
		}
	} else if !filepath.IsLocal(file) {
		return "", fmt.Errorf("%s is outside the project", file)
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", fmt.Errorf("there is no file %s", file)
	}
	return string(b), nil
}

// plainText lets a quote differ from its file in spacing and in how JSON writes quotes and line ends.
func plainText(s string) string {
	s = strings.NewReplacer(`\"`, `"`, `\n`, " ", `\t`, " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// referenceFolders are the read-only folders outside its copy that a project lets its tasks read.
func referenceFolders(p store.Project) []string {
	var out []string
	for _, m := range p.DockerMounts {
		parts := strings.Split(m, ":")
		if len(parts) == 2 || len(parts) > 2 && parts[2] != "rw" {
			out = append(out, parts[0])
		}
	}
	return out
}

func inReference(p store.Project, file string) bool {
	for _, dir := range referenceFolders(p) {
		if strings.HasPrefix(file, filepath.Clean(dir)+"/") {
			return true
		}
	}
	return false
}

func referenceTrees(p store.Project) string {
	var lines []string
	for _, dir := range referenceFolders(p) {
		lines = append(lines, "- `"+dir+"`")
	}
	return strings.Join(lines, "\n")
}
