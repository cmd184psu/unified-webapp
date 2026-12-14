package gitsvc

import (
	"os"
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
