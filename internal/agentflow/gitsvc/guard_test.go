package gitsvc

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A review seat deleted the files it was reviewing, committed, wiped the reflog and pruned. Every
// file has to come back, including ones git never stored.
func TestFileGuardRestoresWhatAReviewChanged(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head)
	write(t, wt.Path, "t1.txt", "the worker's edit\n")
	write(t, wt.Path, "new_test.go", "the worker's new file\n")
	write(t, wt.Path, "other.txt", "another new file\n")
	file := filepath.Join(t.TempDir(), "guard.json")
	g, err := s.GuardFiles(bg, repo, wt.Path, file)
	if err != nil {
		t.Fatal(err)
	}
	if changed, added, err := s.Damage(bg, repo, wt.Path, g); err != nil || len(changed)+len(added) != 0 {
		t.Fatalf("untouched worktree: %v %v %v", changed, added, err)
	}

	tgit(t, wt.Path, "add", "new_test.go")
	tgit(t, wt.Path, "rm", "-q", "-f", "new_test.go")
	if err := os.Remove(filepath.Join(wt.Path, "other.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, wt.Path, "t1.txt", "the reviewer's edit\n")
	write(t, wt.Path, "leftover.log", "from a test run\n")
	tgit(t, wt.Path, "reflog", "expire", "--expire=now", "--all")
	tgit(t, wt.Path, "gc", "-q", "--prune=now")

	// A guard read back from disk, as after a restart, is the same guard.
	g, err = s.GuardFiles(bg, repo, wt.Path, file)
	if err != nil {
		t.Fatal(err)
	}
	aside := t.TempDir()
	changed, err := s.RestoreFiles(bg, repo, wt.Path, g, aside)
	if err != nil || !slices.Equal(changed, []string{"new_test.go", "other.txt", "t1.txt"}) {
		t.Fatalf("changed %v %v", changed, err)
	}
	for name, want := range map[string]string{"t1.txt": "the worker's edit\n", "new_test.go": "the worker's new file\n", "other.txt": "another new file\n"} {
		if b, err := os.ReadFile(filepath.Join(wt.Path, name)); err != nil || string(b) != want {
			t.Fatalf("%s = %q %v", name, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(wt.Path, "leftover.log")); err == nil {
		t.Fatal("the file that appeared is still there")
	}
	for name, want := range map[string]string{"t1.txt": "the reviewer's edit\n", "leftover.log": "from a test run\n"} {
		if b, err := os.ReadFile(filepath.Join(aside, name)); err != nil || string(b) != want {
			t.Fatalf("set aside %s = %q %v", name, b, err)
		}
	}
}

// A file that was clean when the guard was taken comes back from HEAD.
func TestFileGuardRestoresACleanFile(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	wt := engineTask(t, s, repo, "t1", head)
	g, err := s.GuardFiles(bg, repo, wt.Path, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(wt.Path, "t1.txt")); err != nil {
		t.Fatal(err)
	}
	changed, err := s.RestoreFiles(bg, repo, wt.Path, g, t.TempDir())
	if err != nil || !slices.Equal(changed, []string{"t1.txt"}) {
		t.Fatalf("changed %v %v", changed, err)
	}
	if b, err := os.ReadFile(filepath.Join(wt.Path, "t1.txt")); err != nil || string(b) != "engine work\n" {
		t.Fatalf("%q %v", b, err)
	}
}
