package gitsvc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentflowWorktreesCountsDirtyFiles(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, err := s.Head(bg, repo)
	if err != nil {
		t.Fatal(err)
	}

	wt, err := s.AddTaskWorktree(bg, repo, "p", "e1", "t1", head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(filepath.Dir(outside), 0o755); err != nil {
		t.Fatal(err)
	}
	tgit(t, repo, "worktree", "add", "--detach", "--end-of-options", outside, head.Commit)
	write(t, outside, "outside-dirty.txt", "x\n")

	write(t, wt.Path, "dirty1.txt", "a\n")
	write(t, wt.Path, "dirty2.txt", "b\n")

	before := worktreeSnapshot(t, repo, wt.Path, outside)
	list, err := s.AgentflowWorktrees(bg, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("AgentflowWorktrees returned %d entries, want 1: %+v", len(list), list)
	}
	got := list[0]
	if got.Path != wt.Path {
		t.Fatalf("Path = %s, want %s", got.Path, wt.Path)
	}
	if got.Branch != wt.Branch || got.Detached {
		t.Fatalf("Branch = %q, Detached = %v, want %q, false", got.Branch, got.Detached, wt.Branch)
	}
	if n := s.CountUncommitted(bg, repo, got.Path); n != 2 {
		t.Fatalf("uncommitted files = %d, want 2", n)
	}
	if after := worktreeSnapshot(t, repo, wt.Path, outside); after != before {
		t.Fatalf("AgentflowWorktrees changed worktrees:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// worktreeSnapshot records the registered worktrees and every non-.git file and
// content under each dir, so a read-only call can be checked byte for byte.
func worktreeSnapshot(t *testing.T, repo string, dirs ...string) string {
	t.Helper()
	var lines []string
	lines = append(lines, "list "+tgit(t, repo, "worktree", "list", "--porcelain"))
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			lines = append(lines, p+" "+string(b))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return strings.Join(lines, "\n")
}

func TestWorktreeInternalLifecycleCreateListRemove(t *testing.T) {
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
	wt, err := s.AddTaskWorktree(bg, repo, "p", "e1", "t1", br)
	if err != nil {
		t.Fatal(err)
	}

	if integ.Path != filepath.Join(s.WorktreeRoot(), "p", "e1", "_integration") {
		t.Fatalf("integration path = %s", integ.Path)
	}
	if wt.Path != filepath.Join(s.WorktreeRoot(), "p", "e1", "t1") {
		t.Fatalf("task path = %s", wt.Path)
	}
	if wt.Branch != TaskBranch("e1", "t1") {
		t.Fatalf("task branch = %s", wt.Branch)
	}

	// both are registered with git
	if !listed(t, repo, integ.Path) {
		t.Fatal("integration worktree not registered")
	}
	if !listed(t, repo, wt.Path) {
		t.Fatal("task worktree not registered")
	}

	if err := s.RemoveWorktree(bg, repo, wt.Path); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveWorktree(bg, repo, integ.Path); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{wt.Path, integ.Path} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("directory remains: %s", p)
		}
		if listed(t, repo, p) {
			t.Fatalf("worktree still registered: %s", p)
		}
	}
}

func TestTaskWorktreeParentSymlinkEscapesRoot(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)

	// Make a parent directory under the worktree root a symlink that resolves
	// outside the root.
	outside := t.TempDir()
	if err := os.MkdirAll(s.WorktreeRoot(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.WorktreeRoot(), "p")); err != nil {
		t.Fatal(err)
	}
	_, err := s.AddTaskWorktree(bg, repo, "p", "e1", "t1", head.Commit)
	if err == nil {
		t.Fatal("expected ErrOutsideDataDir")
	}
	// nothing created outside via the symlink
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatalf("unexpected entries created outside: %v", entries)
	}
}

func TestAttachAnotherEffortsBranchRejected(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)

	br1, err := s.EnsureIntegrationBranch(bg, repo, "e1", head.Commit, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddIntegrationWorktree(bg, repo, "p", "e1", br1); err != nil {
		t.Fatal(err)
	}

	// another effort's integration branch
	br2 := "af/effort-e2"
	tgit(t, repo, "branch", br2, head.Commit)
	if _, err := s.AddIntegrationWorktree(bg, repo, "p", "e2", br2); err != nil {
		// creating worktree on a branch that exists is allowed in kind, but
		// the branch belongs to e2 here, so it should succeed for e2.
		t.Fatal(err)
	}
	// attempt to attach e1's branch to e2's checkout
	if _, err := s.AddIntegrationWorktree(bg, repo, "p", "e2", br1); err == nil {
		t.Fatal("expected error attaching another effort's branch")
	}

	// task branch rejected
	taskBr := TaskBranch("e1", "t1")
	tgit(t, repo, "branch", taskBr, head.Commit)
	if _, err := s.AddIntegrationWorktree(bg, repo, "p", "e2", taskBr); err == nil {
		t.Fatal("expected error attaching a task branch")
	}
}

func TestAddIntegrationWorktreeRejectsUnrelatedForeignAndTaskBranches(t *testing.T) {
	repo := newRepo(t)
	s, _ := newSvc(t)
	head, _ := s.Head(bg, repo)

	// unrelated branch
	unrelated := "feature/unrelated"
	tgit(t, repo, "branch", unrelated, head.Commit)
	// foreign-effort canonical branch (not checked out anywhere)
	foreign := "af/effort-other"
	tgit(t, repo, "branch", foreign, head.Commit)
	// task branch
	taskBr := TaskBranch("e1", "t1")
	tgit(t, repo, "branch", taskBr, head.Commit)

	for _, br := range []string{unrelated, foreign, taskBr} {
		// ensure destination slot is empty
		dst := filepath.Join(s.WorktreeRoot(), "p", "e2", "_integration")
		if _, err := os.Stat(dst); err == nil {
			t.Fatalf("destination slot not empty: %s", dst)
		}
		if _, err := s.AddIntegrationWorktree(bg, repo, "p", "e2", br); err == nil {
			t.Fatalf("expected rejection for branch %q", br)
		}
	}

	// valid integration setup must succeed
	br1, err := s.EnsureIntegrationBranch(bg, repo, "e1", head.Commit, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddIntegrationWorktree(bg, repo, "p", "e1", br1); err != nil {
		t.Fatal(err)
	}

	// legacy canonical branch is allowed
	legacy := "agentflow/effort-e3"
	tgit(t, repo, "branch", legacy, head.Commit)
	if _, err := s.AddIntegrationWorktree(bg, repo, "p", "e3", legacy); err != nil {
		t.Fatal(err)
	}

	// adopted (owned-ref) branch is allowed
	adopted := "work/adopted"
	tgit(t, repo, "branch", adopted, head.Commit)
	if _, err := s.AdoptBranch(bg, repo, adopted, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddIntegrationWorktree(bg, repo, "p", "e4", adopted); err != nil {
		t.Fatal(err)
	}
}

func TestWorktreeLifecycleNewlineDataDir(t *testing.T) {
	repo := newRepo(t)
	dir := filepath.Join(t.TempDir(), "data\nwithnewline")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	head, err := s.Head(bg, repo)
	if err != nil {
		t.Fatal(err)
	}

	br, err := s.EnsureIntegrationBranch(bg, repo, "e1", head.Commit, "")
	if err != nil {
		t.Fatal(err)
	}
	integ, err := s.AddIntegrationWorktree(bg, repo, "p", "e1", br)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := s.AddTaskWorktree(bg, repo, "p", "e1", "t1", br)
	if err != nil {
		t.Fatal(err)
	}

	// registered with git
	if _, err := s.registered(bg, repo, integ.Path); err != nil {
		t.Fatalf("integration not registered: %v", err)
	}
	if _, err := s.registered(bg, repo, wt.Path); err != nil {
		t.Fatalf("task not registered: %v", err)
	}

	if err := s.RemoveWorktree(bg, repo, wt.Path); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveWorktree(bg, repo, integ.Path); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{wt.Path, integ.Path} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("directory remains: %s", p)
		}
		if _, err := s.registered(bg, repo, p); err == nil {
			t.Fatalf("worktree still registered: %s", p)
		}
	}
}

// A legacy integration branch (agentflow/effort-113) belongs to the effort whose
// name is effort-113; another effort's branch is still refused.
func TestValidateIntegrationBranchAcceptsLegacyNameForm(t *testing.T) {
	for _, tc := range []struct {
		effort, branch string
		ok             bool
	}{
		{"effort-113", "agentflow/effort-113", true},
		{"effort-113", "af/effort-effort-113", true},
		{"113", "agentflow/effort-113", true},
		{"effort-113", "agentflow/effort-114", false},
		{"effort-113", "af/effort-114", false},
	} {
		err := validateIntegrationBranch(tc.effort, tc.branch)
		if (err == nil) != tc.ok {
			t.Errorf("validate(%q, %q) = %v, want ok=%v", tc.effort, tc.branch, err, tc.ok)
		}
	}
}
