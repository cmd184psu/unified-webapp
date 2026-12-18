package gitsvc

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestCompleteMerge: CompleteMerge stages the resolved files and creates the
// merge commit for an in-progress merge, and is a no-op otherwise.
func TestCompleteMerge(t *testing.T) {
	if _, ok := reflect.TypeOf((*Service)(nil)).MethodByName("CompleteMerge"); !ok {
		t.Fatalf("CompleteMerge missing")
	}

	repo, s, t1, t2, integ := conflictSetup(t)
	if _, err := s.Merge(bg, repo, integ.Path, integ.Branch, t1.Branch); err != nil {
		t.Fatal(err)
	}
	files, err := s.PrepareConflictRepair(bg, repo, t2.Path, integ.Branch)
	if err != nil || len(files) != 1 || files[0] != "a.txt" {
		t.Fatalf("files=%v err=%v", files, err)
	}
	b, _ := os.ReadFile(filepath.Join(t2.Path, "a.txt"))
	if !strings.Contains(string(b), "<<<<<<<") {
		t.Fatalf("no conflict markers:\n%s", b)
	}
	write(t, t2.Path, "a.txt", "resolved\n")

	mv := reflect.ValueOf(s).MethodByName("CompleteMerge")
	out := mv.Call([]reflect.Value{reflect.ValueOf(bg), reflect.ValueOf(repo), reflect.ValueOf(t2.Path)})
	if !out[0].IsNil() {
		t.Fatalf("CompleteMerge err = %v", out[0].Interface())
	}

	admin := tgit(t, t2.Path, "rev-parse", "--absolute-git-dir")
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err == nil {
		t.Fatal("MERGE_HEAD left behind")
	}
	if st := tgit(t, t2.Path, "status", "--porcelain"); st != "" {
		t.Fatalf("worktree not clean: %q", st)
	}
	if b, _ := os.ReadFile(filepath.Join(t2.Path, "a.txt")); string(b) != "resolved\n" {
		t.Fatalf("a.txt = %q", string(b))
	}
	// No-op when no merge is in progress.
	out2 := mv.Call([]reflect.Value{reflect.ValueOf(bg), reflect.ValueOf(repo), reflect.ValueOf(t2.Path)})
	if !out2[0].IsNil() {
		t.Fatalf("CompleteMerge err = %v", out2[0].Interface())
	}
}
