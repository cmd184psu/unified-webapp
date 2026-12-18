package gitsvc

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func requireCompleteMerge(t *testing.T) {
	t.Helper()
	if _, ok := reflect.TypeOf((*Service)(nil)).MethodByName("CompleteMerge"); !ok {
		t.Fatalf("CompleteMerge missing")
	}
}

func completeMerge(t *testing.T, s *Service, repo, wt string) {
	t.Helper()
	mv := reflect.ValueOf(s).MethodByName("CompleteMerge")
	out := mv.Call([]reflect.Value{reflect.ValueOf(bg), reflect.ValueOf(repo), reflect.ValueOf(wt)})
	if !out[0].IsNil() {
		t.Fatalf("CompleteMerge err = %v", out[0].Interface())
	}
}

func assertMergeCompleted(t *testing.T, wt string) {
	t.Helper()
	admin := tgit(t, wt, "rev-parse", "--absolute-git-dir")
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); err == nil {
		t.Fatal("MERGE_HEAD left behind")
	}
	if st := tgit(t, wt, "status", "--porcelain"); st != "" {
		t.Fatalf("worktree not clean: %q", st)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, "a.txt")); string(b) != "resolved\n" {
		t.Fatalf("a.txt = %q", string(b))
	}
}

// TestCompleteMerge: CompleteMerge stages the resolved files and creates the
// merge commit for an in-progress merge, and is a no-op otherwise.
func TestCompleteMerge(t *testing.T) {
	requireCompleteMerge(t)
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
	completeMerge(t, s, repo, t2.Path)
	assertMergeCompleted(t, t2.Path)
	// No-op when no merge is in progress.
	completeMerge(t, s, repo, t2.Path)
}
