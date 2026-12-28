package gitsvc

import (
	"path/filepath"
	"strings"
	"testing"
)

type oneBranch struct {
	*Service
	repo, base, branch, dir string
	copy                    string
	made                    string
}

// newOneBranch is an effort's branch and a writer's copy, in which a.txt was written and committed.
func newOneBranch(t *testing.T) oneBranch {
	t.Helper()
	b := oneBranch{repo: newRepo(t)}
	b.Service, _ = newSvc(t)
	head, err := b.Head(bg, b.repo)
	if err != nil {
		t.Fatal(err)
	}
	b.base = head.Commit
	if b.branch, err = b.EnsureIntegrationBranch(bg, b.repo, "e1", b.base, ""); err != nil {
		t.Fatal(err)
	}
	integration, err := b.AddIntegrationWorktree(bg, b.repo, "p", "e1", b.branch)
	if err != nil {
		t.Fatal(err)
	}
	own, err := b.AddCopy(bg, b.repo, "p", "e1", "t1", b.base)
	if err != nil {
		t.Fatal(err)
	}
	b.dir, b.copy = integration.Path, own.Path
	putText(t, b.copy, "a.txt", "one\ntwo\n")
	putText(t, b.copy, "b.txt", "one\n")
	if b.made, err = b.CommitAll(bg, b.repo, b.copy, "work", Trailers{Task: "t1", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b oneBranch) git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := b.run(bg, dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func TestFileLengths(t *testing.T) {
	b := newOneBranch(t)
	got, err := b.FileLengths(bg, b.repo, b.made, []string{".txt"})
	if err != nil || got["a.txt"] != 2 || got["b.txt"] != 1 {
		t.Errorf("got %v (%v)", got, err)
	}
	if got, err := b.FileLengths(bg, b.repo, b.base, []string{".txt"}); err != nil || got["a.txt"] != 1 || got["b.txt"] != 0 {
		t.Errorf("before the work: %v (%v)", got, err)
	}
}

func TestMoveCopy(t *testing.T) {
	b := newOneBranch(t)
	putText(t, b.copy, "a.txt", "left behind\n")
	if err := b.MoveCopy(bg, b.repo, b.copy, b.base); err != nil {
		t.Fatal(err)
	}
	if at := b.git(t, b.copy, "rev-parse", "HEAD"); at != b.base {
		t.Errorf("the copy is at %s, want %s", at, b.base)
	}
	if err := b.MoveCopy(bg, b.repo, b.dir, b.made); err == nil {
		t.Error("the folder of the branch is no private copy and may not be moved")
	}
}

func TestPutFile(t *testing.T) {
	b := newOneBranch(t)
	if err := b.putFile(bg, b.dir, b.made, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if staged := b.git(t, b.dir, "diff", "--cached", "--name-only"); staged != "a.txt" {
		t.Errorf("put %q", staged)
	}
	if err := b.putFile(bg, b.dir, b.base, "a.txt"); err != nil || b.git(t, b.dir, "diff", "--cached", "--name-only") != "" {
		t.Errorf("a file that is not in the commit has to go (%v)", err)
	}
	if err := b.putFile(bg, b.dir, b.made, filepath.Join("..", "a.txt")); err == nil {
		t.Error("a file outside the project was taken")
	}
}

func TestCommitFiles(t *testing.T) {
	b := newOneBranch(t)
	if err := b.commitFiles(bg, b.dir, b.made, []string{"a.txt"}, "only a"); err != nil {
		t.Fatal(err)
	}
	if got := b.git(t, b.dir, "show", "--format=%s", "--name-only", "HEAD"); got != "only a\n\na.txt" {
		t.Errorf("the commit is %q", got)
	}
	head := b.git(t, b.dir, "rev-parse", "HEAD")
	if err := b.commitFiles(bg, b.dir, b.made, []string{"a.txt"}, "again"); err != nil || b.git(t, b.dir, "rev-parse", "HEAD") != head {
		t.Errorf("nothing is different, so there is nothing to commit (%v)", err)
	}
}

func TestDiffOfFiles(t *testing.T) {
	b := newOneBranch(t)
	got, err := b.DiffOfFiles(bg, b.repo, b.base, b.made, []string{"a.txt"})
	if err != nil || !strings.Contains(got, "+two") || strings.Contains(got, "b.txt") {
		t.Errorf("got %q (%v)", got, err)
	}
}
