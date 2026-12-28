package gitsvc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func putText(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Two writers work at the same time in copies without a branch. Each puts only its own file onto the one branch.
func TestTwoWritersPutTheirFilesOnOneBranch(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)
	br, err := s.EnsureIntegrationBranch(bg, repo, "e1", head.Commit, "")
	if err != nil {
		t.Fatal(err)
	}
	integ, err := s.AddIntegrationWorktree(bg, repo, "p", "e1", br)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct{ task, own string }{{"t1", "a.txt"}, {"t2", "b.txt"}} {
		cp, err := s.AddCopy(bg, repo, "p", "e1", w.task, head.Commit)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReuseCopy(bg, repo, "p", "e1", w.task); err != nil {
			t.Fatal(err)
		}
		putText(t, cp.Path, w.own, w.task+"\n")
		putText(t, cp.Path, "stray.txt", "not mine\n")
		made, err := s.CommitAll(bg, repo, cp.Path, "work", Trailers{Task: w.task, Attempt: 1})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.PutFiles(bg, repo, integ.Path, br, made, []string{w.own}, "work", Trailers{Task: w.task, Attempt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	files, err := s.FilesAt(bg, repo, br)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(files, " ")
	if !strings.Contains(all, "a.txt") || !strings.Contains(all, "b.txt") || strings.Contains(all, "stray") {
		t.Errorf("on the branch: %s", all)
	}
	out, err := s.run(bg, repo, "branch", "--format=%(refname:short)")
	if err != nil || strings.Contains(out, TaskBranch("e1", "t1")) {
		t.Errorf("branches %q %v", out, err)
	}
	if merges, err := s.run(bg, repo, "rev-list", "--merges", br); err != nil || merges != "" {
		t.Errorf("merges %q %v", merges, err)
	}
}
