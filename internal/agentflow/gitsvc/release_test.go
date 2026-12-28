package gitsvc

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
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
				tgit(t, wt, "add", "a.txt")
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
	if _, err := s.PrepareRelease(bg, repo, target, source); !errors.Is(err, ErrReleaseConflict) || !namesFiles(err) {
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

// The helper is a distinct process so normal service mutexes cannot hide a
// broken cross-process lock or simulate what happens to flock after SIGKILL.
func TestReleaseReservationCrashHelper(t *testing.T) {
	root := os.Getenv("AGENTFLOW_TEST_RELEASE_ROOT")
	if root == "" {
		t.Skip("subprocess only")
	}
	s, err := New(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "repo")
	if _, err := s.reserveRelease(bg, repo, "feature/release", true); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("AGENTFLOW_TEST_AFTER_RELEASE") == "1" {
		tgit(t, repo, "update-ref", "refs/heads/feature/release", os.Getenv("AGENTFLOW_TEST_RELEASE_COMMIT"))
	}
	if err := os.WriteFile(filepath.Join(root, "acquired"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Minute)
}

func TestReleaseReservationSurvivesProcessDeathBeforeAndAfterCAS(t *testing.T) {
	for _, after := range []bool{false, true} {
		t.Run(fmt.Sprint("after-", after), func(t *testing.T) {
			_, repo, target, source := releaseFixture(t)
			root := filepath.Dir(repo)
			s, _ := New(filepath.Join(root, "data"))
			c, err := s.PrepareRelease(bg, repo, target, source)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestReleaseReservationCrashHelper$")
			cmd.Env = append(os.Environ(), "AGENTFLOW_TEST_RELEASE_ROOT="+root, "AGENTFLOW_TEST_RELEASE_COMMIT="+c.Commit)
			if after {
				cmd.Env = append(cmd.Env, "AGENTFLOW_TEST_AFTER_RELEASE=1")
			}
			var output bytes.Buffer
			cmd.Stderr = &output
			cmd.Stdout = &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waited := false
			defer func() {
				if !waited {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(root, "acquired")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
					waited = true
					t.Fatalf("helper failed to reserve: %s", output.String())
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err = s.AdvanceRelease(bg, repo, target, source, c); !errors.Is(err, ErrReleaseCheckedOut) {
				t.Fatalf("took live reservation: %v", err)
			}
			if err = cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			waited = true
			if err = s.AdvanceRelease(bg, repo, target, source, c); err != nil {
				t.Fatalf("could not recover orphan: %v", err)
			}
			if got := tgit(t, repo, "rev-parse", target); got != c.Commit {
				t.Fatalf("release tip %s", got)
			}
			list, err := s.listWorktrees(bg, repo)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range list {
				if w.Branch == target {
					t.Fatalf("orphan checkout left at %s", w.Path)
				}
			}
		})
	}
}

func TestReleaseReservationPreservesUnexpectedFiles(t *testing.T) {
	s, repo, target, source := releaseFixture(t)
	c, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil {
		t.Fatal(err)
	}
	closeReservation, err := s.reserveRelease(bg, repo, target, true)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.listWorktrees(bg, repo)
	if err != nil {
		t.Fatal(err)
	}
	var wt string
	for _, entry := range list {
		if entry.Branch == target {
			wt = entry.Path
		}
	}
	if wt == "" {
		t.Fatal("missing reservation")
	}
	write(t, wt, "operator-note", "keep")
	if err = closeReservation(); !errors.Is(err, ErrReleaseCheckedOut) {
		t.Fatalf("removed modified reservation: %v", err)
	}
	if err = s.AdvanceRelease(bg, repo, target, source, c); !errors.Is(err, ErrReleaseCheckedOut) {
		t.Fatalf("adopted modified reservation: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(wt, "operator-note")); err != nil || string(b) != "keep" {
		t.Fatalf("data changed: %q %v", b, err)
	}
}

// namesFiles says whether a release conflict tells which files clash and against which commit.
func namesFiles(err error) bool {
	var c *ReleaseConflictError
	return errors.As(err, &c) && len(c.Files) > 0 && peerObjectID(c.Base)
}
