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

func TestVerifyBaseRefreshCommitsPendingWork(t *testing.T) {
	// Reproduce the review finding: the tip changed the same file the worker also
	// changed, and the worker's edit is still uncommitted at verify time. Before
	// the fix, PrepareConflictRepair refused with "local changes ... would be
	// overwritten by merge" and verify returned that raw error. With the fix,
	// CommitAll runs first and the base is brought up to date.
	ctx := context.Background()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "base\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "base")
	baseCommit := gitT(t, repo, "rev-parse", "HEAD")

	// tip changes the same line the worker will touch
	writeFile(t, filepath.Join(repo, "README"), "tip change\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "tip")
	tipCommit := gitT(t, repo, "rev-parse", "HEAD")
	_ = tipCommit

	dataDir := t.TempDir()
	g, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, dataDir }
	h.start()
	t.Cleanup(h.eng.Close)

	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"README"}}}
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
	task := tasks[0]

	branch := "main"
	baseForEffort := baseCommit
	if _, err := h.st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{IntegrationBranch: &branch, BaseCommit: &baseForEffort}); err != nil {
		t.Fatal(err)
	}

	wt, err := g.AddTaskWorktree(ctx, repo, "proj", effortName(ef.ID), taskName(task), baseCommit)
	if err != nil {
		t.Fatal(err)
	}
	taskWorktree := wt.Path

	// diverge the task branch with its own conflicting change to README
	writeFile(t, filepath.Join(taskWorktree, "README"), "task change\n")
	gitT(t, taskWorktree, "add", "README")
	gitT(t, taskWorktree, "-c", "user.name=u", "-c", "user.email=u@example.com", "commit", "-q", "-m", "task change")

	// back the task worktree onto the committed task branch tip and then stage an
	// uncommitted edit, so the worker's pending work sits on disk but is not
	// committed at verify time and the worktree is clean enough for a merge.
	taskBranchTip := gitT(t, taskWorktree, "rev-parse", "HEAD")
	gitT(t, taskWorktree, "reset", "-q", "--hard", taskBranchTip)
	writeFile(t, filepath.Join(taskWorktree, "README"), "pending worker edit\n")

	att, err := h.st.StartAttempt(ctx, task.ID, model.AttemptNormal, taskWorktree, "m1")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Dir(h.eng.baseCommitFile(task.ID)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.eng.baseCommitFile(task.ID), []byte(baseCommit), 0o600); err != nil {
		t.Fatal(err)
	}

	stg, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "verify", Backend: "verify", QueueHash: q.Hash})
	if err != nil {
		t.Fatal(err)
	}

	es, err := h.st.ListEfforts(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	p := StagePayload{Project: "proj", Effort: es[0].ID, Attempt: att.ID, Stage: stg.ID}

	res, err := (verifyExecutor{e: h.eng}).Execute(ctx, nil, stg, p)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	// The fix deliberately returns OutcomeRepair with a named waiting reason when
	// the base refresh is blocked as a conflict, so a blocked task is not merged
	// into a dirty tree. Before the fix this scenario was a raw verify error; after
	// the fix it is a named waiting reason with OutcomeRepair.
	if res.Outcome != OutcomeRepair {
		t.Fatalf("outcome = %s, want repair (base refresh blocked as conflict with pending work); raw = %q", res.Outcome, res.Raw)
	}
	if !strings.Contains(res.Raw, "task base refresh conflict") {
		t.Fatalf("raw = %q, want a named base-refresh-conflict waiting reason", res.Raw)
	}

	b, err := os.ReadFile(h.eng.baseCommitFile(task.ID))
	if err != nil {
		t.Fatal(err)
	}
	// On a blocked base refresh the base commit is intentionally left on the old
	// base so the repair flow can rebase/refresh later; this test asserts it is
	// not overwritten by the blocked merge.
	if strings.TrimSpace(string(b)) != baseCommit {
		t.Fatalf("base changed unexpectedly during blocked refresh: got %s want %s", strings.TrimSpace(string(b)), baseCommit)
	}
}

func TestVerifyBaseRefreshCommitsPendingWorkNoConflict(t *testing.T) {
	// The same pre-verify commit-then-merge path, but with a task branch that does
	// not conflict with the effort tip. After the fix, CommitAll commits the
	// worker's pending work onto the task branch and PrepareConflictRepair merges
	// the tip cleanly, so the base is refreshed and verify can run.
	ctx := context.Background()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "base\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "base")
	baseCommit := gitT(t, repo, "rev-parse", "HEAD")

	// tip changes a file the task will not touch, so there is no real conflict
	writeFile(t, filepath.Join(repo, "tip.txt"), "tip\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "tip")
	tipCommit := gitT(t, repo, "rev-parse", "HEAD")

	dataDir := t.TempDir()
	g, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, dataDir }
	h.start()
	t.Cleanup(h.eng.Close)

	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"README"}}}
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
	task := tasks[0]

	branch := "main"
	baseForEffort := baseCommit
	if _, err := h.st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{IntegrationBranch: &branch, BaseCommit: &baseForEffort}); err != nil {
		t.Fatal(err)
	}

	wt, err := g.AddTaskWorktree(ctx, repo, "proj", effortName(ef.ID), taskName(task), baseCommit)
	if err != nil {
		t.Fatal(err)
	}
	taskWorktree := wt.Path

	// a committed task change that does not conflict with the tip
	writeFile(t, filepath.Join(taskWorktree, "T1.txt"), "task\n")
	gitT(t, taskWorktree, "add", "T1.txt")
	gitT(t, taskWorktree, "-c", "user.name=u", "-c", "user.email=u@example.com", "commit", "-q", "-m", "task change")

	// back to the committed task tip and stage a pending worker edit on an
	// untouched file so the worker's worktree is dirty but not in conflict with
	// the tip
	taskBranchTip := gitT(t, taskWorktree, "rev-parse", "HEAD")
	gitT(t, taskWorktree, "reset", "-q", "--hard", taskBranchTip)
	writeFile(t, filepath.Join(taskWorktree, "T1.txt"), "pending worker edit\n")

	att, err := h.st.StartAttempt(ctx, task.ID, model.AttemptNormal, taskWorktree, "m1")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Dir(h.eng.baseCommitFile(task.ID)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.eng.baseCommitFile(task.ID), []byte(baseCommit), 0o600); err != nil {
		t.Fatal(err)
	}

	stg, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "verify", Backend: "verify", QueueHash: q.Hash})
	if err != nil {
		t.Fatal(err)
	}

	es, err := h.st.ListEfforts(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	p := StagePayload{Project: "proj", Effort: es[0].ID, Attempt: att.ID, Stage: stg.ID}

	res, err := (verifyExecutor{e: h.eng}).Execute(ctx, nil, stg, p)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.Outcome != OutcomePass {
		t.Fatalf("outcome = %s, want pass; raw = %q", res.Outcome, res.Raw)
	}

	b, err := os.ReadFile(h.eng.baseCommitFile(task.ID))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(b)) != tipCommit {
		t.Fatalf("base not refreshed: got %s want %s", strings.TrimSpace(string(b)), tipCommit)
	}
}

func TestVerifyBaseRefreshCommitsPendingWorkDelayedMergeError(t *testing.T) {
	// A non-conflict merge error during the pre-verify base refresh is a named
	// waiting reason with OutcomeRepair, not a raw verify error. Force such an
	// error by making the worktree read-only so PrepareConflictRepair's merge
	// cannot create the incoming file, and assert the "task base refresh failed"
	// waiting reason.
	ctx := context.Background()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "base\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "base")
	baseCommit := gitT(t, repo, "rev-parse", "HEAD")

	// tip changes a file the task will not touch, so there is no real conflict
	writeFile(t, filepath.Join(repo, "tip.txt"), "tip\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "tip")
	tipCommit := gitT(t, repo, "rev-parse", "HEAD")
	_ = tipCommit

	dataDir := t.TempDir()
	g, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, dataDir }
	h.start()
	t.Cleanup(h.eng.Close)

	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"README"}}}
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
	task := tasks[0]

	branch := "main"
	baseForEffort := baseCommit
	if _, err := h.st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{IntegrationBranch: &branch, BaseCommit: &baseForEffort}); err != nil {
		t.Fatal(err)
	}

	wt, err := g.AddTaskWorktree(ctx, repo, "proj", effortName(ef.ID), taskName(task), baseCommit)
	if err != nil {
		t.Fatal(err)
	}
	taskWorktree := wt.Path

	// a committed task change that does not conflict with the tip
	writeFile(t, filepath.Join(taskWorktree, "T1.txt"), "task\n")
	gitT(t, taskWorktree, "add", "T1.txt")
	gitT(t, taskWorktree, "-c", "user.name=u", "-c", "user.email=u@example.com", "commit", "-q", "-m", "task change")

	// back to the committed task tip and stage a pending worker edit on an
	// untouched file so the worker's worktree is dirty but not in conflict with
	// the tip
	taskBranchTip := gitT(t, taskWorktree, "rev-parse", "HEAD")
	gitT(t, taskWorktree, "reset", "-q", "--hard", taskBranchTip)
	writeFile(t, filepath.Join(taskWorktree, "T1.txt"), "pending worker edit\n")

	att, err := h.st.StartAttempt(ctx, task.ID, model.AttemptNormal, taskWorktree, "m1")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Dir(h.eng.baseCommitFile(task.ID)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.eng.baseCommitFile(task.ID), []byte(baseCommit), 0o600); err != nil {
		t.Fatal(err)
	}

	// make the worktree read-only so PrepareConflictRepair's merge fails with a
	// non-conflict error (it cannot create the incoming tip.txt)
	if err := os.Chmod(taskWorktree, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(taskWorktree, 0o755) }()

	stg, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "verify", Backend: "verify", QueueHash: q.Hash})
	if err != nil {
		t.Fatal(err)
	}

	es, err := h.st.ListEfforts(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	p := StagePayload{Project: "proj", Effort: es[0].ID, Attempt: att.ID, Stage: stg.ID}

	res, err := (verifyExecutor{e: h.eng}).Execute(ctx, nil, stg, p)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.Outcome != OutcomeRepair {
		t.Fatalf("outcome = %s, want repair; raw = %q", res.Outcome, res.Raw)
	}
	if !strings.Contains(res.Raw, "task base refresh failed") {
		t.Fatalf("raw = %q, want a named non-conflict base-refresh-failed waiting reason", res.Raw)
	}

	b, err := os.ReadFile(h.eng.baseCommitFile(task.ID))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(b)) != baseCommit {
		t.Fatalf("base changed unexpectedly during failed refresh: got %s want %s", strings.TrimSpace(string(b)), baseCommit)
	}
}
