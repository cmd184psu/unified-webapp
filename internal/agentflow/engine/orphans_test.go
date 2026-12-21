package engine

import (
	"context"
	"path/filepath"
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
