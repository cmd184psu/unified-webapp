package gitsvc

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func releaseFixture(t *testing.T) (*Service, string, string, string) {
	t.Helper()
	repo := newRepo(t)
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target, source := "feature/release", "agentflow/accepted"
	tgit(t, repo, "branch", target, "main")
	wt := filepath.Join(t.TempDir(), "worker")
	tgit(t, repo, "worktree", "add", "-b", source, wt, "main")
	write(t, wt, "game.txt", "game\n")
	tgit(t, wt, "add", "game.txt")
	tgit(t, wt, "commit", "-m", "accepted change")
	return s, repo, target, source
}

func TestReleasePrepareAdvanceAndRetry(t *testing.T) {
	s, repo, target, source := releaseFixture(t)
	state := treeState(t, repo)
	c, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil || again != c {
		t.Fatalf("not deterministic %+v %v", again, err)
	}
	if tgit(t, repo, "rev-parse", target) != c.Base || tgit(t, repo, "show", "-s", "--format=%P", c.Commit) != c.Base+" "+c.Source {
		t.Fatal("branch moved or parents incorrect")
	}
	fake := c
	fake.Commit = c.Source
	if err = s.AdvanceRelease(bg, repo, target, source, fake); !errors.Is(err, ErrReleaseStale) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- s.AdvanceRelease(bg, repo, target, source, c) }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	if tgit(t, repo, "rev-parse", target) != c.Commit || tgit(t, repo, "show", target+":game.txt") != "game" || treeState(t, repo) != state {
		t.Fatal("release content or original working tree changed unexpectedly")
	}
	contained, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil || contained.Commit != c.Commit || contained.Base != c.Commit {
		t.Fatalf("contained %+v %v", contained, err)
	}
}

func TestReleaseProtectedAndMoved(t *testing.T) {
	for _, bad := range []string{"", "main", "Master", "HEAD", "refs/heads/safe", "agentflow/project", "agentflow-task/a/b", "/bad", "x//y", "-b", "a..b", "a.lock/foo", "foo/.hidden", "branch\nverify"} {
		if ValidateReleaseBranch(bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, which := range []string{"source", "target", "worktree", "reservation"} {
		t.Run(which, func(t *testing.T) {
			s, repo, target, source := releaseFixture(t)
			c, err := s.PrepareRelease(bg, repo, target, source)
			if err != nil {
				t.Fatal(err)
			}
			want := ErrReleaseStale
			switch which {
			case "source":
				tgit(t, repo, "update-ref", "refs/heads/"+source, c.Base, c.Source)
			case "target":
				tgit(t, repo, "update-ref", "refs/heads/"+target, c.Source, c.Base)
			case "worktree":
				wt := filepath.Join(t.TempDir(), "other")
				tgit(t, repo, "worktree", "add", wt, target)
				write(t, wt, "a.txt", "owner edits")
				want = ErrReleaseCheckedOut
			case "reservation":
				attempted := false
				s.argvHook = func(args []string) {
					for _, a := range args {
						if a == "update-ref" {
							attempted = true
							wt := filepath.Join(t.TempDir(), "contender")
							if _, err := s.raw(bg, repo, "worktree", "add", "--no-checkout", wt, target); err == nil {
								t.Fatal("second checkout succeeded")
							}
							break
						}
					}
				}
				if err := s.AdvanceRelease(bg, repo, target, source, c); err != nil || !attempted {
					t.Fatalf("reservation %v %v", attempted, err)
				}
				return
			}
			before := tgit(t, repo, "rev-parse", target)
			if err = s.AdvanceRelease(bg, repo, target, source, c); !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
			if tgit(t, repo, "rev-parse", target) != before {
				t.Fatal("stale candidate changed target")
			}
		})
	}
}

func TestReleaseConflictAndConfiguredDriver(t *testing.T) {
	s, repo, target, source := releaseFixture(t)
	wt := filepath.Join(t.TempDir(), "release")
	tgit(t, repo, "worktree", "add", wt, target)
	write(t, wt, "game.txt", "other\n")
	write(t, wt, ".gitattributes", "game.txt merge=local-driver\n")
	tgit(t, wt, "add", ".")
	tgit(t, wt, "commit", "-m", "other side")
	// A configured external merge driver must never run against the checkout.
	marker := filepath.Join(t.TempDir(), "driver-ran")
	tgit(t, repo, "config", "merge.local-driver.driver", "touch "+marker)
	if _, err := s.PrepareRelease(bg, repo, target, source); !errors.Is(err, ErrReleaseConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("driver marker: %v", err)
	}
}

func TestReleaseOwningOverrideAndAtomicSourcePin(t *testing.T) {
	s, repo, target, _ := releaseFixture(t)
	source, err := s.EnsureIntegrationBranch(bg, repo, "effort", "agentflow/accepted", "work/my-integration")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil {
		t.Fatal(err)
	}
	tgit(t, repo, "symbolic-ref", "refs/heads/alias", "refs/heads/"+target)
	if _, err = s.PrepareRelease(bg, repo, "alias", source); !errors.Is(err, ErrForbiddenRef) {
		t.Fatalf("symbolic alias accepted: %v", err)
	}
	if _, err = s.PrepareRelease(bg, repo, target, "main"); !errors.Is(err, ErrForbiddenRef) {
		t.Fatalf("unowned source accepted: %v", err)
	}
	injected := false
	s.argvHook = func(args []string) {
		if len(args) > 1 && args[len(args)-2] == "update-ref" && args[len(args)-1] == "--stdin" {
			injected = true
			tgit(t, repo, "update-ref", "refs/heads/"+source, c.Base, c.Source)
		}
	}
	if err = s.AdvanceRelease(bg, repo, target, source, c); !errors.Is(err, ErrReleaseStale) || !injected {
		t.Fatalf("source changed at transaction boundary: injected=%v err=%v", injected, err)
	}
	if got := tgit(t, repo, "rev-parse", target); got != c.Base {
		t.Fatalf("target moved to %s", got)
	}
}

func TestReleaseDetachedCheckoutUsesOriginalObject(t *testing.T) {
	s, repo, target, source := releaseFixture(t)
	c, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil {
		t.Fatal(err)
	}
	tgit(t, repo, "replace", c.Commit, c.Base)
	wt, err := s.AddReleaseWorktree(bg, repo, "p", "actual", c.Commit)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(wt.Path, "game.txt"))
	if err != nil || string(b) != "game\n" {
		t.Fatalf("candidate bytes = %q, %v", b, err)
	}
	if _, err = s.PrepareRelease(bg, repo, target, source); !errors.Is(err, ErrForbiddenRef) {
		t.Fatalf("replacement accepted: %v", err)
	}
	if err = s.AdvanceRelease(bg, repo, target, source, c); !errors.Is(err, ErrForbiddenRef) {
		t.Fatalf("advanced while replacement active: %v", err)
	}
	if _, err = s.AddReleaseWorktree(bg, repo, "p", "mutable", source); !errors.Is(err, ErrInvalidName) {
		t.Fatal(err)
	}
}

func TestReleaseAdoptOnlyPristineDetachedStage(t *testing.T) {
	s, repo, target, source := releaseFixture(t)
	c, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"clean", "tracked", "staged", "untracked", "ignored", "hidden", "branch", "wrong-tip", "redirected"} {
		t.Run(mode, func(t *testing.T) {
			wt, err := s.AddReleaseWorktree(bg, repo, "p", mode, c.Commit)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "tracked":
				write(t, wt.Path, "game.txt", "changed")
			case "staged":
				write(t, wt.Path, "game.txt", "changed")
				tgit(t, wt.Path, "add", "game.txt")
			case "untracked":
				write(t, wt.Path, "extra", "extra")
			case "ignored":
				tgit(t, repo, "config", "core.excludesFile", filepath.Join(repo, ".git", "exclude-demo"))
				write(t, repo, ".git/exclude-demo", "output\n")
				write(t, wt.Path, "output", "extra")
			case "hidden":
				tgit(t, wt.Path, "update-index", "--assume-unchanged", "game.txt")
				write(t, wt.Path, "game.txt", "changed")
			case "branch":
				tgit(t, wt.Path, "switch", "-c", "review-br")
			case "wrong-tip":
				tgit(t, wt.Path, "checkout", "--detach", c.Base)
			case "redirected":
				write(t, wt.Path, ".git", "gitdir: "+filepath.Join(repo, ".git")+"\n")
			}
			adopted, err := s.AddReleaseWorktree(bg, repo, "p", mode, c.Commit)
			if mode == "clean" {
				if err != nil || adopted != wt {
					t.Fatalf("adoption %+v %v", adopted, err)
				}
			} else if err == nil {
				t.Fatalf("adopted %s", mode)
			}
		})
	}
}
