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
	// A base-refresh conflict on a touched file leaves the merge in progress
	// with conflict markers for the repair worker (which may not run git) and
	// returns OutcomeRepair with a named waiting reason. The engine completes
	// the merge on the next verify once the markers are gone.
	if res.Outcome != OutcomeRepair {
		t.Fatalf("outcome = %s, want repair (base refresh conflict on a touched file); raw = %q", res.Outcome, res.Raw)
	}
	if !strings.HasPrefix(res.Raw, "task base refresh conflict: ") {
		t.Fatalf("raw = %q, want a named base-refresh-conflict waiting reason", res.Raw)
	}
	if !strings.Contains(res.Raw, "README") {
		t.Fatalf("raw = %q, want the conflicted file named", res.Raw)
	}
	admin, err := g.AdminGitDir(ctx, repo, taskWorktree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err != nil {
		t.Fatal("conflicted base refresh left no merge in progress:")
	}
	if marked := conflictMarkers(taskWorktree, []string{"README"}); len(marked) == 0 {
		t.Fatal("conflicted file README has no conflict markers left for the repair worker")
	}

	b, err := os.ReadFile(h.eng.baseCommitFile(task.ID))
	if err != nil {
		t.Fatal(err)
	}
	// While the merge is unresolved the base commit stays on the old base; the
	// engine refreshes it only once it completes the merge.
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
	// A refresh that only brings in files the task does not touch keeps the
	// attempt (no discard).
	if _, err := h.st.GetAttempt(ctx, att.ID); err != nil {
		t.Fatalf("attempt was discarded by an untouched-file refresh: %v", err)
	}
	admin, err := g.AdminGitDir(ctx, repo, taskWorktree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err == nil {
		t.Fatal("clean base refresh left a merge in progress")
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
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"README", "T1.txt"}}}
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

// TestR3BaseRefreshConflictCompletesMerge is the R3 regression: a base refresh
// that conflicts on a file the task touches leaves the merge in progress with
// markers for the repair worker (which may not run git). Once the model has
// edited only that file and removed the markers, the engine stages the files,
// finishes the merge commit itself and refreshes the base — with no policy
// violation and no manual `git merge --abort`.
func TestR3BaseRefreshConflictCompletesMerge(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "base\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "base")
	baseCommit := gitT(t, repo, "rev-parse", "HEAD")

	// The effort tip changes the same line the task will change: the refresh
	// conflict is on a file the task touches.
	writeFile(t, filepath.Join(repo, "README"), "tip change\n")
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

	// A committed task change to README, then an uncommitted pending edit that
	// the engine must commit before merging the tip.
	writeFile(t, filepath.Join(taskWorktree, "README"), "task change\n")
	gitT(t, taskWorktree, "add", "README")
	gitT(t, taskWorktree, "-c", "user.name=u", "-c", "user.email=u@example.com", "commit", "-q", "-m", "task change")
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

	// First verify: pending work is committed, the tip merge conflicts on README,
	// and the merge is left in progress with markers.
	res, err := (verifyExecutor{e: h.eng}).Execute(ctx, nil, stg, p)
	if err != nil {
		t.Fatalf("first execute: %v", err)
	}
	if res.Outcome != OutcomeRepair || res.Raw != "task base refresh conflict: README" {
		t.Fatalf("first outcome = %s, raw = %q; want repair with the named conflict reason", res.Outcome, res.Raw)
	}
	admin, err := g.AdminGitDir(ctx, repo, taskWorktree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err != nil {
		t.Fatalf("conflicted refresh did not leave the merge in progress: %v", err)
	}
	if marked := conflictMarkers(taskWorktree, []string{"README"}); len(marked) != 1 || marked[0] != "README" {
		t.Fatalf("conflict markers = %v, want [README]", marked)
	}
	if msgs := gitT(t, taskWorktree, "log", "--format=%s", "-5"); !strings.Contains(msgs, "pending work before base refresh") {
		t.Fatalf("pending work was not committed before the refresh: %q", msgs)
	}

	// The repair worker edits only the conflicted file and removes the markers.
	writeFile(t, filepath.Join(taskWorktree, "README"), "resolved change\n")

	// Second verify: no marker remains, so the engine stages the file and
	// completes the merge commit itself, then refreshes the base.
	res, err = (verifyExecutor{e: h.eng}).Execute(ctx, nil, stg, p)
	if err != nil {
		t.Fatalf("second execute: %v", err)
	}
	if res.Outcome != OutcomePass {
		t.Fatalf("second outcome = %s, want pass; raw = %q", res.Outcome, res.Raw)
	}
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err == nil {
		t.Fatal("merge still in progress after the engine should have completed it")
	}
	if got := gitT(t, taskWorktree, "show", "-s", "--format=%P", "HEAD"); len(strings.Fields(got)) != 2 {
		t.Fatalf("HEAD parents = %q, want a merge commit with two parents", got)
	}
	resolved, err := os.ReadFile(filepath.Join(taskWorktree, "README"))
	if err != nil {
		t.Fatal(err)
	}
	if string(resolved) != "resolved change\n" {
		t.Fatalf("resolved README = %q, want the model's edit", resolved)
	}
	if _, err := h.st.GetAttempt(ctx, att.ID); err != nil {
		t.Fatalf("attempt was discarded by the completed refresh: %v", err)
	}

	b, err := os.ReadFile(h.eng.baseCommitFile(task.ID))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(b)) != tipCommit {
		t.Fatalf("base not refreshed after engine completed merge: got %s want %s", strings.TrimSpace(string(b)), tipCommit)
	}
}

// TestRetryCleanEndsStaleBaseRefreshMerge covers the stalled case: a base
// refresh conflict is left for the model with markers, the model does not
// resolve them and its attempts end, and the task halts with MERGE_HEAD still
// present. A clean retry must end that engine-owned merge before rebuilding the
// worktree, instead of refusing it forever with "unfinished merge".
func TestRetryCleanEndsStaleBaseRefreshMerge(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "base\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "base")
	baseCommit := gitT(t, repo, "rev-parse", "HEAD")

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
	proj, err := h.st.GetProject(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	_, intWT, err := h.eng.ensureIntegration(ctx, proj, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(intWT, "README"), "tip change\n")
	gitT(t, intWT, "add", ".")
	gitT(t, intWT, "commit", "-q", "-m", "tip")
	tipCommit := gitT(t, intWT, "rev-parse", "HEAD")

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

	wt, err := g.AddTaskWorktree(ctx, repo, "proj", effortName(ef.ID), taskName(task), baseCommit)
	if err != nil {
		t.Fatal(err)
	}
	taskWorktree := wt.Path
	writeFile(t, filepath.Join(taskWorktree, "README"), "task change\n")
	gitT(t, taskWorktree, "add", "README")
	gitT(t, taskWorktree, "-c", "user.name=u", "-c", "user.email=u@example.com", "commit", "-q", "-m", "task change")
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
		t.Fatalf("first execute: %v", err)
	}
	if res.Outcome != OutcomeRepair || res.Raw != "task base refresh conflict: README" {
		t.Fatalf("first outcome = %s, raw = %q; want the base-refresh conflict", res.Outcome, res.Raw)
	}
	// The model does not edit the conflicted file; the next verify still sees
	// markers and leaves the merge in progress.
	res, err = (verifyExecutor{e: h.eng}).Execute(ctx, nil, stg, p)
	if err != nil {
		t.Fatalf("second execute: %v", err)
	}
	if res.Outcome != OutcomeRepair || !strings.Contains(res.Raw, "task base refresh conflict: ") {
		t.Fatalf("second outcome = %s, raw = %q; want the unresolved base-refresh conflict", res.Outcome, res.Raw)
	}
	admin, err := g.AdminGitDir(ctx, repo, taskWorktree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err != nil {
		t.Fatalf("unresolved refresh did not leave MERGE_HEAD: %v", err)
	}

	// The task halts with the merge still in progress.
	if err := h.st.SetNeedsRepair(ctx, task.ID, needsRepairPrefix+"exhausted resolving base refresh"); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.Retry(ctx, "alice", task.ID, true); err != nil {
		t.Fatalf("clean retry = %v, want the stale base-refresh merge ended", err)
	}
	admin, err = g.AdminGitDir(ctx, repo, taskWorktree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err == nil {
		t.Fatal("clean retry left MERGE_HEAD behind")
	}
	if got := gitT(t, taskWorktree, "status", "--porcelain"); got != "" {
		t.Fatalf("recreated worktree is not clean: %q", got)
	}
	if got := gitT(t, taskWorktree, "rev-parse", "HEAD"); got != tipCommit {
		t.Fatalf("worktree HEAD = %s, want integration tip %s", got, tipCommit)
	}
}
