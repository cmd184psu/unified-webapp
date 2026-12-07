package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
)

// retryCleanFixture is a halted task whose worktree exists at the integration
// head, the state a clean retry starts from.
func retryCleanFixture(t *testing.T) (*chainRun, string, string) {
	t.Helper()
	c := haltedRun(t, chainDefs()[:1])
	wt := c.attempts(0)[0].Worktree
	if !c.exists(wt) {
		t.Fatal("setup: halted task has no worktree")
	}
	intWT := filepath.Join(c.eng.worktreeRoot(), c.slug, effortName(c.effort), "_integration")
	if !c.exists(intWT) {
		t.Fatal("setup: the effort has no integration worktree")
	}
	return c, wt, intWT
}

func taskWaitingReason(c *chainRun) string { return c.task0().NeedsRepairReason }

// D9, FR6: a worktree with uncommitted work is refused, the task records the
// needs repair reason, and the work is left exactly where it is. Once the work
// is gone a later retry clean succeeds and clears the reason.
func TestRetryCleanRefusesDirtyWorktree(t *testing.T) {
	ctx := context.Background()
	c, wt, _ := retryCleanFixture(t)
	dirty := filepath.Join(wt, "uncommitted.txt")
	writeFile(t, dirty, "owner work\n")

	err := c.eng.retryClean(ctx, c.tasks[0].ID)
	if err == nil || !strings.Contains(err.Error(), "needs repair") {
		t.Fatalf("retryClean = %v, want a needs repair error", err)
	}
	if !strings.Contains(taskWaitingReason(c), needsRepairPrefix) || !strings.Contains(taskWaitingReason(c), "uncommitted work") {
		t.Fatalf("waiting reason = %q, want a needs repair reason about uncommitted work", taskWaitingReason(c))
	}
	if b, err := os.ReadFile(dirty); err != nil || string(b) != "owner work\n" {
		t.Fatalf("uncommitted work = %q (%v), want it kept", b, err)
	}

	// The reason stays until a later retry clean succeeds.
	if err := os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.retryClean(ctx, c.tasks[0].ID); err != nil {
		t.Fatalf("retryClean after the work was removed = %v", err)
	}
	if got := taskWaitingReason(c); got != "" {
		t.Fatalf("waiting reason = %q, want it cleared by the successful retry clean", got)
	}
}

// D9, FR6: a worktree in the middle of a merge, rebase, cherry-pick or revert
// is refused even when git status calls the tree clean.
func TestRetryCleanRefusesGitOperationMarkers(t *testing.T) {
	ctx := context.Background()
	c, wt, _ := retryCleanFixture(t)
	admin, err := c.eng.deps.Git.AdminGitDir(ctx, c.repo, wt)
	if err != nil {
		t.Fatal(err)
	}
	head := gitT(t, wt, "rev-parse", "HEAD")
	markers := []struct {
		path string
		op   string
	}{
		{"MERGE_HEAD", "merge"},
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"REVERT_HEAD", "revert"},
		{"rebase-merge", "rebase"},
		{"rebase-apply", "rebase"},
	}
	for _, m := range markers {
		p := filepath.Join(admin, m.path)
		if m.path == "rebase-merge" || m.path == "rebase-apply" {
			if err := os.Mkdir(p, 0o755); err != nil {
				t.Fatal(err)
			}
		} else {
			writeFile(t, p, head+"\n")
		}

		err := c.eng.retryClean(ctx, c.tasks[0].ID)
		if err == nil || !strings.Contains(err.Error(), "needs repair") || !strings.Contains(err.Error(), m.op) {
			t.Fatalf("%s: retryClean = %v, want a needs repair error naming the %s", m.path, err, m.op)
		}
		if got := taskWaitingReason(c); !strings.Contains(got, needsRepairPrefix) || !strings.Contains(got, m.op) {
			t.Fatalf("%s: waiting reason = %q, want a needs repair reason naming the %s", m.path, got, m.op)
		}
		if !c.exists(wt) || !c.exists(p) {
			t.Fatalf("%s: the worktree or its marker was removed", m.path)
		}
		if m.path == "rebase-merge" || m.path == "rebase-apply" {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
}

// D9, AC8: after another task merged, retry clean recreates the worktree at
// the current integration head, records that head as the base commit, leaves a
// clean tree and clears any needs repair reason.
func TestRetryCleanRecreatesAtCurrentIntegrationHead(t *testing.T) {
	ctx := context.Background()
	c, wt, intWT := retryCleanFixture(t)

	// Another task merged: the integration branch moved on.
	writeFile(t, filepath.Join(intWT, "merged.txt"), "another task\n")
	gitT(t, intWT, "add", "merged.txt")
	gitT(t, intWT, "commit", "-q", "-m", "another task")
	head := gitT(t, intWT, "rev-parse", "HEAD")
	if head == gitT(t, wt, "rev-parse", "HEAD") {
		t.Fatal("setup: the integration head did not move")
	}
	if err := c.st.SetNeedsRepair(ctx, c.tasks[0].ID, needsRepairPrefix+"an earlier repair failed"); err != nil {
		t.Fatal(err)
	}

	if err := c.eng.retryClean(ctx, c.tasks[0].ID); err != nil {
		t.Fatalf("retryClean = %v", err)
	}
	if !c.exists(wt) {
		t.Fatal("retry clean did not recreate the task worktree")
	}
	if got := gitT(t, wt, "rev-parse", "HEAD"); got != head {
		t.Fatalf("worktree head = %s, want the current integration head %s", got, head)
	}
	if got := gitT(t, wt, "status", "--porcelain=v1", "--untracked-files=all"); got != "" {
		t.Fatalf("recreated worktree is not clean: %q", got)
	}
	if b, err := os.ReadFile(c.eng.baseCommitFile(c.tasks[0].ID)); err != nil || strings.TrimSpace(string(b)) != head {
		t.Fatalf("base commit = %q (%v), want %s", b, err, head)
	}
	if !c.branchExists(gitsvc.TaskBranch(effortName(c.effort), "T1")) {
		t.Fatal("the task branch was not recreated")
	}
	if got := taskWaitingReason(c); got != "" {
		t.Fatalf("waiting reason = %q, want it cleared", got)
	}
}
