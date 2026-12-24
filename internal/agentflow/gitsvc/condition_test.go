package gitsvc

import (
	"path/filepath"
	"testing"
)

func TestAF15_BranchContainsAndTip(t *testing.T) {
	repo := newRepo(t)
	tgit(t, repo, "checkout", "-q", "-b", "feature/base")
	write(t, repo, "base.txt", "base work\n")
	tgit(t, repo, "add", "-A")
	tgit(t, repo, "commit", "-q", "-m", "base work")
	tgit(t, repo, "checkout", "-q", "-b", "feature/turn-loop")
	write(t, repo, "turn.txt", "turn work\n")
	tgit(t, repo, "add", "-A")
	tgit(t, repo, "commit", "-q", "-m", "turn work")
	s, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	ok, err := s.BranchContains(bg, repo, "feature/turn-loop", "feature/base")
	if err != nil || !ok {
		t.Fatalf("feature/turn-loop should contain feature/base: %v %v", ok, err)
	}
	ok, err = s.BranchContains(bg, repo, "feature/base", "feature/turn-loop")
	if err != nil || ok {
		t.Fatalf("feature/base must not contain feature/turn-loop: %v %v", ok, err)
	}
	tip, err := s.BranchTip(bg, repo, "feature/turn-loop")
	if err != nil || tip != tgit(t, repo, "rev-parse", "feature/turn-loop") {
		t.Fatalf("tip = %q, %v", tip, err)
	}
}

// A local branch that is ahead of origin (hand merge not pushed) is the base
// for new efforts; a diverged origin still wins.
func TestBranchTipPrefersLocalWhenAheadOfOrigin(t *testing.T) {
	repo := newRepo(t)
	tgit(t, repo, "checkout", "-q", "-b", "dev")
	origin := tgit(t, repo, "rev-parse", "HEAD")
	tgit(t, repo, "update-ref", "refs/remotes/origin/dev", origin)
	s, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	if tip, err := s.BranchTip(bg, repo, "dev"); err != nil || tip != origin {
		t.Fatalf("equal tips: %q, %v", tip, err)
	}
	write(t, repo, "ahead.txt", "local only\n")
	tgit(t, repo, "add", "-A")
	tgit(t, repo, "commit", "-q", "-m", "local only")
	local := tgit(t, repo, "rev-parse", "HEAD")
	if tip, err := s.BranchTip(bg, repo, "dev"); err != nil || tip != local {
		t.Fatalf("local ahead: tip = %q, want local %q (%v)", tip, local, err)
	}
	// Diverged: origin has a commit local lacks. Origin wins.
	tgit(t, repo, "checkout", "-q", "-b", "other", origin)
	write(t, repo, "theirs.txt", "origin only\n")
	tgit(t, repo, "add", "-A")
	tgit(t, repo, "commit", "-q", "-m", "origin only")
	theirs := tgit(t, repo, "rev-parse", "HEAD")
	tgit(t, repo, "update-ref", "refs/remotes/origin/dev", theirs)
	if tip, err := s.BranchTip(bg, repo, "dev"); err != nil || tip != theirs {
		t.Fatalf("diverged: tip = %q, want origin %q (%v)", tip, theirs, err)
	}
}
