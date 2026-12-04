package gitsvc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The owner's own working copy has the release branch checked out.
func checkedOutFixture(t *testing.T) (*Service, string, string, string, string, ReleaseCandidate) {
	t.Helper()
	s, repo, target, source := releaseFixture(t)
	c, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil {
		t.Fatal(err)
	}
	human := filepath.Join(t.TempDir(), "human")
	tgit(t, repo, "worktree", "add", human, target)
	return s, repo, target, source, human, c
}

func TestReleaseAdvancesCleanHumanCheckout(t *testing.T) {
	s, repo, target, source, human, c := checkedOutFixture(t)
	write(t, human, "untracked.txt", "kept\n")
	if err := s.AdvanceRelease(bg, repo, target, source, c); err != nil {
		t.Fatal(err)
	}
	if got := tgit(t, repo, "rev-parse", target); got != c.Commit {
		t.Fatalf("branch %s, want %s", got, c.Commit)
	}
	if got := tgit(t, human, "rev-parse", "HEAD"); got != c.Commit {
		t.Fatalf("checkout at %s, want %s", got, c.Commit)
	}
	if _, err := os.Stat(filepath.Join(human, "game.txt")); err != nil {
		t.Fatalf("files not updated: %v", err)
	}
	if tgit(t, human, "status", "--porcelain", "--untracked-files=no") != "" {
		t.Fatal("checkout left dirty")
	}
	if _, err := os.Stat(filepath.Join(human, "untracked.txt")); err != nil {
		t.Fatal("untracked file lost")
	}
	// Retrying the same candidate is a no-op.
	if err := s.AdvanceRelease(bg, repo, target, source, c); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestReleaseRefusesUncleanHumanCheckout(t *testing.T) {
	for _, mode := range []string{"modified", "staged", "merging", "untracked-overlap", "moved"} {
		t.Run(mode, func(t *testing.T) {
			s, repo, target, source, human, c := checkedOutFixture(t)
			var want error = ErrReleaseCheckedOut
			switch mode {
			case "modified":
				write(t, human, "a.txt", "edited\n")
			case "staged":
				write(t, human, "a.txt", "edited\n")
				tgit(t, human, "add", "a.txt")
			case "merging":
				gd := tgit(t, human, "rev-parse", "--path-format=absolute", "--git-dir")
				write(t, gd, "MERGE_HEAD", c.Source+"\n")
			case "untracked-overlap":
				write(t, human, "game.txt", "mine\n")
			case "moved":
				write(t, human, "b.txt", "b\n")
				tgit(t, human, "add", "b.txt")
				tgit(t, human, "commit", "-m", "human commit")
				want = ErrReleaseStale
			}
			before := tgit(t, human, "rev-parse", "HEAD")
			err := s.AdvanceRelease(bg, repo, target, source, c)
			if !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
			if tgit(t, human, "rev-parse", "HEAD") != before {
				t.Fatal("checkout moved")
			}
			if mode == "untracked-overlap" {
				if b, _ := os.ReadFile(filepath.Join(human, "game.txt")); string(b) != "mine\n" {
					t.Fatal("untracked file overwritten")
				}
			}
		})
	}
}

func TestReleaseHumanCheckoutLookup(t *testing.T) {
	s, repo, target, _, human, _ := checkedOutFixture(t)
	if path, err := s.humanCheckout(bg, repo, target); err != nil || path != resolve(human) {
		t.Fatalf("human checkout %q %v", path, err)
	}
	if path, err := s.humanCheckout(bg, repo, "agentflow/none"); err != nil || path != "" {
		t.Fatalf("unexpected %q %v", path, err)
	}
}
