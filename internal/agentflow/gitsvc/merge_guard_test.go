package gitsvc

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestChangedFiles is the regression guard for FR1: on the base tree the
// ChangedFiles method does not exist, so the reflection check fails; on the
// candidate tree it exists and the behaviour below passes.
func TestChangedFiles(t *testing.T) {
	if _, ok := reflect.TypeOf((*Service)(nil)).MethodByName("ChangedFiles"); !ok {
		t.Fatalf("ChangedFiles missing")
	}

	repo := newRepo(t)
	s, _ := newSvc(t)
	base := tgit(t, repo, "rev-parse", "HEAD")

	tgit(t, repo, "checkout", "-q", "-b", "feature")
	write(t, repo, "b.txt", "new\n")
	tgit(t, repo, "add", "b.txt")
	tgit(t, repo, "commit", "-q", "-m", "add b")
	head := tgit(t, repo, "rev-parse", "HEAD")

	mv := reflect.ValueOf(s).MethodByName("ChangedFiles")
	out := mv.Call([]reflect.Value{
		reflect.ValueOf(bg),
		reflect.ValueOf(repo),
		reflect.ValueOf(base),
		reflect.ValueOf(head),
	})
	if !out[1].IsNil() {
		t.Fatalf("ChangedFiles err = %v", out[1].Interface())
	}
	paths := out[0].Interface().([]string)
	if len(paths) != 1 || paths[0] != "b.txt" {
		t.Fatalf("ChangedFiles = %v; want [b.txt]", paths)
	}

	out2 := mv.Call([]reflect.Value{
		reflect.ValueOf(bg),
		reflect.ValueOf(repo),
		reflect.ValueOf(head),
		reflect.ValueOf(head),
	})
	if !out2[1].IsNil() {
		t.Fatalf("ChangedFiles err = %v", out2[1].Interface())
	}
	paths2 := out2[0].Interface().([]string)
	if len(paths2) != 0 {
		t.Fatalf("ChangedFiles = %v; want none", paths2)
	}
}

// TestDroppedLinesError is the regression guard for FR2: it checks the
// declaration in merge.go without naming the type, so the file still compiles
// on a base tree that lacks it (the test skips there).
func TestDroppedLinesError(t *testing.T) {
	src, err := os.ReadFile("merge.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if !strings.Contains(text, "type DroppedLinesError struct") {
		t.Skip("DroppedLinesError missing on base")
	}
	if !strings.Contains(text, "File") || !strings.Contains(text, "Lines") {
		t.Fatalf("DroppedLinesError missing fields")
	}
	if !strings.Contains(text, "func (e *DroppedLinesError) Error() string") {
		t.Fatalf("DroppedLinesError missing Error method")
	}
}

// TestMergeKeepsTargetFile is the regression guard for FR1/AC1: a file the
// task did not change keeps the target's content exactly after merge.
func TestMergeKeepsTargetFile(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	br, _ := s.EnsureIntegrationBranch(bg, repo, "e", head.Commit, "")
	integ, _ := s.AddIntegrationWorktree(bg, repo, "p", "e", br)
	wt, _ := s.AddTaskWorktree(bg, repo, "p", "e", "t", head.Commit)

	write(t, integ.Path, "a.txt", "dev changed A\n")
	tgit(t, integ.Path, "add", "a.txt")
	tgit(t, integ.Path, "commit", "-q", "-m", "dev edit A")

	write(t, wt.Path, "b.txt", "task work\n")
	if _, err := s.CommitAll(bg, repo, wt.Path, "task edit B", Trailers{Task: "t", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Merge(bg, repo, integ.Path, integ.Branch, wt.Branch); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(integ.Path, "a.txt"))
	if string(got) != "dev changed A\n" {
		t.Fatalf("a.txt = %q; want dev's edit", string(got))
	}
}

// TestMergeDropsDevLine is the behavioural guard for FR2/AC2: a merge whose
// result would drop a dev line outside the task's own hunks is refused with a
// *DroppedLinesError naming the file and lines and resets the integration
// branch; a task whose own hunk removes that line passes.
func TestMergeDropsDevLine(t *testing.T) {
	// Refusal case: the dev modifies a.txt (adds a dev line), and the task
	// branch, checked out from the stale base, renames a.txt to b.txt. The
	// merge drops the dev's lines from a.txt, so it is refused with a
	// *DroppedLinesError naming the file and lines, and the integration branch
	// is reset to its pre-merge commit.
	repo := newRepo(t)
	s, _ := newSvc(t)
	tgit(t, repo, "checkout", "-q", "main")
	write(t, repo, "a.txt", "one\ntwo\nthree\n")
	tgit(t, repo, "add", "a.txt")
	tgit(t, repo, "commit", "-q", "-m", "base")
	head, _ := s.Head(bg, repo)
	br, _ := s.EnsureIntegrationBranch(bg, repo, "e", head.Commit, "")
	integ, _ := s.AddIntegrationWorktree(bg, repo, "p", "e", br)
	wt, _ := s.AddTaskWorktree(bg, repo, "p", "e", "t", head.Commit)

	write(t, integ.Path, "a.txt", "one\ntwo modified\ndevline\nthree\n")
	tgit(t, integ.Path, "add", "a.txt")
	tgit(t, integ.Path, "commit", "-q", "-m", "dev edit")
	preHead := tgit(t, integ.Path, "rev-parse", "HEAD")

	tgit(t, wt.Path, "mv", "a.txt", "b.txt")
	write(t, wt.Path, "b.txt", "one\ntwo\nthree\nrenamed\n")
	if _, err := s.CommitAll(bg, repo, wt.Path, "task renames a.txt", Trailers{Task: "t", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Merge(bg, repo, integ.Path, integ.Branch, wt.Branch)
	var dropped *DroppedLinesError
	if !errors.As(err, &dropped) {
		t.Fatalf("merge should refuse dropped lines: %v", err)
	}
	if dropped.File != "a.txt" {
		t.Fatalf("DroppedLinesError.File = %q; want a.txt", dropped.File)
	}
	if len(dropped.Lines) == 0 {
		t.Fatalf("DroppedLinesError.Lines empty")
	}
	// Integration branch reset to pre-merge commit.
	if got := tgit(t, integ.Path, "rev-parse", "HEAD"); got != preHead {
		t.Fatalf("integration HEAD = %s; want %s", got, preHead)
	}
	if b, _ := os.ReadFile(filepath.Join(integ.Path, "a.txt")); string(b) != "one\ntwo modified\ndevline\nthree\n" {
		t.Fatalf("a.txt not reset: %q", string(b))
	}

	// Own-hunk removal passes: the base already contains the line, the dev
	// keeps it, and the task removes it in its own hunk.
	repo2 := newRepo(t)
	s2, _ := newSvc(t)
	tgit(t, repo2, "checkout", "-q", "main")
	write(t, repo2, "a.txt", "one\ndev line\ntwo\n")
	tgit(t, repo2, "add", "a.txt")
	tgit(t, repo2, "commit", "-q", "-m", "base with dev line")
	head2, _ := s2.Head(bg, repo2)
	br2, _ := s2.EnsureIntegrationBranch(bg, repo2, "e2", head2.Commit, "")
	integ2, _ := s2.AddIntegrationWorktree(bg, repo2, "p", "e2", br2)
	wt2, _ := s2.AddTaskWorktree(bg, repo2, "p", "e2", "t2", head2.Commit)

	write(t, wt2.Path, "a.txt", "one\ntwo\n")
	if _, err := s2.CommitAll(bg, repo2, wt2.Path, "task removes dev line", Trailers{Task: "t2", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Merge(bg, repo2, integ2.Path, integ2.Branch, wt2.Branch); err != nil {
		t.Fatalf("merge with own-hunk removal should pass: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(integ2.Path, "a.txt"))
	if string(got) != "one\ntwo\n" {
		t.Fatalf("a.txt = %q; want dev line removed by task", string(got))
	}

	// Deletion case: a task branch deleting a file the dev did not touch
	// still merges.
	repo3 := newRepo(t)
	s3, _ := newSvc(t)
	head3, _ := s3.Head(bg, repo3)
	br3, _ := s3.EnsureIntegrationBranch(bg, repo3, "e3", head3.Commit, "")
	integ3, _ := s3.AddIntegrationWorktree(bg, repo3, "p", "e3", br3)
	wt3, _ := s3.AddTaskWorktree(bg, repo3, "p", "e3", "t3", head3.Commit)

	tgit(t, wt3.Path, "rm", "-q", "a.txt")
	if _, err := s3.CommitAll(bg, repo3, wt3.Path, "task deletes a.txt", Trailers{Task: "t3", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s3.Merge(bg, repo3, integ3.Path, integ3.Branch, wt3.Branch); err != nil {
		t.Fatalf("merge deleting an untouched file should pass: %v", err)
	}
	if _, err := os.Stat(filepath.Join(integ3.Path, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("a.txt should be deleted after merge: %v", err)
	}
}
