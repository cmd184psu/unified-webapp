package gitsvc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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

// CheckoutCandidate reads the candidate without writing anything back: no branch is
// created, attached or moved, and the checkout stays at the recorded commit (FR5).
func TestCandidateCheckoutIsReadOnly(t *testing.T) {
	s, repo, target, source := releaseFixture(t)
	state := treeState(t, repo)
	c, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil {
		t.Fatal(err)
	}
	tips := tgit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/")
	rc, err := s.CheckoutCandidate(bg, repo, "proj", "candidate", c)
	if err != nil {
		t.Fatal(err)
	}
	if got := tgit(t, rc.Path, "rev-parse", "HEAD"); got != c.Commit {
		t.Fatalf("candidate checkout at %s, want %s", got, c.Commit)
	}
	if got := tgit(t, rc.Path, "show", "HEAD:game.txt"); got != "game" {
		t.Fatalf("candidate content %q", got)
	}
	if got := tgit(t, rc.Path, "status", "--branch", "--porcelain"); !strings.HasPrefix(got, "## HEAD (no branch)") {
		t.Fatalf("candidate checkout is not detached: %q", got)
	}
	// Preparing a candidate writes only objects; reading it must not advance the release.
	if got := tgit(t, repo, "rev-parse", target); got != c.Base {
		t.Fatalf("release branch moved to %s, want %s", got, c.Base)
	}
	if got := tgit(t, repo, "rev-parse", source); got != c.Source {
		t.Fatalf("source branch moved to %s, want %s", got, c.Source)
	}
	if got := tgit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/"); got != tips {
		t.Fatalf("branches changed:\n%s\nwant\n%s", got, tips)
	}
	// Reusing the same checkout changes nothing either.
	again, err := s.CheckoutCandidate(bg, repo, "proj", "candidate", c)
	if err != nil || again != rc {
		t.Fatalf("reuse %+v %v", again, err)
	}
	if got := tgit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/"); got != tips {
		t.Fatalf("branches changed on reuse:\n%s", got)
	}
	if treeState(t, repo) != state {
		t.Fatal("main working tree changed")
	}
}

// AC1: after release_merged, reading the candidate still leaves every branch as the
// merge left it and the checkout at the candidate's recorded commit.
func TestCandidateCheckoutAfterReleaseMerged(t *testing.T) {
	s, repo, target, source := releaseFixture(t)
	c, err := s.PrepareRelease(bg, repo, target, source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceRelease(bg, repo, target, source, c); err != nil {
		t.Fatal(err)
	}
	tips := tgit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/")
	rc, err := s.CheckoutCandidate(bg, repo, "proj", "merged", c)
	if err != nil {
		t.Fatal(err)
	}
	if got := tgit(t, rc.Path, "rev-parse", "HEAD"); got != c.Commit {
		t.Fatalf("candidate checkout at %s, want %s", got, c.Commit)
	}
	if got := tgit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/"); got != tips {
		t.Fatalf("branches changed after release_merged:\n%s\nwant\n%s", got, tips)
	}
	if got := tgit(t, repo, "rev-parse", target); got != c.Commit {
		t.Fatalf("release branch at %s, want %s", got, c.Commit)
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
