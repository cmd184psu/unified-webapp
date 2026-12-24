package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrphanWorktreesReportsDeletedEffortsAndDeadJobs(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])

	deletedWT := filepath.Join(c.eng.deps.Git.WorktreeRoot(), c.slug, "effort-99999", "T1")
	if _, err := c.eng.deps.Git.AddTaskWorktree(ctx, c.repo, c.slug, "effort-99999", "T1", "main"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(deletedWT, "dirty.txt"), "uncommitted\n")

	deadWT := filepath.Join(c.eng.deps.Git.WorktreeRoot(), c.slug, "_reviews", "job-jdead1")
	if _, err := c.eng.deps.Git.AddReviewWorktree(ctx, c.repo, c.slug, "job-jdead1", "main"); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.saveJob(JobStatus{ID: "jdead1", State: "done"}); err != nil {
		t.Fatal(err)
	}

	got, err := c.eng.OrphanWorktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("orphans = %+v, want 2", got)
	}
	dirtySeen, deadSeen := false, false
	for _, o := range got {
		if o.Project != c.slug {
			t.Fatalf("orphan project = %q, want %q", o.Project, c.slug)
		}
		switch o.Path {
		case deletedWT:
			if o.Why != "effort 99999 no longer exists" {
				t.Fatalf("deleted effort why = %q", o.Why)
			}
			if o.Dirty <= 0 {
				t.Fatalf("dirty worktree Dirty = %d, want > 0", o.Dirty)
			}
			dirtySeen = true
		case deadWT:
			if o.Why != "job is over" {
				t.Fatalf("dead job why = %q", o.Why)
			}
			deadSeen = true
		default:
			t.Fatalf("unexpected orphan %+v", o)
		}
	}
	if !dirtySeen || !deadSeen {
		t.Fatalf("orphans = %+v, want both the deleted effort and the dead job", got)
	}
}

func TestOrphanWorktreesIgnoresLiveEffortsAndRunningJobs(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	root := filepath.Join(c.eng.deps.Git.WorktreeRoot(), c.slug)

	if _, err := c.eng.deps.Git.AddTaskWorktree(ctx, c.repo, c.slug, effortName(c.effort), "T1", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.eng.deps.Git.AddReviewWorktree(ctx, c.repo, c.slug, "job-jrun1", "main"); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.saveJob(JobStatus{ID: "jrun1", State: "running"}); err != nil {
		t.Fatal(err)
	}
	c.eng.jobs.mu.Lock()
	if c.eng.jobs.live == nil {
		c.eng.jobs.live = map[string]chan struct{}{}
	}
	done := make(chan struct{})
	c.eng.jobs.live["jrun1"] = done
	c.eng.jobs.mu.Unlock()
	t.Cleanup(func() { close(done) })

	for _, name := range []string{"review-1", "regression-2", "release-3"} {
		if _, err := c.eng.deps.Git.AddReviewWorktree(ctx, c.repo, c.slug, name, "main"); err != nil {
			t.Fatal(err)
		}
	}

	got, err := c.eng.OrphanWorktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("orphans = %+v, want none (under %s)", got, root)
	}
}

func TestAttentionRaisesOneOrphanItemPerProject(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	c.eng.ClearAttentionCache()

	itemOf := func() *AttentionItem {
		items, err := c.eng.Attention(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := range items {
			if items[i].Kind == "orphan_worktrees" {
				return &items[i]
			}
		}
		return nil
	}
	if it := itemOf(); it != nil {
		t.Fatalf("orphan_worktrees item with no orphans = %+v", it)
	}
	waitFor(t, "the first scan to end", func() bool {
		c.eng.leftovers.mu.Lock()
		defer c.eng.leftovers.mu.Unlock()
		return !c.eng.leftovers.busy
	})

	deletedWT := filepath.Join(c.eng.deps.Git.WorktreeRoot(), c.slug, "effort-99999", "T1")
	if _, err := c.eng.deps.Git.AddTaskWorktree(ctx, c.repo, c.slug, "effort-99999", "T1", "main"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(deletedWT, "dirty.txt"), "uncommitted\n")
	deadWT := filepath.Join(c.eng.deps.Git.WorktreeRoot(), c.slug, "_reviews", "job-jdead1")
	if _, err := c.eng.deps.Git.AddReviewWorktree(ctx, c.repo, c.slug, "job-jdead1", "main"); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.saveJob(JobStatus{ID: "jdead1", State: "done"}); err != nil {
		t.Fatal(err)
	}
	c.eng.rescanLeftovers(ctx, func() {})

	before, err := c.eng.computeAttention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	var it AttentionItem
	for _, x := range before {
		if x.Kind == "orphan_worktrees" {
			n++
			it = x
		}
	}
	if n != 1 {
		t.Fatalf("orphan_worktrees items = %d, want 1", n)
	}
	if it.Project != c.slug {
		t.Fatalf("project = %q, want %q", it.Project, c.slug)
	}
	if !strings.Contains(it.Message, "2 leftover worktree") || !strings.Contains(it.Message, "1 with uncommitted files") {
		t.Fatalf("message missing counts: %q", it.Message)
	}
	if !strings.Contains(it.Message, deletedWT) || !strings.Contains(it.Message, deadWT) {
		t.Fatalf("message missing paths: %q", it.Message)
	}
	if !strings.Contains(it.Message, "AF removes nothing") {
		t.Fatalf("message missing removal note: %q", it.Message)
	}
}

func TestOrphanWorktreesSkipsAProjectThatIsNotARepository(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	// The repository has gone since the project was added.
	if err := os.Rename(filepath.Join(p.RepoPath, ".git"), filepath.Join(p.RepoPath, "not-git")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.eng.OrphanWorktrees(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestOrphanReportRemovesNothing(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	if _, err := c.eng.deps.Git.AddTaskWorktree(ctx, c.repo, c.slug, "effort-99999", "T1", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.eng.OrphanWorktrees(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.eng.Attention(ctx); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(c.eng.deps.Git.WorktreeRoot(), c.slug, "effort-99999", "T1")
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("orphan path removed: %v", err)
	}
	out, err := exec.Command("git", "-C", c.repo, "worktree", "list").CombinedOutput()
	if err != nil {
		t.Fatalf("git worktree list: %v %s", err, out)
	}
	if !strings.Contains(string(out), wt) {
		t.Fatalf("git worktree list does not name %s:\n%s", wt, out)
	}
}
