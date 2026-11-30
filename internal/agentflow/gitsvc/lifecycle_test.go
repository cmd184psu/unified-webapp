// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package gitsvc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Lifecycle invariants for the worktree/branch machinery. These pin the
// behaviour the backlog cleanup depends on: work done in a task worktree is
// never lost by finishing the task, a merged task leaves its work on the
// integration branch, and removing worktrees and branches is safe and
// repeatable. They are written against the intended design, not against
// whatever the code happened to do.

func headHas(t *testing.T, repo, rev, file, want string) {
	t.Helper()
	got := tgit(t, repo, "show", rev+":"+file)
	if got != strings.TrimRight(want, "\n") {
		t.Fatalf("%s:%s = %q, want %q", rev, file, got, want)
	}
}

func listed(t *testing.T, repo, path string) bool {
	t.Helper()
	// macOS reports /private/var for /var; compare resolved paths.
	real, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err == nil {
		path = filepath.Join(real, filepath.Base(path))
	}
	for _, l := range strings.Split(tgit(t, repo, "worktree", "list", "--porcelain"), "\n") {
		if l == "worktree "+path {
			return true
		}
	}
	return false
}

// A finished attempt's committed work survives removing its worktree: the task
// branch still holds it, so nothing is lost when the worktree goes away.
func TestLifecycleCommittedWorkSurvivesWorktreeRemoval(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head)
	write(t, wt.Path, "feature.txt", "done\n")
	if _, err := s.CommitAll(bg, repo, wt.Path, "feature", Trailers{Task: "t1", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveWorktree(bg, repo, wt.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree directory still exists: %v", err)
	}
	if listed(t, repo, wt.Path) {
		t.Fatal("removed worktree is still registered with git")
	}
	headHas(t, repo, wt.Branch, "feature.txt", "done")
}

// Task -> integration: a merged task's work is on the integration branch, the
// task branch is then fully merged, and cleaning up the worktrees and the task
// branch leaves the integration branch with the work.
func TestLifecycleMergedTaskCleansUpWithoutLosingWork(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	task := engineTask(t, s, repo, "t1", head)
	integ := integration(t, s, repo, head)

	write(t, task.Path, "feature.txt", "from t1\n")
	if _, err := s.CommitAll(bg, repo, task.Path, "t1", Trailers{Task: "t1", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Merge(bg, repo, integ.Path, integ.Branch, task.Branch); err != nil {
		t.Fatal(err)
	}
	headHas(t, repo, integ.Branch, "feature.txt", "from t1")
	if out := tgit(t, repo, "branch", "--merged", integ.Branch, "--list", task.Branch); !strings.Contains(out, task.Branch) {
		t.Fatalf("task branch is not fully merged into integration: %q", out)
	}

	if err := s.RemoveWorktree(bg, repo, task.Path); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBranch(bg, repo, task.Branch); err != nil {
		t.Fatal(err)
	}
	if s.branchExists(bg, repo, task.Branch) {
		t.Fatal("task branch survived DeleteBranch")
	}
	headHas(t, repo, integ.Branch, "feature.txt", "from t1")

	// The integration worktree can be removed too, and then removed again
	// without harm: cleanup is repeatable.
	if err := s.RemoveWorktree(bg, repo, integ.Path); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveWorktree(bg, repo, integ.Path); err == nil {
		t.Fatal("removing an already removed worktree should report that it is not registered")
	} else if !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("second removal: %v", err)
	}
	headHas(t, repo, integ.Branch, "feature.txt", "from t1")
}

// Removal never reaches outside agentflow's own worktrees: the main checkout and
// a foreign path are refused and left exactly as they were.
func TestLifecycleRemoveNeverTouchesMainCheckoutOrForeignPaths(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	before := treeState(t, repo)
	foreign := t.TempDir()
	write(t, foreign, "keep.txt", "keep\n")
	for _, p := range []string{repo, foreign, filepath.Join(repo, "..")} {
		if err := s.RemoveWorktree(bg, repo, p); err == nil {
			t.Fatalf("RemoveWorktree(%q) was accepted", p)
		}
	}
	if got := treeState(t, repo); got != before {
		t.Fatalf("main checkout changed:\n--- before\n%s\n--- after\n%s", before, got)
	}
	if b, err := os.ReadFile(filepath.Join(foreign, "keep.txt")); err != nil || string(b) != "keep\n" {
		t.Fatalf("foreign directory was touched: %v %q", err, b)
	}
}

// A review worktree is a detached checkout of the requested revision under the
// worktree root, and it goes away cleanly.
func TestLifecycleReviewWorktreeIsDetachedAndRemovable(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt, err := s.AddReviewWorktree(bg, repo, "p", "r1", head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	if wt.Commit != head.Commit {
		t.Fatalf("review commit = %s, want %s", wt.Commit, head.Commit)
	}
	if got := tgit(t, wt.Path, "rev-parse", "HEAD"); got != head.Commit {
		t.Fatalf("review HEAD = %s, want %s", got, head.Commit)
	}
	if b := tgit(t, wt.Path, "branch", "--show-current"); b != "" {
		t.Fatalf("review worktree is on branch %q, want detached", b)
	}
	if err := s.RemoveWorktree(bg, repo, wt.Path); err != nil {
		t.Fatal(err)
	}
	if listed(t, repo, wt.Path) {
		t.Fatal("review worktree still registered after removal")
	}
	if _, err := s.AddReviewWorktree(bg, repo, "p", "r1", ""); err == nil {
		t.Fatal("a review without a revision was accepted")
	}
}

// Removing a task worktree never destroys uncommitted work. The worker commits
// finished work, so what is still uncommitted is usually unfinished: the
// worktree is refused, left exactly as it was, and stays registered. Once the
// work is committed (or discarded by the owner) the same call succeeds.
func TestLifecycleRemoveKeepsUncommittedWork(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head)
	write(t, wt.Path, "wip.txt", "unsaved work\n")
	write(t, wt.Path, "README.md", "edited tracked file\n")
	tgit(t, wt.Path, "add", "README.md")

	err := s.RemoveWorktree(bg, repo, wt.Path)
	if !errors.Is(err, ErrDirtyWorktree) {
		t.Fatalf("RemoveWorktree on a dirty worktree = %v, want ErrDirtyWorktree", err)
	}
	for f, want := range map[string]string{"wip.txt": "unsaved work\n", "README.md": "edited tracked file\n"} {
		if b, rerr := os.ReadFile(filepath.Join(wt.Path, f)); rerr != nil || string(b) != want {
			t.Fatalf("%s was disturbed by the refused removal: %v %q", f, rerr, b)
		}
	}
	if !listed(t, repo, wt.Path) {
		t.Fatal("a refused removal must leave the worktree registered")
	}

	// Committing the work makes the worktree removable, and nothing is lost.
	if _, err := s.CommitAll(bg, repo, wt.Path, "finish", Trailers{Task: "t1", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveWorktree(bg, repo, wt.Path); err != nil {
		t.Fatalf("clean worktree should be removable: %v", err)
	}
	headHas(t, repo, wt.Branch, "wip.txt", "unsaved work")
}

// Ignored files (build output, caches) are not work: a worktree that holds only
// those is removed normally, so finished tasks do not pile up worktrees.
func TestLifecycleIgnoredFilesDoNotBlockRemoval(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	write(t, repo, ".gitignore", "out/\n")
	tgit(t, repo, "add", ".gitignore")
	tgit(t, repo, "commit", "-q", "-m", "ignore out")
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head)
	write(t, wt.Path, "out/build.bin", "artifact\n")
	if err := s.RemoveWorktree(bg, repo, wt.Path); err != nil {
		t.Fatalf("worktree with only ignored files was refused: %v", err)
	}
	if listed(t, repo, wt.Path) {
		t.Fatal("worktree still registered")
	}
}

// Review worktrees are disposable and always go, dirty or not; the force path
// refuses anything that is not a review worktree.
func TestLifecycleReviewWorktreeForceRemoved(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	rv, err := s.AddReviewWorktree(bg, repo, "p", "r1", head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	write(t, rv.Path, "scratch.txt", "left by a build\n")
	if err := s.RemoveWorktree(bg, repo, rv.Path); !errors.Is(err, ErrDirtyWorktree) {
		t.Fatalf("plain removal of a dirty review worktree = %v, want ErrDirtyWorktree", err)
	}
	if err := s.RemoveReviewWorktree(bg, repo, rv.Path); err != nil {
		t.Fatal(err)
	}
	if listed(t, repo, rv.Path) {
		t.Fatal("review worktree still registered")
	}
	task := engineTask(t, s, repo, "t2", head)
	write(t, task.Path, "wip.txt", "keep\n")
	if err := s.RemoveReviewWorktree(bg, repo, task.Path); err == nil {
		t.Fatal("RemoveReviewWorktree accepted a task worktree")
	}
	if b, rerr := os.ReadFile(filepath.Join(task.Path, "wip.txt")); rerr != nil || string(b) != "keep\n" {
		t.Fatalf("task worktree was disturbed: %v %q", rerr, b)
	}
}
