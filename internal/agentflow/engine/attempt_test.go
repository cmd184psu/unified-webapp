package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/taskmaster/worker"
)

// git runs git in dir for a test with no user or system configuration.
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=u", "-c", "user.email=u@example.com", "-C", dir}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimRight(string(out), "\n")
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// chainRun is a real taskmaster, store, git service and a project over a temp
// repository, with workers and reviewers scripted on the fake runner.
type chainRun struct {
	*harness
	repo   string
	slug   string
	effort int64
	tasks  []model.Task
}

// newChainRun registers a project over a fresh repository holding README and
// check.sh, approves the queue and starts the engine (not the run).
func newChainRun(t *testing.T, feedback []string, defs []model.TaskDef) *chainRun {
	t.Helper()
	worker.SetPollIntervalForTest(20 * time.Millisecond)
	t.Cleanup(func() { worker.SetPollIntervalForTest(5 * time.Second) })
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "readme\n")
	writeFile(t, filepath.Join(repo, "check.sh"), "if [ -e a.txt ] && [ -e b.txt ]; then echo 'both a.txt and b.txt exist'; exit 1; fi\n")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "initial")

	h := newHarness(t)
	dataDir := t.TempDir()
	git, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = git, dataDir }
	h.start()
	t.Cleanup(h.eng.Close)
	h.addBackend("gpu", 2, false, false, "m1", "m2")
	h.candidates("global", "", "worker", "gpu/m1")
	h.candidates("global", "", "reviewer", "gpu/m2")

	ctx := context.Background()
	slug := "proj"
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any", FeedbackCmds: feedback}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", slug, "e", false)
	if err != nil {
		t.Fatal(err)
	}
	q, err := h.st.SaveQueue(ctx, "t", ef.ID, defs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	tasks, err := h.st.ListTasks(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &chainRun{harness: h, repo: repo, slug: slug, effort: ef.ID, tasks: tasks}
}

// run starts the engine and the project's run (no args), or runs one fixture stage.
func (c *chainRun) run(args ...fixture) model.Stage {
	if len(args) == 0 {
		c.t.Helper()
		ctx := context.Background()
		if err := c.eng.Start(ctx); err != nil {
			c.t.Fatal(err)
		}
		if err := c.eng.Runs().Start(ctx, "t", c.slug); err != nil {
			c.t.Fatal(err)
		}
		return model.Stage{}
	}
	return c.harness.run(args[0])
}

// script queues n workers that each write <task>.txt in their worktree and n
// reviewers with verdict.
func (c *chainRun) script(n int, review string, edit func(t *testing.T, r runner.Request) error) {
	for i := 0; i < n; i++ {
		c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
			name := filepath.Base(r.Workdir)
			if edit != nil {
				if err := edit(c.t, r); err != nil {
					return err
				}
			}
			return os.WriteFile(filepath.Join(r.Workdir, name+".txt"), []byte("work of "+name+"\n"), 0o644)
		}})
		c.fake.Script("reviewer", runner.Step{Reply: review})
	}
}

func (c *chainRun) attempts(task int) []model.Attempt {
	c.t.Helper()
	as, err := c.st.ListAttempts(context.Background(), c.tasks[task].ID)
	if err != nil {
		c.t.Fatal(err)
	}
	return as
}

func chainDefs() []model.TaskDef {
	return []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}},
		{Key: "T2", Phase: "P", Title: "second", Prompt: "do", Acceptance: []string{"ok"}, DependsOn: []string{"T1"}},
		{Key: "T3", Phase: "P", Title: "third", Prompt: "do", Acceptance: []string{"ok"}},
	}
}

// AC-PX1, AC-ST2, AT1, V5, GIT3, ST4, AT8, GIT4: three tasks (T2 needs T1) run
// work, verify, review, commit and merge against a repository with a dirty
// main tree. The user's branch, tree and index come out byte-identical, the
// project repo shows nothing new, agentflow/<effort> holds all three tasks,
// every worktree is gone and the effort is complete.
func TestC6_HappyPathLeavesTheUserTreeUntouched(t *testing.T) {
	c := newChainRun(t, nil, chainDefs())
	writeFile(t, filepath.Join(c.repo, "README"), "readme, edited and uncommitted\n")
	writeFile(t, filepath.Join(c.repo, "scratch.txt"), "untracked\n")
	writeFile(t, filepath.Join(c.repo, "staged.txt"), "staged\n")
	gitT(t, c.repo, "add", "staged.txt")
	snapshot := func() string {
		var b strings.Builder
		for _, args := range [][]string{
			{"rev-parse", "HEAD"}, {"symbolic-ref", "HEAD"}, {"status", "--porcelain=v1", "-uall"},
			{"diff", "HEAD"}, {"ls-files", "--stage"}, {"stash", "list"}, {"rev-parse", "refs/heads/main"},
		} {
			b.WriteString(gitT(t, c.repo, args...) + "\n--\n")
		}
		for _, f := range []string{"README", "scratch.txt", "staged.txt"} {
			data, err := os.ReadFile(filepath.Join(c.repo, f))
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString(string(data) + "\n--\n")
		}
		return b.String()
	}
	before := snapshot()

	c.script(3, reviewPass, func(t *testing.T, r runner.Request) error {
		if filepath.Base(r.Workdir) == "T2" {
			if _, err := os.Stat(filepath.Join(r.Workdir, "T1.txt")); err != nil {
				return fmt.Errorf("T2 was forked before T1 was merged: %w", err)
			}
		}
		return nil
	})
	c.run()
	waitFor(t, "effort complete", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})

	if after := snapshot(); after != before {
		t.Fatalf("user repo changed (AC-PX1/AC-ST2):\n--- before\n%s\n--- after\n%s", before, after)
	}
	ef, _ := c.st.GetEffort(context.Background(), c.effort)
	if ef.IntegrationBranch != "af/"+effortName(c.effort) {
		t.Fatalf("integration branch = %q", ef.IntegrationBranch)
	}
	files := gitT(t, c.repo, "ls-tree", "-r", "--name-only", ef.IntegrationBranch)
	for _, f := range []string{"T1.txt", "T2.txt", "T3.txt", "README", "check.sh"} {
		if !strings.Contains(files, f) {
			t.Fatalf("%s missing from %s:\n%s", f, ef.IntegrationBranch, files)
		}
	}
	if got := gitT(t, c.repo, "show", ef.IntegrationBranch+":README"); got != "readme" {
		t.Fatalf("integration README = %q: the dirty user tree leaked into the branch", got)
	}
	log := gitT(t, c.repo, "log", "--format=%an <%ae>%n%B", ef.IntegrationBranch)
	for _, want := range []string{"agentflow <noreply@agentflow.local>", "Agentflow-Task: T1", "Agentflow-Task: T3", "Agentflow-Attempt: 1"} {
		if !strings.Contains(log, want) {
			t.Fatalf("commit log lacks %q:\n%s", want, log)
		}
	}
	// Every branch other than main is agentflow's integration branch: task
	// branches were deleted with their worktrees.
	if heads := gitT(t, c.repo, "for-each-ref", "--format=%(refname:short)", "refs/heads"); heads != "af/"+effortName(c.effort)+"\nmain" {
		t.Fatalf("branches = %q", heads)
	}
	if wts := gitT(t, c.repo, "worktree", "list", "--porcelain"); strings.Count(wts, "worktree ") != 1 {
		t.Fatalf("worktrees remain:\n%s", wts)
	}
	if left, _ := os.ReadDir(filepath.Join(c.deps().DataDir, "worktrees", c.slug, effortName(c.effort))); len(left) != 0 {
		t.Fatalf("worktree dirs remain: %v", left)
	}

	for i := range c.tasks {
		as := c.attempts(i)
		if len(as) != 1 || as[0].Outcome != model.OutcomePassed || as[0].ReviewerModel != "m2" || as[0].WorkerModel != "m1" {
			t.Fatalf("task %d attempts = %+v", i, as)
		}
	}
	if t1, t2 := c.attempts(0)[0], c.attempts(1)[0]; t2.Started < t1.Finished {
		t.Fatalf("T2 started (%d) before T1 passed (%d)", t2.Started, t1.Finished)
	}
	if n := len(c.fake.CallsFor("worker")) + len(c.fake.CallsFor("reviewer")); n != 6 {
		t.Fatalf("runner calls = %d, want 6", n)
	}
	rev := c.fake.CallsFor("reviewer")[0].Prompt
	if !strings.Contains(rev, "Verify report") || !strings.Contains(rev, "Verification passed") {
		t.Fatalf("reviewer prompt lacks the VerifyReport:\n%s", rev)
	}
	commit, _, err := c.st.LatestBaseline(context.Background(), c.effort)
	if err != nil || commit != gitT(t, c.repo, "rev-parse", ef.IntegrationBranch) {
		t.Fatalf("baseline commit = %q (%v), want the integration tip", commit, err)
	}
	cmds, err := c.eng.PushInstructions(context.Background(), c.effort)
	if err != nil || !strings.Contains(strings.Join(cmds, "\n"), "git merge --no-ff 'af/") {
		t.Fatalf("push instructions = %v (%v)", cmds, err)
	}
	// A completed effort leaves nothing to run: the project reads stopped, in
	// memory and on the effort.
	waitFor(t, "run state stopped after completion", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.RunState == model.RunStopped && c.eng.Runs().State(c.slug) == model.RunStopped
	})
}

// V6, AT1: a verify failure (the worker changed nothing) closes the attempt as
// failed, never calls the reviewer, never merges, and keeps the worktree for
// the repair attempt (PX2).
func TestC6_VerifyFailureNeverCallsTheReviewer(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Reply: workerOK})
	c.run()
	waitFor(t, "attempt failed", func() bool {
		as := c.attempts(0)
		return len(as) > 0 && as[0].Outcome == model.OutcomeFailed
	})
	if n := len(c.fake.CallsFor("reviewer")); n != 0 {
		t.Fatalf("reviewer calls = %d, want 0", n)
	}
	stages, err := c.st.ListAttemptStages(context.Background(), c.attempts(0)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 2 || stages[1].Role != "verify" || stages[1].Outcome != OutcomeRepair || !strings.Contains(stages[1].RawOutput, "no_changes") {
		t.Fatalf("stages = %+v", stages)
	}
	if _, err := os.Stat(c.attempts(0)[0].Worktree); err != nil {
		t.Fatalf("worktree of a failed attempt must stay for the repair: %v", err)
	}
	if ef, _ := c.st.GetEffort(context.Background(), c.effort); ef.Status == model.EffortComplete {
		t.Fatal("effort completed without a passed task")
	}
}

// PX3, V5: both tasks pass verify in their own worktrees, but together they
// break a feedback command that was green at the baseline. The second merge's
// post-merge verify fails, the integration branch is reset to its pre-merge
// commit with a clean worktree, and that attempt ends failed for repair.
func TestC6_PostMergeVerifyFailureResetsTheIntegrationBranch(t *testing.T) {
	defs := []model.TaskDef{
		{Key: "a", Phase: "P", Title: "a", Prompt: "do", Acceptance: []string{"ok"}},
		{Key: "b", Phase: "P", Title: "b", Prompt: "do", Acceptance: []string{"ok"}},
	}
	c := newChainRun(t, []string{"sh check.sh"}, defs)
	c.script(2, reviewPass, nil)
	c.run()
	finished := func() int {
		n := 0
		for i := range c.tasks {
			for _, a := range c.attempts(i) {
				if a.Outcome != "" {
					n++
				}
			}
		}
		return n
	}
	waitFor(t, "both attempts finished", func() bool { return finished() == 2 })

	var passed, failed int
	for i := range c.tasks {
		switch c.attempts(i)[0].Outcome {
		case model.OutcomePassed:
			passed++
		case model.OutcomeFailed:
			failed++
		}
	}
	if passed != 1 || failed != 1 {
		t.Fatalf("passed=%d failed=%d, want 1 and 1", passed, failed)
	}
	ef, _ := c.st.GetEffort(context.Background(), c.effort)
	if ef.Status == model.EffortComplete {
		t.Fatal("effort completed with a failed task")
	}
	files := gitT(t, c.repo, "ls-tree", "-r", "--name-only", ef.IntegrationBranch)
	if strings.Contains(files, "a.txt") == strings.Contains(files, "b.txt") {
		t.Fatalf("integration branch must hold exactly one of a.txt and b.txt:\n%s", files)
	}
	intWT := filepath.Join(c.deps().DataDir, "worktrees", c.slug, effortName(c.effort), "_integration")
	if st := gitT(t, intWT, "status", "--porcelain"); st != "" {
		t.Fatalf("integration worktree is dirty after the reset:\n%s", st)
	}
	if head, tip := gitT(t, intWT, "rev-parse", "HEAD"), gitT(t, c.repo, "rev-parse", ef.IntegrationBranch); head != tip {
		t.Fatalf("integration worktree HEAD %s != branch tip %s", head, tip)
	}
	var mergeStage model.Stage
	for i := range c.tasks {
		stages, _ := c.st.ListAttemptStages(context.Background(), c.attempts(i)[0].ID)
		if last := stages[len(stages)-1]; last.Role == "merge" && last.Outcome == OutcomeRepair {
			mergeStage = last
		}
	}
	var m mergeReport
	if err := json.Unmarshal(mergeStage.Parsed, &m); err != nil || m.Kind != "verify" || m.Report == nil || len(m.Report.NewFailures) == 0 {
		t.Fatalf("failed merge stage = %+v (%v)", mergeStage, err)
	}
}

func (h *harness) deps() Deps { return h.eng.deps }

// The reviewer must be handed the evidence: the task JSON filled in, the
// worker's log, and the content of the touched files (FILES), so a model with
// weak tool use does not have to open files to judge them. A missing file is
// marked so it is not guessed at.
func TestReviewerPromptCarriesTheFiles(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"},
		FilesTouched: []string{"T1.txt", "absent.go", "../escape"}}}
	c := newChainRun(t, nil, defs)
	c.script(1, reviewPass, nil)
	c.run()
	waitFor(t, "reviewer called", func() bool { return len(c.fake.CallsFor("reviewer")) > 0 })
	raw, err := os.ReadFile(c.fake.CallsFor("reviewer")[0].Request.PromptPath)
	if err != nil {
		t.Fatal(err)
	}
	p := string(raw)
	for _, want := range []string{"## FILES", "### T1.txt", "work of T1", "MISSING", "### absent.go", `"key":"T1"`} {
		if !strings.Contains(p, want) {
			t.Errorf("reviewer prompt lacks %q", want)
		}
	}
	if strings.Contains(p, "{{TASK_JSON}}") || strings.Contains(p, "### ../escape") {
		t.Errorf("reviewer prompt has an unfilled placeholder or an escaped path:\n%s", p)
	}
}

// A seat reads the files itself: its prompt names them by full path and pastes none.
func TestReviewFilesAreListedForASeat(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"},
		FilesTouched: []string{"T1.txt", "absent.go"}}}
	c := newChainRun(t, nil, defs)
	c.script(1, reviewPass, nil)
	c.run()
	waitFor(t, "reviewer called", func() bool { return len(c.fake.CallsFor("reviewer")) > 0 })
	att := c.attempts(0)[0]
	got := c.eng.reviewFiles(context.Background(), att, c.tasks[0], true)
	for _, want := range []string{"- " + filepath.Join(att.Worktree, "T1.txt"), "### absent.go", "MISSING"} {
		if !strings.Contains(got, want) {
			t.Errorf("seat FILES section lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "work of T1") {
		t.Errorf("seat FILES section pastes file content:\n%s", got)
	}
}

// A reviewer of a task that depends on another is shown that task's files as
// context: a test calling code defined there must not look like it calls
// something missing.
func TestReviewerPromptCarriesTheDependencyFiles(t *testing.T) {
	defs := []model.TaskDef{
		{Key: "A", Phase: "P", Title: "impl", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"A.txt"}},
		{Key: "B", Phase: "P", Title: "tests", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"B.txt"}, DependsOn: []string{"A"}},
	}
	c := newChainRun(t, nil, defs)
	c.script(2, reviewPass, nil)
	c.run()
	waitFor(t, "both reviewed", func() bool { return len(c.fake.CallsFor("reviewer")) >= 2 })
	var forB string
	for _, call := range c.fake.CallsFor("reviewer") {
		raw, err := os.ReadFile(call.Request.PromptPath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "## Task: tests") {
			forB = string(raw)
		}
	}
	if !strings.Contains(forB, "### B.txt") || !strings.Contains(forB, "Files of the tasks this task depends on") || !strings.Contains(forB, "### A.txt") {
		t.Fatalf("reviewer prompt for the dependent task lacks the dependency's file:\n%s", forB)
	}
}

// Removing a task's work keeps a worktree that holds uncommitted files: the
// call succeeds (a finishing or abandoning flow is not wedged), the files and the
// worktree are left alone for the owner, and once the work is committed the same
// call cleans everything up.
func TestLifecycle_RemoveTaskWorkKeepsUncommittedFiles(t *testing.T) {
	c := newChainRun(t, nil, chainDefs())
	ctx := context.Background()
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	task := c.tasks[0]
	g := c.eng.deps.Git
	head, err := g.Head(ctx, c.repo)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := g.AddTaskWorktree(ctx, c.repo, c.slug, effortName(c.effort), taskName(task), head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(wt.Path, "unfinished.txt")
	writeFile(t, stray, "half done\n")

	if err := c.eng.removeTaskWork(ctx, proj, ef, task); err != nil {
		t.Fatalf("removeTaskWork must not fail on uncommitted work: %v", err)
	}
	if b, err := os.ReadFile(stray); err != nil || string(b) != "half done\n" {
		t.Fatalf("uncommitted file was destroyed: %v %q", err, b)
	}
	if !strings.Contains(gitT(t, c.repo, "worktree", "list", "--porcelain"), "af-task") {
		t.Fatal("the worktree should still be registered")
	}

	if _, err := g.CommitAll(ctx, c.repo, wt.Path, "finish", gitsvc.Trailers{Task: taskName(task), Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.removeTaskWork(ctx, proj, ef, task); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt.Path); !os.IsNotExist(err) {
		t.Fatalf("a committed task's worktree should be gone: %v", err)
	}
}

func runCritiqueScenario(t *testing.T, big bool) {
	t.Helper()
	worker.SetPollIntervalForTest(20 * time.Millisecond)
	t.Cleanup(func() { worker.SetPollIntervalForTest(5 * time.Second) })
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "README"), []byte("readme\n"), 0o644)
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "initial")

	h := newHarness(t)
	dataDir := t.TempDir()
	git, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = git, dataDir }
	h.start()
	t.Cleanup(h.eng.Close)
	h.addBackend("gpu", 2, false, false, "m1", "m2")
	h.addBackend("cpu", 1, false, false, "n1")
	h.candidates("global", "", "worker", "gpu/m1")
	h.candidates("global", "", "reviewer", "gpu/m2")
	h.candidates("global", "", "critique", "cpu/n1")

	ctx := context.Background()
	slug := "proj"
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", slug, "e", false)
	if err != nil {
		t.Fatal(err)
	}
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"T1.txt"}}}
	q, err := h.st.SaveQueue(ctx, "t", ef.ID, defs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}

	if big {
		h.fake.Script("worker", runner.Step{Reply: `{"summary":"done","files_changed":["T1.txt"],"learnings":[]}`, Edit: func(r runner.Request) error {
			f, _ := os.Create(filepath.Join(r.Workdir, "T1.txt"))
			for i := 0; i < 50; i++ {
				f.WriteString("line\n")
			}
			f.Close()
			return nil
		}})
		h.fake.Script("worker", runner.Step{Reply: `{"summary":"done","files_changed":["T1.txt"],"learnings":[]}`, Edit: func(r runner.Request) error {
			os.WriteFile(filepath.Join(r.Workdir, "T1.txt"), []byte("small\n"), 0o644)
			return nil
		}})
		h.fake.Script("critique", runner.Step{Reply: `{"verdict":"repair","summary":"too big","issues":[{"description":"bloat","severity":"major","file":"T1.txt","line":1}],"repair_prompt":"trim it"}`})
		h.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"pass","summary":"fine","issues":[],"repair_prompt":""}`})
		h.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"pass","summary":"fine","issues":[],"repair_prompt":""}`})
	} else {
		h.fake.Script("worker", runner.Step{Reply: `{"summary":"done","files_changed":["T1.txt"],"learnings":[]}`, Edit: func(r runner.Request) error {
			os.WriteFile(filepath.Join(r.Workdir, "T1.txt"), []byte("small\n"), 0o644)
			return nil
		}})
		h.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"pass","summary":"fine","issues":[],"repair_prompt":""}`})
	}

	if err := h.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.Runs().Start(ctx, "t", slug); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "effort complete", func() bool {
		ef2, err := h.st.GetEffort(ctx, ef.ID)
		return err == nil && ef2.Status == model.EffortComplete
	})
	if big {
		if len(h.fake.CallsFor("critique")) != 1 {
			t.Fatalf("critique calls = %d, want 1", len(h.fake.CallsFor("critique")))
		}
		if len(h.fake.CallsFor("reviewer")) == 0 {
			t.Fatalf("reviewer not called after critique")
		}
		raw, err := os.ReadFile(h.fake.CallsFor("reviewer")[0].Request.PromptPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "Critique repair prompt") || !strings.Contains(string(raw), "trim it") {
			t.Fatalf("reviewer prompt lacks the critique repair prompt:\n%s", raw)
		}
	} else {
		if len(h.fake.CallsFor("critique")) != 0 {
			t.Fatalf("critique calls = %d, want 0", len(h.fake.CallsFor("critique")))
		}
	}
}

// D8: a critique that asks for repair runs a worker repair stage carrying the
// critique repair prompt before the reviewer, and the reviewer only sees the
// work once that repair attempt verifies.
func TestC6_CritiqueRepairRunsWorkerBeforeReviewer(t *testing.T) {
	worker.SetPollIntervalForTest(20 * time.Millisecond)
	t.Cleanup(func() { worker.SetPollIntervalForTest(5 * time.Second) })
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "README"), []byte("readme\n"), 0o644)
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "initial")

	h := newHarness(t)
	dataDir := t.TempDir()
	git, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = git, dataDir }
	h.start()
	t.Cleanup(h.eng.Close)
	h.addBackend("gpu", 2, false, false, "m1", "m2")
	h.addBackend("cpu", 1, false, false, "n1")
	h.candidates("global", "", "worker", "gpu/m1")
	h.candidates("global", "", "reviewer", "gpu/m2")
	h.candidates("global", "", "critique", "cpu/n1")

	ctx := context.Background()
	slug := "proj"
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", slug, "e", false)
	if err != nil {
		t.Fatal(err)
	}
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"T1.txt"}}}
	q, err := h.st.SaveQueue(ctx, "t", ef.ID, defs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}

	h.fake.Script("worker", runner.Step{Reply: `{"summary":"done","files_changed":["T1.txt"],"learnings":[]}`, Edit: func(r runner.Request) error {
		f, _ := os.Create(filepath.Join(r.Workdir, "T1.txt"))
		for i := 0; i < 50; i++ {
			f.WriteString("line\n")
		}
		f.Close()
		return nil
	}})
	h.fake.Script("worker", runner.Step{Reply: `{"summary":"done","files_changed":["T1.txt"],"learnings":[]}`, Edit: func(r runner.Request) error {
		os.WriteFile(filepath.Join(r.Workdir, "T1.txt"), []byte("small\n"), 0o644)
		return nil
	}})
	h.fake.Script("critique", runner.Step{Reply: `{"verdict":"repair","summary":"too big","issues":[{"description":"bloat","severity":"major","file":"T1.txt","line":1}],"repair_prompt":"trim it"}`})
	h.fake.Script("worker", runner.Step{Reply: `{"summary":"done","files_changed":[],"learnings":[]}`})
	h.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"pass","summary":"fine","issues":[],"repair_prompt":""}`})

	if err := h.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.Runs().Start(ctx, "t", slug); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "effort complete", func() bool {
		ef2, err := h.st.GetEffort(ctx, ef.ID)
		return err == nil && ef2.Status == model.EffortComplete
	})

	calls := h.fake.Calls()
	critiqueAt := -1
	for i, call := range calls {
		if call.Request.Role == "critique" {
			critiqueAt = i
		}
	}
	if critiqueAt < 0 {
		t.Fatalf("critique never called")
	}
	workerAt := -1
	for i := critiqueAt + 1; i < len(calls); i++ {
		if calls[i].Request.Role == "worker" {
			workerAt = i
			break
		}
	}
	if workerAt < 0 {
		t.Fatalf("no worker repair stage after the critique")
	}
	reviewerAt := -1
	for i := workerAt + 1; i < len(calls); i++ {
		if calls[i].Request.Role == "reviewer" {
			reviewerAt = i
			break
		}
	}
	if reviewerAt < 0 {
		t.Fatalf("reviewer never called after the critique repair")
	}
	if !strings.Contains(calls[workerAt].Prompt, "Critique repair prompt") || !strings.Contains(calls[workerAt].Prompt, "trim it") {
		t.Fatalf("critique repair worker prompt lacks the critique repair prompt:\n%s", calls[workerAt].Prompt)
	}
}

func TestC6_CritiqueBloatedDiff(t *testing.T) {
	runCritiqueScenario(t, true)
}
func TestC6_CritiqueCleanDiff(t *testing.T) {
	runCritiqueScenario(t, false)
}

// mergeAttempt creates a task worktree and an open attempt for the first task
// and returns the context, admin git dir, base commit and attempt.
func mergeAttempt(t *testing.T, c *chainRun) (context.Context, string, string, model.Attempt) {
	t.Helper()
	ctx := context.Background()
	task := c.tasks[0]
	head, err := c.deps().Git.Head(ctx, c.repo)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := c.deps().Git.AddTaskWorktree(ctx, c.repo, c.slug, effortName(c.effort), taskName(task), head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	att, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, wt.Path, "m1")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := c.deps().Git.AdminGitDir(ctx, c.repo, wt.Path)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, admin, head.Commit, att
}

// mergeStateFixture builds a reviewer stage over a task worktree with an
// attempt, for the R3 merge-state policy tests.
func mergeStateFixture(t *testing.T, c *chainRun) (context.Context, string, string, model.Stage, StagePayload) {
	t.Helper()
	ctx, admin, commit, att := mergeAttempt(t, c)
	hash, err := c.st.ApprovedQueueHash(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	stg, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "reviewer", Backend: "gpu", Model: "m2", QueueHash: hash})
	if err != nil {
		t.Fatal(err)
	}
	p := StagePayload{Project: c.slug, Effort: c.effort, Attempt: att.ID, Stage: stg.ID, Task: att.Task, QueueHash: hash}
	return ctx, admin, commit, stg, p
}

// countPolicyViolations returns the number of policy.violation events.
func countPolicyViolations(t *testing.T, ctx context.Context, c *chainRun) int {
	t.Helper()
	evs, err := c.st.ListEvents(ctx, "stage", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range evs {
		if e.Action == "policy.violation" {
			n++
		}
	}
	return n
}

// R3 (c): the engine's own in-progress merge state (MERGE_HEAD present before
// the snapshot) is not counted as a policy violation.
func TestEngineMergeStateNotPolicyViolation(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.mustResume()
	ctx, admin, commit, stg, p := mergeStateFixture(t, c)
	if err := os.WriteFile(filepath.Join(admin, "MERGE_HEAD"), []byte(commit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass, Edit: func(r runner.Request) error {
		return os.Remove(filepath.Join(admin, "MERGE_HEAD"))
	}})
	st := c.run(fixture{payload: p, stage: stg, lane: c.lane(BackendLane("gpu"))})
	if st.Outcome == OutcomePolicyViolation {
		t.Fatal("engine merge state counted as a policy violation")
	}
	if st.Outcome != OutcomePass {
		t.Fatalf("outcome = %q, want %s", st.Outcome, OutcomePass)
	}
	if n := countPolicyViolations(t, ctx, c); n != 0 {
		t.Fatalf("policy.violation events = %d, want 0", n)
	}
}

// Companion: when MERGE_HEAD did not exist before the snapshot and the stage
// writes it, the audit records a policy.violation event and the stage fails.
func TestEngineMergeStateViolationWhenNew(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.mustResume()
	ctx, admin, commit, stg, p := mergeStateFixture(t, c)
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass, Edit: func(r runner.Request) error {
		return os.WriteFile(filepath.Join(admin, "MERGE_HEAD"), []byte(commit+"\n"), 0o644)
	}})
	st := c.run(fixture{payload: p, stage: stg, lane: c.lane(BackendLane("gpu"))})
	if st.Outcome != OutcomePolicyViolation {
		t.Fatalf("outcome = %q, want %s", st.Outcome, OutcomePolicyViolation)
	}
	if n := countPolicyViolations(t, ctx, c); n == 0 {
		t.Fatal("no policy.violation event recorded")
	}
}
