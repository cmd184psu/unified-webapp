package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// Issue is a defect reported by a reviewer, critic or architect.
type Issue struct {
	Description string `json:"description"`
	Severity    string `json:"severity"`
	File        string `json:"file,omitempty"`
	Line        int    `json:"line,omitempty"`
}

// WorkerOut is the worker's final message.
type WorkerOut struct {
	Summary      string   `json:"summary"`
	FilesChanged []string `json:"files_changed"`
	Learnings    []string `json:"learnings"`
	Blocked      string   `json:"blocked,omitempty"`
	// NoChangesReason is set when the files already satisfy the task, so the
	// worker changed nothing; it names the evidence.
	NoChangesReason string `json:"no_changes_reason,omitempty"`
	// NeedsFiles names files outside the task's files_touched that the worker could not finish
	// without (AF-13). The worker leaves them alone; the owner may allow them, and the task is
	// retried in the same worktree with them added to its list.
	NeedsFiles []NeededFile           `json:"needs_files,omitempty"`
	Regression *model.RegressionProof `json:"regression,omitempty"`
}

// NeededFile is one file a worker asks to be allowed to change, and why.
type NeededFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// ReviewOut is the task reviewer's final message.
type ReviewOut struct {
	Verdict      string  `json:"verdict"`
	Summary      string  `json:"summary"`
	Issues       []Issue `json:"issues"`
	RepairPrompt string  `json:"repair_prompt"`
	Blocked      string  `json:"blocked,omitempty"`
	// Claims judges each claim of a research note (N10). Every other review leaves it out.
	Claims []ClaimJudgment `json:"claims,omitempty"`
}

// ClaimJudgment says how sure one claim of a note is, by what stands at its places.
type ClaimJudgment struct {
	Line int    `json:"line"`
	Mark string `json:"mark"`
	Why  string `json:"why"`
}

func bad(field, format string, args ...any) error {
	return &ValidationError{Field: field, Msg: fmt.Sprintf(format, args...)}
}

func oneOf(field, got string, allowed ...string) error {
	for _, a := range allowed {
		if got == a {
			return nil
		}
	}
	return bad(field, "must be one of %v, got %q", allowed, got)
}

func nonEmpty(field, s string) error {
	if s == "" {
		return bad(field, "is required")
	}
	return nil
}

// validateToolchains rejects a toolchain agentflow cannot mount, so a
// misconfigured task fails at compile time with a reason instead of at its
// first verify command.
func validateToolchains(field string, names []string) error {
	seen := map[string]bool{}
	for i, n := range names {
		if !model.ValidToolchain(n) {
			return bad(fmt.Sprintf("%s[%d]", field, i), "unknown toolchain %q (known: %s)", n, strings.Join(model.Toolchains, ", "))
		}
		if seen[n] {
			return bad(field, "lists toolchain %q twice", n)
		}
		seen[n] = true
	}
	return nil
}

func nonEmptyList(field string, l []string) error {
	if len(l) == 0 {
		return bad(field, "needs at least one entry")
	}
	return nil
}

func validateIssues(field string, issues []Issue) error {
	for i, is := range issues {
		f := fmt.Sprintf("%s[%d]", field, i)
		if err := nonEmpty(f+".description", is.Description); err != nil {
			return err
		}
		if err := oneOf(f+".severity", is.Severity, "blocker", "major", "minor"); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks required fields.
func (w *WorkerOut) Validate() error {
	if err := nonEmpty("summary", w.Summary); err != nil {
		return err
	}
	if w.Regression != nil {
		if err := w.Regression.Validate(); err != nil {
			return bad("regression", "%v", err)
		}
	}
	for i, f := range w.NeedsFiles {
		p := strings.TrimSpace(f.Path)
		if p == "" || strings.HasPrefix(p, "/") || p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, "/../") {
			return bad(fmt.Sprintf("needs_files[%d].path", i), "must be a path relative to the repository root, got %q", f.Path)
		}
		if err := nonEmpty(fmt.Sprintf("needs_files[%d].reason", i), f.Reason); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks the verdict enum, required fields and issues. A blocked
// review (Blocked != "") judged nothing, so its verdict must be empty rather
// than an invented one; summary is still required.
func (r *ReviewOut) Validate() error {
	if err := nonEmpty("summary", r.Summary); err != nil {
		return err
	}
	if r.Blocked != "" {
		if r.Verdict != "" {
			return bad("verdict", "must be empty when blocked is set, got %q", r.Verdict)
		}
		return validateIssues("issues", r.Issues)
	}
	if err := oneOf("verdict", r.Verdict, "pass", "repair"); err != nil {
		return err
	}
	if err := validateIssues("issues", r.Issues); err != nil {
		return err
	}
	if r.Verdict == "repair" {
		return nonEmpty("repair_prompt", r.RepairPrompt)
	}
	return nil
}

// Gap is one requirement the finished work does not meet, found by the
// acceptance check (H31).
type Gap struct {
	Requirement string   `json:"requirement"`
	Evidence    string   `json:"evidence"`
	Problem     string   `json:"problem"`
	Fix         string   `json:"fix"`
	Files       []string `json:"files,omitempty"`
}

// AcceptanceOut is the acceptance reviewer's final message.
type AcceptanceOut struct {
	Verdict string `json:"verdict"`
	Summary string `json:"summary,omitempty"`
	Gaps    []Gap  `json:"gaps"`
}

// Validate checks the verdict enum, and that "gaps" names at least one gap and
// each gap says which requirement, where the evidence is, what is wrong and
// what to change.
func (a *AcceptanceOut) Validate() error {
	if err := oneOf("verdict", a.Verdict, "pass", "gaps"); err != nil {
		return err
	}
	if a.Verdict == "gaps" && len(a.Gaps) == 0 {
		return bad("gaps", "needs at least one entry when the verdict is gaps")
	}
	for i, g := range a.Gaps {
		f := fmt.Sprintf("gaps[%d].", i)
		for _, req := range []struct{ name, val string }{
			{"requirement", g.Requirement}, {"evidence", g.Evidence}, {"problem", g.Problem}, {"fix", g.Fix},
		} {
			if err := nonEmpty(f+req.name, req.val); err != nil {
				return err
			}
		}
	}
	return nil
}

// MergerOut is the merger's final message after resolving a conflicted merge
// (AF-18). Notes name any incoming change the merger intentionally dropped and
// why; the engine's no-loss check reads them.
type MergerOut struct {
	Summary string   `json:"summary"`
	Files   []string `json:"files,omitempty"`
	Notes   []string `json:"notes,omitempty"`
	// Blocked is set when both sides cannot hold: the merger stops and says why.
	Blocked string `json:"blocked,omitempty"`
}

func (m *MergerOut) Validate() error {
	if err := nonEmpty("summary", m.Summary); err != nil {
		return err
	}
	if m.Blocked != "" && len(m.Notes) == 0 {
		return bad("notes", "a blocked merger must name what cannot hold")
	}
	return nil
}

// JudgeOut is the planner's answer about a task that keeps failing (T5): one of three, with the lines
// it relies on. The engine checks the lines and applies the answer.
type JudgeOut struct {
	// Decision is rewrite, split or overrule.
	Decision string  `json:"decision"`
	Reason   string  `json:"reason"`
	Quotes   []Quote `json:"quotes"`
	// Prompt is the task's new text (rewrite).
	Prompt string `json:"prompt,omitempty"`
	// Finding is the review finding that does not count for this task (overrule).
	Finding string `json:"finding,omitempty"`
	// Tasks are the parts, done one after another before what is left of the task (split).
	Tasks []SplitPart `json:"tasks,omitempty"`
}

// SplitPart is one part of a task that was split.
type SplitPart struct {
	Title        string   `json:"title"`
	Prompt       string   `json:"prompt"`
	Acceptance   []string `json:"acceptance"`
	FilesTouched []string `json:"files_touched"`
}

// Quote is text copied word for word from a file, or from the part of the prompt File names.
type Quote struct {
	File string `json:"file"`
	Text string `json:"text"`
}

func (j *JudgeOut) Validate() error {
	if err := oneOf("decision", j.Decision, "rewrite", "split", "overrule"); err != nil {
		return err
	}
	if err := nonEmpty("reason", j.Reason); err != nil {
		return err
	}
	if len(j.Quotes) == 0 {
		return bad("quotes", "at least one is needed")
	}
	return nil // what each decision needs with it is the engine's to check, with the task at hand
}

// CoordinatorOut is the coordinator's final message for one run (AF-19): what it
// found and the changes it wants made. The engine applies the actions it is
// allowed to make and turns any it may not into an item for the owner; a stage
// itself makes no change.
type CoordinatorOut struct {
	// Summary is what the run saw and did, in one or two sentences.
	Summary string `json:"summary"`
	// Actions are the changes to apply, in the order to apply them.
	Actions []CoordinatorAction `json:"actions,omitempty"`
	// Questions are decisions the coordinator may not make (AF-19 item 6).
	Questions []CoordinatorQuestion `json:"questions,omitempty"`
}

// CoordinatorAction is one change the coordinator asks the engine to make.
type CoordinatorAction struct {
	// Kind is allow_files, retry, note, park, unpark, approve_queue or
	// override for one it may make; approve_frd, merge, promote, delete,
	// set_settings, set_candidates or restart_service is refused.
	Kind string `json:"kind"`
	// Project is the project slug and Task the task key, for a task action.
	Project string `json:"project,omitempty"`
	Task    string `json:"task,omitempty"`
	// Effort is the effort id, for an effort action (park, unpark,
	// approve_queue).
	Effort int64 `json:"effort,omitempty"`
	// Files are the paths to allow (allow_files), repo-relative.
	Files []string `json:"files,omitempty"`
	// Clean removes the task's worktree before the retry (retry).
	Clean bool `json:"clean,omitempty"`
	// Note is the text appended to the task's prompt (note).
	Note string `json:"note,omitempty"`
	// Reason says why, in the words the event log and the owner read.
	Reason string `json:"reason"`
	// Action is the chosen override action for a task with undelivered work and
	// dependents: deliver, skip or cancel. Empty means a plain override.
	Action string `json:"action,omitempty"`
}

// CoordinatorQuestion is a decision that stays with the owner.
type CoordinatorQuestion struct {
	Question string `json:"question"`
	// Options are the answers it may choose from.
	Options []string `json:"options,omitempty"`
	// Recommendation is the coordinator's own pick, if it has one.
	Recommendation string `json:"recommendation,omitempty"`
	// Project, Effort and Task name the exact task the question is about: the
	// project slug, the effort id and the task key in that effort. They are
	// optional, but a question that sets one of them sets all three; an
	// incomplete or unresolvable reference is never an error and never hides the
	// question, it just leaves the question to the owner like a legacy one.
	Project string `json:"project,omitempty"`
	Effort  int64  `json:"effort,omitempty"`
	Task    string `json:"task,omitempty"`
}

// UnmarshalJSON keeps the question visible when only its optional task
// reference is ill-typed. It still rejects unknown fields and invalid text,
// options, or recommendation values.
func (q *CoordinatorQuestion) UnmarshalJSON(data []byte) error {
	type question CoordinatorQuestion
	var value question
	wire := struct {
		*question
		Project json.RawMessage `json:"project"`
		Effort  json.RawMessage `json:"effort"`
		Task    json.RawMessage `json:"task"`
	}{question: &value}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return err
	}
	// Malformed or incomplete references are treated as unlinked questions.
	var project, task string
	var effort int64
	if json.Unmarshal(wire.Project, &project) == nil &&
		json.Unmarshal(wire.Effort, &effort) == nil &&
		json.Unmarshal(wire.Task, &task) == nil {
		value.Project, value.Effort, value.Task = project, effort, task
	}
	*q = CoordinatorQuestion(value)
	return nil
}

// Ref reports whether q names an exact task (project, effort and task key).
func (q CoordinatorQuestion) Ref() bool {
	return q.Project != "" && q.Effort > 0 && q.Task != ""
}

// Label is the question text. A question that names its task carries the exact
// identity too, so two questions about the same task key in different efforts
// stay apart in the attention list.
func (q CoordinatorQuestion) Label() string {
	if !q.Ref() {
		return q.Question
	}
	return fmt.Sprintf("%s (task %s in %s effort %d)", q.Question, q.Task, q.Project, q.Effort)
}

// coordinatorKinds are the actions the engine applies for the coordinator.
var coordinatorKinds = []string{"allow_files", "retry", "note", "park", "unpark", "approve_queue", "override"}

// coordinatorRefused are the actions the coordinator may never make: they stay
// with the owner (AF-19 item 4). A run may still name one, and the engine turns
// it into an item for the owner rather than making it.
var coordinatorRefused = []string{"approve_frd", "merge", "promote", "delete", "set_settings", "set_candidates", "restart_service"}

// CoordinatorAllowed reports whether the engine may apply actions of a kind.
func CoordinatorAllowed(kind string) bool {
	for _, k := range coordinatorKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// CoordinatorForbidden reports whether a kind is one only the owner may take.
func CoordinatorForbidden(kind string) bool {
	for _, k := range coordinatorRefused {
		if k == kind {
			return true
		}
	}
	return false
}

func (c *CoordinatorOut) Validate() error {
	if err := nonEmpty("summary", c.Summary); err != nil {
		return err
	}
	if len(c.Actions) > 100 {
		return bad("actions", "at most 100 actions per run")
	}
	for i, a := range c.Actions {
		if a.Kind == "" {
			return bad(fmt.Sprintf("actions[%d].kind", i), "is required")
		}
		if !CoordinatorAllowed(a.Kind) && !CoordinatorForbidden(a.Kind) {
			return bad(fmt.Sprintf("actions[%d].kind", i), "must be one of %v (or a refused kind: %v), got %q", coordinatorKinds, coordinatorRefused, a.Kind)
		}
		if err := nonEmpty(fmt.Sprintf("actions[%d].reason", i), a.Reason); err != nil {
			return err
		}
		switch a.Kind {
		case "allow_files":
			if len(a.Files) == 0 {
				return bad(fmt.Sprintf("actions[%d].files", i), "allow_files needs at least one file")
			}
		case "note":
			if err := nonEmpty(fmt.Sprintf("actions[%d].note", i), a.Note); err != nil {
				return err
			}
		case "park", "unpark", "approve_queue":
			if a.Effort == 0 {
				return bad(fmt.Sprintf("actions[%d].effort", i), "%s needs an effort", a.Kind)
			}
		}
		if a.Kind == "allow_files" || a.Kind == "retry" || a.Kind == "override" {
			if a.Project == "" || a.Task == "" {
				return bad(fmt.Sprintf("actions[%d]", i), "%s needs a project and a task key", a.Kind)
			}
		}
	}
	for i, q := range c.Questions {
		if err := nonEmpty(fmt.Sprintf("questions[%d].question", i), q.Question); err != nil {
			return err
		}
	}
	return nil
}
