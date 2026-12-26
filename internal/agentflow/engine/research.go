package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/research"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// A research task ends in a note (N1). The project's checks say nothing about a note, so AF checks something
// else: every claim has the right form, every place it cites exists (N9), and no code of a program is in it (N5).

const (
	checkClaims = "claims"
	checkCopied = "copied code"
	// evidenceFile keeps what stood at the cited places, in the folder of the verify stage. It never goes to git.
	evidenceFile = "evidence.md"
	// reviewedNote is the note as it was checked and reviewed. The marks are lowered from this copy, so doing it
	// again after a restart gives the same note.
	reviewedNote = "note.md"
)

// verifyNote checks the note of a research task and keeps the evidence for its reviewer.
func (e *Engine) verifyNote(ctx context.Context, c *chain, st model.Stage, set store.Settings, admin string, rep *verify.VerifyReport) error {
	note, err := os.ReadFile(notePath(c))
	if errors.Is(err, os.ErrNotExist) {
		rep.Checks = append(rep.Checks, verify.Check{Name: checkClaims, Details: []string{"there is no note at " + c.task.FilesTouched[0]}})
		return nil
	}
	if err != nil {
		return err
	}
	claims, problems := research.ReadNote(string(note))
	reader := e.placeReader(c, set)
	reader.Program = &toolReader{engine: e, chain: c, claims: claims, reader: reader, admin: admin,
		home: filepath.Join(e.StageDir(st.ID), "home"), timeout: set.VerifyTimeout}
	evidence, err := research.Gather(ctx, reader, claims)
	if err != nil {
		return err
	}
	problems = append(problems, evidence.Problems...)
	copied := copyProblems(string(note), evidence.Code)
	rep.Checks = append(rep.Checks,
		verify.Check{Name: checkClaims, Pass: len(problems) == 0, Details: problems},
		verify.Check{Name: checkCopied, Pass: len(copied) == 0, Details: copied})
	return saveForReview(e.StageDir(st.ID), note, evidence.Text)
}

// saveForReview keeps the note as it was checked and the evidence its reviewer gets.
func saveForReview(stageDir string, note []byte, evidence string) error {
	// Only a tool that ran has made this folder so far.
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stageDir, reviewedNote), note, 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stageDir, evidenceFile), []byte(evidence), 0o600)
}

// notePath is the note of a research task in its own copy of the project.
func notePath(c *chain) string {
	return filepath.Join(c.att.Worktree, filepath.FromSlash(c.task.FilesTouched[0]))
}

func copyProblems(note string, code []string) []string {
	line := research.Copied(note, code)
	if line == 0 {
		return nil
	}
	return []string{fmt.Sprintf("line %d starts a passage copied from the program. Say in your own words what it does; no code of the program may be in the note", line)}
}

// foldersToRead are the folders outside the project that a research task may read: those it lists, or all that the
// project allows when it lists none.
func foldersToRead(p store.Project, t model.Task) []string {
	if len(t.Read) > 0 {
		return t.Read
	}
	return p.Research.Read
}

// placeReader reads the places a task may read: its own copy of the project, the project's files that are not in git
// and are linked into it, and the folders outside.
func (e *Engine) placeReader(c *chain, set store.Settings) *research.Reader {
	folders := []string{c.att.Worktree}
	for _, name := range c.proj.LocalFiles {
		linked := filepath.Join(c.att.Worktree, filepath.FromSlash(name))
		if _, err := os.Stat(linked); err == nil {
			folders = append(folders, linked)
		}
	}
	return &research.Reader{
		Folders: append(folders, foldersToRead(c.proj, c.task)...),
		Around:  set.Tuned(store.TuneLinesAround), MostLines: set.Tuned(store.TuneLinesShown),
	}
}

// toolReader shows addresses with the project's own tools. It asks for all addresses of a program at once:
// starting a tool can take long.
type toolReader struct {
	engine  *Engine
	chain   *chain
	claims  []research.Claim
	reader  *research.Reader
	admin   string
	home    string
	timeout time.Duration
	answers map[string]map[string]string // by file, then by address
}

func (r *toolReader) ShowAddress(ctx context.Context, file, address string) (string, error) {
	if r.answers == nil {
		r.answers = map[string]map[string]string{}
	}
	if r.answers[file] == nil {
		answers, err := r.ask(ctx, file)
		if err != nil {
			return "", err
		}
		r.answers[file] = answers
	}
	if text := r.answers[file][address]; text != "" {
		return text, nil
	}
	return "", &research.NotThere{Why: fmt.Sprintf("the project's tools show nothing at %s of %s", address, filepath.Base(file))}
}

// ask runs the project's tools until one shows something of the file.
func (r *toolReader) ask(ctx context.Context, file string) (map[string]string, error) {
	addresses := r.reader.AddressesIn(r.claims, file)
	for _, tool := range r.chain.proj.Research.Tools {
		if strings.TrimSpace(tool.Show) == "" {
			continue
		}
		answers, err := r.show(ctx, tool, file, addresses)
		if err != nil {
			return nil, fmt.Errorf("research tool %s: %w", tool.Name, err)
		}
		if len(answers) > 0 {
			return answers, nil
		}
	}
	return map[string]string{}, nil
}

// show asks one tool about addresses. AF keeps only the start and the end of a very long output; then it asks for
// each half of the addresses again, so that none in the middle looks as if it did not exist.
func (r *toolReader) show(ctx context.Context, tool model.ResearchTool, file string, addresses []string) (map[string]string, error) {
	result, err := r.run(ctx, tool, file, strings.Join(addresses, " "))
	if err != nil {
		return nil, err
	}
	if !result.Truncated || len(addresses) < 2 {
		return research.Answers(result.Output), nil
	}
	half := len(addresses) / 2
	answers, err := r.show(ctx, tool, file, addresses[:half])
	if err != nil {
		return nil, err
	}
	rest, err := r.show(ctx, tool, file, addresses[half:])
	if err != nil {
		return nil, err
	}
	maps.Copy(answers, rest)
	return answers, nil
}

// run starts one tool in the sandbox of a check: it can read, and write only to its own scratch folder.
func (r *toolReader) run(ctx context.Context, tool model.ResearchTool, file, addresses string) (verify.CommandResult, error) {
	spec, err := r.engine.feedbackSpec(ctx, r.chain.proj, r.chain.att.Worktree, r.admin, r.home, nil)
	if err != nil {
		return verify.CommandResult{}, err
	}
	if spec.Env == nil {
		spec.Env = map[string]string{}
	}
	spec.Env["FILE"], spec.Env["ADDRESSES"] = file, addresses
	cfg := verify.FeedbackConfig{Spec: spec, Timeout: r.timeout}
	results, err := verify.RunFeedback(ctx, cfg, []verify.Argv{{"/bin/sh", "-c", tool.Show}})
	if err != nil {
		return verify.CommandResult{}, err
	}
	if results[0].Failed() {
		return verify.CommandResult{}, fmt.Errorf("it failed: %s", clip(strings.TrimSpace(results[0].Output), maxEntryDetail))
	}
	return results[0], nil
}

// roleTemplate is the text of a stage's role. A question has its own worker and its own review.
func (e *Engine) roleTemplate(ctx context.Context, st model.Stage, project string) (string, error) {
	if st.Attempt == 0 || st.Role != "worker" && st.Role != "reviewer" || isMergeReview(st) {
		return prompts.Load(st.Role)
	}
	att, err := e.deps.Store.GetAttempt(ctx, st.Attempt)
	if err != nil {
		return "", err
	}
	task, err := e.deps.Store.GetTask(ctx, att.Task)
	if err != nil {
		return "", err
	}
	if !task.IsResearch() {
		return prompts.Load(st.Role)
	}
	if st.Role == "reviewer" {
		return prompts.Load(prompts.NoteReviewer)
	}
	p, err := e.deps.Store.GetProject(ctx, project)
	if err != nil {
		return "", err
	}
	return fillPrompt(prompts.Researcher, map[string]string{"{{FOLDERS}}": listLines(foldersToRead(p, task)), "{{TOOLS}}": toolLines(p.Research.Tools)})
}

// addNoteParts gives the reviewer of a note the note itself and what stands at the places it cites.
func (e *Engine) addNoteParts(ctx context.Context, p *taskPrompt) error {
	stages, err := e.earlierStages(ctx, p.att, p.st.ID)
	if err != nil {
		return err
	}
	dir := e.checkedNote(stages)
	note, err := os.ReadFile(filepath.Join(dir, reviewedNote))
	if err != nil {
		return err
	}
	evidence, err := os.ReadFile(filepath.Join(dir, evidenceFile))
	if err != nil {
		return err
	}
	fmt.Fprintf(p, "\n## The note (%s)\n\n%s\n\n## Evidence\n\n%s", p.task.FilesTouched[0], numbered(string(note)), evidence)
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	others, err := otherNotes(filepath.Join(p.att.Worktree, filepath.FromSlash(p.task.FilesTouched[0])), string(note), set.Tuned(store.TuneOtherClaims))
	if err != nil || others == "" {
		return err
	}
	fmt.Fprintf(p, "\n\n## Other notes\n%s", others)
	return nil
}

// checkedNote is the folder of the newest check of the note among the stages of a try.
func (e *Engine) checkedNote(stages []model.Stage) string {
	for i := len(stages) - 1; i >= 0; i-- {
		if stages[i].Role == "verify" {
			return e.StageDir(stages[i].ID)
		}
	}
	return ""
}

func numbered(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for i := range lines {
		lines[i] = fmt.Sprintf("%d  %s", i+1, lines[i])
	}
	return strings.Join(lines, "\n")
}

// notJudged is written under a claim that no reviewer spoke about.
const notJudged = "Nobody judged this claim."

// markClaims writes the reviewers' lower marks into the note (N10). A claim no reviewer judged is not
// confirmed. The last claim comes first: a reason is a new line, and moves the lines below it. The folders that
// were read lose their full names, which only this computer knows.
func (e *Engine) markClaims(c *chain) error {
	b, err := os.ReadFile(filepath.Join(e.checkedNote(c.stages), reviewedNote))
	if err != nil {
		return err
	}
	note := string(b)
	judgments := claimJudgments(c.stages)
	claims, _ := research.ReadNote(note)
	for _, claim := range slices.Backward(claims) {
		judged := judgments[claim.Line]
		if len(judged) == 0 {
			judged = []schema.ClaimJudgment{{Mark: research.Partial, Why: notJudged}}
		}
		for _, j := range judged {
			note, _ = research.Lower(note, claim.Line, strings.ToLower(strings.TrimSpace(j.Mark)), j.Why)
		}
	}
	return os.WriteFile(notePath(c), []byte(research.ShortNames(note, foldersToRead(c.proj, c.task))), 0o644)
}

// claimJudgments collects what the reviewers of a try said, by the line of the claim.
func claimJudgments(stages []model.Stage) map[int][]schema.ClaimJudgment {
	out := map[int][]schema.ClaimJudgment{}
	for _, st := range stages {
		if st.Role != "reviewer" || st.Outcome != OutcomePass {
			continue
		}
		review, err := schema.Parse[schema.ReviewOut](st.Parsed)
		if err != nil {
			continue
		}
		for _, j := range review.Claims {
			out[j.Line] = append(out[j.Line], j)
		}
	}
	return out
}
