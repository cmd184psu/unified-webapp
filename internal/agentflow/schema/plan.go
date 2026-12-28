package schema

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// PlanOut is the planner's final message: either what it needs settled about the requirements, or the
// plan. The planner lists the tasks and their files, and code builds the queue from them (F9).
type PlanOut struct {
	Questions []PlanQuestion `json:"questions,omitempty"`
	Approach  string         `json:"approach,omitempty"`
	Tasks     []PlanTask     `json:"tasks,omitempty"`
	// Tests names, for every requirement, the test that shows it is met (F12).
	Tests []PlanTest `json:"tests,omitempty"`
	// Premortem is the deliberate-mode addition (RP5).
	Premortem []string `json:"premortem,omitempty"`
}

// PlanQuestion is a conflict, an unclear line or a gap in the requirements, with wording that settles it.
type PlanQuestion struct {
	Kind    string             `json:"kind"`
	Problem string             `json:"problem"`
	Lines   []model.QuotedLine `json:"lines"`
	Changes []model.LineChange `json:"changes"`
}

// PlanTask is one piece of work. It carries no command: AF runs the checks itself.
type PlanTask struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Prompt       string   `json:"prompt"`
	FilesTouched []string `json:"files_touched"`
	DependsOn    []string `json:"depends_on,omitempty"`
	// WaitReason says why the task cannot start before the ones in DependsOn are done. Using their names is no reason (C7).
	WaitReason string `json:"wait_reason,omitempty"`
	// Uses are the tasks whose names this file uses. Nobody waits for them: the plan itself fixes the names (C6).
	Uses []string `json:"uses,omitempty"`
	// Cluster names the group of files that is tested and reviewed together (C9).
	Cluster string `json:"cluster,omitempty"`
	// Rename marks a task that only gives a name a new one, in every file that uses it. It is the one
	// kind of task that may write many files.
	Rename *PlanRename `json:"rename,omitempty"`
	// Acceptance is what must hold beyond the task's tests.
	Acceptance []string `json:"acceptance,omitempty"`
	Toolchains []string `json:"toolchains,omitempty"`
	// Reference is existing code that does a similar job.
	Reference string `json:"reference,omitempty"`
	// Kind is "research" for a task that answers a question with a note (N7); every other task leaves it out.
	Kind string `json:"kind,omitempty"`
	// Read are the folders and files outside the project that the task reads (T29).
	Read []string `json:"read,omitempty"`
}

// PlanRename is a name that changes everywhere.
type PlanRename struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// PlanTest ties a requirement to the task that delivers it and the test that shows it. CannotTest says
// why no test can show it; such a requirement is read by the final check instead (F13). Keeps says what stays as it is:
// only a test for that may pass before the work (S9).
type PlanTest struct {
	Requirement string `json:"requirement"`
	Task        string `json:"task"`
	File        string `json:"file,omitempty"`
	Name        string `json:"name,omitempty"`
	Shows       string `json:"shows,omitempty"`
	CannotTest  string `json:"cannot_test,omitempty"`
	Keeps       string `json:"keeps,omitempty"`
}

// PlanReviewOut is the plan reviewer's final message.
type PlanReviewOut struct {
	Summary   string         `json:"summary"`
	Issues    []PlanIssue    `json:"issues"`
	Questions []PlanQuestion `json:"questions"`
}

// PlanIssue is a fault in the plan. It quotes the requirement line the plan misses (F10).
type PlanIssue struct {
	Requirement string `json:"requirement"`
	Quote       string `json:"quote"`
	Problem     string `json:"problem"`
	Fix         string `json:"fix"`
}

// RewordOut is the planner's new wording after the owner answered in their own words.
type RewordOut struct {
	Changes []model.LineChange `json:"changes"`
}

// PremortemScenarios is how many failure scenarios a deliberate plan carries (RP5).
const PremortemScenarios = 3

// Validate checks every question, task and test that is there, and names every fault: the planner gets one
// chance to correct them. ParsePlan also wants the plan complete.
func (p *PlanOut) Validate() error {
	faults := []error{validateQuestions(p.Questions)}
	for i, t := range p.Tasks {
		faults = append(faults, t.validate(fmt.Sprintf("tasks[%d].", i)))
	}
	for i, t := range p.Tests {
		faults = append(faults, t.validate(fmt.Sprintf("tests[%d].", i)))
	}
	return errors.Join(faults...)
}

// complete wants questions, or a plan with an approach, tasks and tests.
func (p *PlanOut) complete() error {
	if len(p.Questions) > 0 {
		return nil
	}
	if err := nonEmpty("approach", p.Approach); err != nil {
		return err
	}
	if len(p.Tasks) == 0 {
		return bad("tasks", "needs at least one entry, or questions when the requirements must be settled first")
	}
	if len(p.Tests) == 0 {
		return bad("tests", "needs an entry for every requirement")
	}
	return nil
}

// deliberate wants the deliberate-mode addition (RP5): exactly three failure scenarios, none blank.
func (p *PlanOut) deliberate() error {
	if len(p.Questions) > 0 {
		return nil
	}
	if len(p.Premortem) != PremortemScenarios {
		return bad("premortem", "deliberate mode needs exactly %d failure scenarios (cause, effect, mitigation), got %d", PremortemScenarios, len(p.Premortem))
	}
	for i, s := range p.Premortem {
		if strings.TrimSpace(s) == "" {
			return bad(fmt.Sprintf("premortem[%d]", i), "is blank")
		}
	}
	return nil
}

func validateQuestions(qs []PlanQuestion) error {
	for i, q := range qs {
		f := fmt.Sprintf("questions[%d].", i)
		if err := oneOf(f+"kind", q.Kind, "conflict", "unclear", "missing"); err != nil {
			return err
		}
		if err := nonEmpty(f+"problem", q.Problem); err != nil {
			return err
		}
		if len(q.Lines) == 0 && q.Kind != "missing" {
			return bad(f+"lines", "needs the requirement lines it is about, copied word for word")
		}
		if err := validateChanges(f+"changes", q.Changes); err != nil {
			return err
		}
	}
	return nil
}

func validateChanges(field string, changes []model.LineChange) error {
	if len(changes) == 0 {
		return bad(field, "needs the new wording you propose, for at least one requirement")
	}
	for i, c := range changes {
		if err := nonEmpty(fmt.Sprintf("%s[%d].requirement", field, i), c.Requirement); err != nil {
			return err
		}
	}
	return nil
}

// verifyOnlyTitle matches a task title that only runs, checks or verifies tests, builds, lint or vet.
// AF does that for every task, and such a task changes no file, so it could never pass.
var verifyOnlyTitle = regexp.MustCompile(`(?i)^\s*(run|verify|confirm|check|ensure|validate|make sure)\s+(that\s+)?(all\s+|the\s+|every\s+)*(unit\s+|go\s+|existing\s+|integration\s+)*(tests?|builds?|lint|vet)(\s+(suite|passes?|pass|succeeds?|succeed|results?|runs?|clean|green|still))*\s*\.?\s*$`)

func (t PlanTask) validate(f string) error {
	if err := nonEmpty(f+"id", t.ID); err != nil {
		return err
	}
	if err := nonEmpty(f+"title", t.Title); err != nil {
		return err
	}
	if err := nonEmpty(f+"prompt", t.Prompt); err != nil {
		return err
	}
	if err := validateToolchains(f+"toolchains", t.Toolchains); err != nil {
		return err
	}
	if err := model.CheckCompiledVerification(t.Prompt, t.Acceptance, t.FilesTouched); err != nil {
		return bad(f+"acceptance", "%v", err)
	}
	if verifyOnlyTitle.MatchString(t.Title) {
		return bad(f+"title", "task %s %q only verifies tests or the build: that is automatic for every task, so drop it or fold it into a task that changes files", t.ID, t.Title)
	}
	return nil
}

func (t PlanTest) validate(f string) error {
	if err := nonEmpty(f+"requirement", t.Requirement); err != nil {
		return err
	}
	if err := nonEmpty(f+"task", t.Task); err != nil {
		return err
	}
	if t.CannotTest != "" {
		return nil
	}
	if t.File == "" || t.Name == "" {
		return bad(f+"name", "requirement %s needs the file and name of its test, or cannot_test with the reason", t.Requirement)
	}
	return nonEmpty(f+"shows", t.Shows)
}

// Validate checks the issues and questions. The verdict is not asked for: code reads it from them.
func (r *PlanReviewOut) Validate() error {
	for i, is := range r.Issues {
		f := fmt.Sprintf("issues[%d].", i)
		if err := nonEmpty(f+"requirement", is.Requirement); err != nil {
			return err
		}
		if err := nonEmpty(f+"quote", is.Quote); err != nil {
			return err
		}
		if err := nonEmpty(f+"problem", is.Problem); err != nil {
			return err
		}
	}
	return validateQuestions(r.Questions)
}

// Validate wants at least one change.
func (r *RewordOut) Validate() error { return validateChanges("changes", r.Changes) }
