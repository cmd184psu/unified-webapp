package gitsvc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readFile(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		return "missing"
	}
	return string(b)
}

// T9: what a task does not name is moved out of its copy and tracked files are put back. The files it
// names stay as the worker left them, one in a named folder included.
func TestSetAsideUnnamed(t *testing.T) {
	repo := newRepo(t)
	write(t, repo, "b.txt", "bee\n")
	write(t, repo, "gone.txt", "still here\n")
	tgit(t, repo, "add", "b.txt", "gone.txt")
	tgit(t, repo, "commit", "-q", "-m", "more")
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head).Path
	write(t, wt, "a.txt", "work\n")
	write(t, wt, "docs/new.txt", "work\n")
	write(t, wt, "b.txt", "not mine\n")
	write(t, wt, "tmp/notes.txt", "scratch\n")
	if err := os.Remove(filepath.Join(wt, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	aside := t.TempDir()
	left, err := s.SetAsideUnnamed(bg, repo, wt, []string{"a.txt", "docs"}, aside)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"b.txt", "gone.txt", "tmp/notes.txt"}; !slices.Equal(left, want) {
		t.Errorf("left out = %v, want %v", left, want)
	}
	for file, want := range map[string]string{
		"a.txt": "work\n", "docs/new.txt": "work\n", "b.txt": "bee\n", "gone.txt": "still here\n", "tmp/notes.txt": "missing",
	} {
		if got := readFile(t, wt, file); got != want {
			t.Errorf("%s = %q, want %q", file, got, want)
		}
	}
	if readFile(t, aside, "b.txt") != "not mine\n" || readFile(t, aside, "tmp/notes.txt") != "scratch\n" {
		t.Error("what was taken out is not kept")
	}
	if left, err = s.SetAsideUnnamed(bg, repo, wt, []string{"a.txt", "docs"}, aside); err != nil || len(left) != 0 {
		t.Errorf("a second pass = %v (%v), want nothing", left, err)
	}
}

// Files a merge brought in are staged and belong to other tasks: they stay, and so does an open clash.
func TestSetAsideUnnamedKeepsAMergeInProgress(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head).Path
	tgit(t, repo, "checkout", "-q", "-f", "-b", "tip")
	write(t, repo, "theirs.txt", "theirs\n")
	write(t, repo, "a.txt", "tip\n")
	tgit(t, repo, "add", "theirs.txt", "a.txt")
	tgit(t, repo, "commit", "-q", "-m", "tip")
	write(t, wt, "a.txt", "mine\n")
	if _, err := s.CommitAll(bg, repo, wt, "mine", Trailers{Task: "t1", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	clash, err := s.PrepareConflictRepair(bg, repo, wt, "tip")
	if err != nil || len(clash) != 1 {
		t.Fatalf("conflicts = %v (%v)", clash, err)
	}
	if left, err := s.SetAsideUnnamed(bg, repo, wt, []string{"other.txt"}, t.TempDir()); err != nil || len(left) != 0 {
		t.Errorf("left out = %v (%v), want nothing", left, err)
	}
	if readFile(t, wt, "theirs.txt") != "theirs\n" || !strings.Contains(readFile(t, wt, "a.txt"), "<<<<<<<") {
		t.Error("the merge in progress was disturbed")
	}
}

// T9: a commit of a task's work holds the files the task names and nothing a check left behind.
func TestCommitNamed(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head).Path
	write(t, wt, "a.txt", "work\n")
	write(t, wt, "coverage.out", "left by a test run\n")
	tr := Trailers{Task: "t1", Attempt: 1}
	sha, err := s.CommitNamed(bg, repo, wt, "work", tr, []string{"a.txt", "never-written.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if files := strings.TrimSpace(tgit(t, repo, "show", "--name-only", "--format=", sha)); files != "a.txt" {
		t.Errorf("the commit holds %q, want a.txt", files)
	}
	if _, err := s.CommitNamed(bg, repo, wt, "again", tr, []string{"a.txt"}); err != ErrNothingToCommit {
		t.Errorf("committing again = %v, want ErrNothingToCommit", err)
	}
	if err := os.Remove(filepath.Join(wt, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if sha, err = s.CommitNamed(bg, repo, wt, "drop it", tr, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if files := strings.TrimSpace(tgit(t, repo, "show", "--name-status", "--format=", sha)); files != "D\ta.txt" {
		t.Errorf("the second commit holds %q, want the deletion", files)
	}
}
