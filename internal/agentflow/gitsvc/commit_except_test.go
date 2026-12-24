package gitsvc

import (
	"strings"
	"testing"
)

// CommitAllExcept commits everything but the named files: a job's own report files stay out of
// the commit that keeps its work.
func TestCommitAllExceptLeavesTheNamedFilesOut(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head)
	write(t, wt.Path, "work.txt", "kept\n")
	write(t, wt.Path, "DONE.txt", "report\n")
	write(t, wt.Path, "RESULT.json", "{}")
	commit, err := s.CommitAllExcept(bg, repo, wt.Path, "work", Trailers{Task: "t1", Attempt: 1}, []string{"DONE.txt", "RESULT.json", "BLOCKED.txt"})
	if err != nil {
		t.Fatal(err)
	}
	files := tgit(t, repo, "show", "--name-only", "--format=", commit)
	if strings.TrimSpace(files) != "work.txt" {
		t.Fatalf("the commit holds %q, want only work.txt", files)
	}
}

func TestCommitAllExceptWithOnlyExcludedFilesCommitsNothing(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head)
	write(t, wt.Path, "DONE.txt", "report\n")
	if _, err := s.CommitAllExcept(bg, repo, wt.Path, "work", Trailers{Task: "t1", Attempt: 1}, []string{"DONE.txt"}); err != ErrNothingToCommit {
		t.Fatalf("err = %v, want ErrNothingToCommit", err)
	}
}

// A tracked file with that name is left unstaged, never committed as a deletion or an edit.
func TestCommitAllExceptNeverStagesATrackedExcludedFile(t *testing.T) {
	repo := newRepo(t)
	write(t, repo, "RESULT.json", "old")
	tgit(t, repo, "add", "-A")
	tgit(t, repo, "-c", "user.name=a", "-c", "user.email=a@a", "commit", "-q", "-m", "track it")
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head)
	write(t, wt.Path, "RESULT.json", "edited")
	write(t, wt.Path, "work.txt", "kept\n")
	commit, err := s.CommitAllExcept(bg, repo, wt.Path, "work", Trailers{Task: "t1", Attempt: 1}, []string{"RESULT.json"})
	if err != nil {
		t.Fatal(err)
	}
	if files := strings.TrimSpace(tgit(t, repo, "show", "--name-only", "--format=", commit)); files != "work.txt" {
		t.Fatalf("the commit holds %q, want only work.txt", files)
	}
}
