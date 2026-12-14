package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"

)

func TestVerifyWebTouchRunsWebCommands(t *testing.T) {
	if !touchesWeb([]string{"web/foo.ts"}) {
		t.Fatal("a web/ path should trigger the web commands")
	}
}

func TestVerifyGoOnlySkipsWebCommands(t *testing.T) {
	if touchesWeb([]string{"main.go", "internal/x.go"}) {
		t.Fatal("a Go-only change should not trigger the web commands")
	}
}

func TestHasWebPackageJSON(t *testing.T) {
	dir := t.TempDir()
	if hasWebPackageJSON(dir) {
		t.Fatal("missing web/package.json should be false")
	}
	if err := os.MkdirAll(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !hasWebPackageJSON(dir) {
		t.Fatal("present web/package.json should be true")
	}
}

func newVerifyRefreshFixture(t *testing.T, conflict bool) (ctx context.Context, h *harness, task model.Task, efID int64, attID int64, stageID int64, baseCommit, tipCommit string, taskWorktree string) {
	t.Helper()
	ctx = context.Background()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "base\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "base")
	baseCommit = gitT(t, repo, "rev-parse", "HEAD")

	if conflict {
		// integration tip changes README on the same line the task will change
		writeFile(t, filepath.Join(repo, "README"), "tip change\n")
		gitT(t, repo, "add", ".")
		gitT(t, repo, "commit", "-q", "-m", "tip")
		tipCommit = gitT(t, repo, "rev-parse", "HEAD")
	} else {
		writeFile(t, filepath.Join(repo, "tip.txt"), "tip\n")
		gitT(t, repo, "add", ".")
		gitT(t, repo, "commit", "-q", "-m", "tip")
		tipCommit = gitT(t, repo, "rev-parse", "HEAD")
	}

	dataDir := t.TempDir()
	g, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h = newHarness(t)
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, dataDir }
	h.start()

	st := h.st
	if err := st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	efID = ef.ID
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"README"}}}
	q, err := st.SaveQueue(ctx, "t", ef.ID, defs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	tasks, err := st.ListTasks(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	task = tasks[0]

	branch := "main"
	baseForEffort := baseCommit
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{IntegrationBranch: &branch, BaseCommit: &baseForEffort}); err != nil {
		t.Fatal(err)
	}

	wt, err := g.AddTaskWorktree(ctx, repo, "proj", effortName(ef.ID), taskName(task), baseCommit)
	if err != nil {
		t.Fatal(err)
	}
	taskWorktree = wt.Path

	if conflict {
		// diverge the task branch with its own conflicting change to README
		writeFile(t, filepath.Join(taskWorktree, "README"), "task change\n")
		gitT(t, taskWorktree, "add", "README")
		gitT(t, taskWorktree, "-c", "user.name=u", "-c", "user.email=u@example.com", "commit", "-q", "-m", "task change")
	}

	att, err := st.StartAttempt(ctx, task.ID, model.AttemptNormal, taskWorktree, "m1")
	if err != nil {
		t.Fatal(err)
	}
	attID = att.ID

	if err := os.MkdirAll(filepath.Dir(h.eng.baseCommitFile(task.ID)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.eng.baseCommitFile(task.ID), []byte(baseCommit), 0o600); err != nil {
		t.Fatal(err)
	}

	stg, err := st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "verify", Backend: "verify", QueueHash: q.Hash})
	if err != nil {
		t.Fatal(err)
	}
	stageID = stg.ID
	return
}

func TestVerifyRefreshesTaskBaseWhenBehind(t *testing.T) {
	ctx, h, task, _, _, stageID, baseCommit, tipCommit, _ := newVerifyRefreshFixture(t, false)
	st := h.st
	att, _ := st.ListAttempts(ctx, task.ID)
	stage, _ := st.GetStage(ctx, stageID)
	p := StagePayload{Project: "proj", Effort: 0, Attempt: att[0].ID, Stage: stageID}
	// effort id from task
	// load effort via store not needed; StagePayload.Effort set below by reading task? Use 0? Need effort. Fetch from store.
	tasks, _ := st.ListTasks(ctx, 0)
	_ = tasks
	// find effort
	es, _ := st.ListEfforts(ctx, "proj")
	p.Effort = es[0].ID
	res, err := (verifyExecutor{e: h.eng}).Execute(ctx, nil, stage, p)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	_ = res
	b, err := os.ReadFile(h.eng.baseCommitFile(task.ID))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(b)) != tipCommit {
		t.Fatal("base not refreshed")
	}
	_ = baseCommit
}

func TestVerifyRefreshConflictSetsWaitingReason(t *testing.T) {
	ctx, h, task, _, _, stageID, baseCommit, _, _ := newVerifyRefreshFixture(t, true)
	st := h.st
	att, _ := st.ListAttempts(ctx, task.ID)
	stage, _ := st.GetStage(ctx, stageID)
	es, _ := st.ListEfforts(ctx, "proj")
	p := StagePayload{Project: "proj", Effort: es[0].ID, Attempt: att[0].ID, Stage: stageID}
	res, err := (verifyExecutor{e: h.eng}).Execute(ctx, nil, stage, p)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.Outcome != OutcomeRepair {
		t.Fatalf("outcome = %s, want repair", res.Outcome)
	}
	tk, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tk.WaitingReason, "conflict") {
		t.Fatalf("waiting reason = %q, want conflict", tk.WaitingReason)
	}
	b, _ := os.ReadFile(h.eng.baseCommitFile(task.ID))
	if strings.TrimSpace(string(b)) != baseCommit {
		t.Fatalf("base changed on conflict: got %s want %s", strings.TrimSpace(string(b)), baseCommit)
	}
}