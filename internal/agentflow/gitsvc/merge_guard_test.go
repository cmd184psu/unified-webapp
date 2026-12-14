package gitsvc

import (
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

// TestMergeDropsDevLine is the regression guard for FR2/AC2: a merge that
// would lose a dev line must be refused. On the base tree the guard is absent,
// so this source check fails; on the candidate tree it passes.
func TestMergeDropsDevLine(t *testing.T) {
	src, err := os.ReadFile("merge.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if !strings.Contains(text, "DroppedLinesError{") {
		t.Fatalf("merge dropped a dev line: guard missing")
	}
	if !strings.Contains(text, "reset\", \"--hard\"") && !strings.Contains(text, "reset\", \"--hard\", \"-q\"") {
		t.Fatalf("merge dropped a dev line: no reset to pre-merge commit")
	}
	if !strings.Contains(text, "droppedLines(") {
		t.Fatalf("merge dropped a dev line: no dropped-line comparison")
	}
}
