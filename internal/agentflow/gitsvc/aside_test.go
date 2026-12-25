package gitsvc

import (
	"strings"
	"testing"
)

// What a task has written so far can be checked on another node: it becomes a commit there is no branch for, and the
// task's folder, its index and its branch stay as they are.
func TestCommitAsideLeavesTheWorktreeAlone(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, err := s.Head(bg, repo)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := s.AddTaskWorktree(bg, repo, "p", "e1", "t1", head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	write(t, wt.Path, "new.txt", "new\n")
	before := tgit(t, wt.Path, "status", "--porcelain") + tgit(t, repo, "for-each-ref", "refs/heads")

	commit, err := s.CommitAside(bg, repo, wt.Path)
	if err != nil {
		t.Fatal(err)
	}
	if got := tgit(t, repo, "show", commit+":new.txt"); strings.TrimSpace(got) != "new" {
		t.Errorf("the commit holds %q", got)
	}
	if got := strings.TrimSpace(tgit(t, repo, "rev-parse", commit+"^")); got != head.Commit {
		t.Errorf("parent %s, want %s", got, head.Commit)
	}
	if after := tgit(t, wt.Path, "status", "--porcelain") + tgit(t, repo, "for-each-ref", "refs/heads"); after != before {
		t.Errorf("the worktree or a branch changed:\n%s\nwas:\n%s", after, before)
	}
	if err := s.DropAside(bg, repo, commit); err != nil {
		t.Fatal(err)
	}
	if left := tgit(t, repo, "for-each-ref", asideRefs); strings.TrimSpace(left) != "" {
		t.Errorf("left behind: %s", left)
	}
}
