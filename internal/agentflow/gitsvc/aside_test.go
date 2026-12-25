package gitsvc

import (
	"os"
	"path/filepath"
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

func TestLayDownBringsChangedNewAndDeletedFiles(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, err := s.Head(bg, repo)
	if err != nil {
		t.Fatal(err)
	}
	here, err := s.AddTaskWorktree(bg, repo, "p", "e1", "t1", head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	write(t, here.Path, "unfinished.txt", "first try\n")
	write(t, here.Path, "wrong.txt", "to be removed\n")
	sent, err := s.CommitAside(bg, repo, here.Path)
	if err != nil {
		t.Fatal(err)
	}
	there, err := s.ReadingCopy(bg, repo, "p", "step-1", sent)
	if err != nil {
		t.Fatal(err)
	}
	write(t, there.Path, "unfinished.txt", "finished\n")
	write(t, there.Path, "sub/new.txt", "new\n")
	tgit(t, there.Path, "rm", "-q", "--cached", "wrong.txt")
	if err := os.Remove(filepath.Join(there.Path, "wrong.txt")); err != nil {
		t.Fatal(err)
	}
	back, err := s.CommitAside(bg, repo, there.Path)
	if err != nil {
		t.Fatal(err)
	}
	branch := tgit(t, here.Path, "rev-parse", "HEAD")

	if err := s.LayDown(bg, repo, here.Path, back); err != nil {
		t.Fatal(err)
	}
	if got := tgit(t, here.Path, "status", "--porcelain", "-uall"); got != "?? sub/new.txt\n?? unfinished.txt" {
		t.Errorf("status:\n%s", got)
	}
	if got, _ := os.ReadFile(filepath.Join(here.Path, "unfinished.txt")); string(got) != "finished\n" {
		t.Errorf("unfinished.txt holds %q", got)
	}
	if after := tgit(t, here.Path, "rev-parse", "HEAD"); after != branch {
		t.Errorf("the branch moved from %s to %s", branch, after)
	}
}
