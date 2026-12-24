package gitsvc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pubFixture is a repo on main with a local branch dev, a bare remote named origin, and a second clone standing in for the
// other node. dev is not pushed yet.
func pubFixture(t *testing.T) (s *Service, repo, remote, other string) {
	t.Helper()
	repo = newRepo(t)
	tgit(t, repo, "stash", "-u", "-q") // the fixture's dirty files would get in the way of commits made through worktrees
	s, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	remote = filepath.Join(t.TempDir(), "origin.git")
	tgit(t, filepath.Dir(remote), "init", "-q", "--bare", "-b", "main", remote)
	tgit(t, repo, "remote", "add", "origin", remote)
	tgit(t, repo, "push", "-q", "origin", "main")
	tgit(t, repo, "branch", "dev", "main")
	other = filepath.Join(t.TempDir(), "other")
	tgit(t, filepath.Dir(other), "clone", "-q", remote, other)
	return s, repo, remote, other
}

// commitOn adds a file commit to branch in repo without touching the main working tree.
func commitOn(t *testing.T, repo, branch, file, content string) string {
	t.Helper()
	wt := filepath.Join(t.TempDir(), "wt")
	tmp := "tmp-" + strings.ReplaceAll(branch, "/", "-")
	tgit(t, repo, "worktree", "add", "-q", "-b", tmp, wt, branch)
	write(t, wt, file, content)
	tgit(t, wt, "add", "-A")
	tgit(t, wt, "commit", "-q", "-m", "add "+file)
	sha := tgit(t, wt, "rev-parse", "HEAD")
	tgit(t, repo, "worktree", "remove", "--force", wt)
	tgit(t, repo, "branch", "-f", branch, tmp)
	tgit(t, repo, "branch", "-D", tmp)
	return sha
}

// otherPush commits on dev in the other clone and pushes it.
func otherPush(t *testing.T, other, file, content string) string {
	t.Helper()
	tgit(t, other, "fetch", "-q", "origin")
	tgit(t, other, "checkout", "-q", "-B", "dev", "origin/dev")
	write(t, other, file, content)
	tgit(t, other, "add", "-A")
	tgit(t, other, "commit", "-q", "-m", "other "+file)
	tgit(t, other, "push", "-q", "origin", "dev")
	return tgit(t, other, "rev-parse", "HEAD")
}

func TestPublishCreatesTheRemoteBranchThenSyncIsQuiet(t *testing.T) {
	s, repo, remote, _ := pubFixture(t)
	r, err := s.SyncRelease(bg, repo, "origin", "dev")
	if err != nil || r.Action != "remote-missing" {
		t.Fatalf("sync = %+v, %v", r, err)
	}
	tip, err := s.PublishRelease(bg, repo, "origin", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if got := tgit(t, remote, "rev-parse", "dev"); got != tip {
		t.Fatalf("remote dev = %s want %s", got, tip)
	}
	if r, err = s.SyncRelease(bg, repo, "origin", "dev"); err != nil || r.Action != "none" {
		t.Fatalf("sync after publish = %+v, %v", r, err)
	}
}

func TestSyncFastForwardsMergesAndStopsOnConflict(t *testing.T) {
	s, repo, _, other := pubFixture(t)
	if _, err := s.PublishRelease(bg, repo, "origin", "dev"); err != nil {
		t.Fatal(err)
	}
	// The other node pushes; this node is behind: fast-forward.
	theirs := otherPush(t, other, "r.txt", "remote\n")
	r, err := s.SyncRelease(bg, repo, "origin", "dev")
	if err != nil || r.Action != "fast-forward" || tgit(t, repo, "rev-parse", "dev") != theirs {
		t.Fatalf("fast-forward = %+v, %v", r, err)
	}
	// Both moved: merge, and the merge publishes as a fast-forward.
	commitOn(t, repo, "dev", "l.txt", "local\n")
	otherPush(t, other, "r2.txt", "remote two\n")
	r, err = s.SyncRelease(bg, repo, "origin", "dev")
	if err != nil || r.Action != "merged" {
		t.Fatalf("merge = %+v, %v", r, err)
	}
	for _, f := range []string{"l.txt", "r.txt", "r2.txt"} {
		if tgit(t, repo, "cat-file", "-t", "dev:"+f) != "blob" {
			t.Fatalf("merged dev lacks %s", f)
		}
	}
	if _, err := s.PublishRelease(bg, repo, "origin", "dev"); err != nil {
		t.Fatalf("publishing the merge: %v", err)
	}
	// Conflicting edits stop the sync and move nothing.
	commitOn(t, repo, "dev", "same.txt", "local side\n")
	otherPush(t, other, "same.txt", "remote side\n")
	before := tgit(t, repo, "rev-parse", "dev")
	if _, err = s.SyncRelease(bg, repo, "origin", "dev"); !errors.Is(err, ErrReleaseConflict) {
		t.Fatalf("conflict err = %v", err)
	}
	if tgit(t, repo, "rev-parse", "dev") != before {
		t.Fatal("a conflicting sync moved the branch")
	}
}

func TestPublishIsNeverForcedAndNeverMain(t *testing.T) {
	s, repo, _, other := pubFixture(t)
	if _, err := s.PublishRelease(bg, repo, "origin", "dev"); err != nil {
		t.Fatal(err)
	}
	otherPush(t, other, "r.txt", "remote\n")
	commitOn(t, repo, "dev", "l.txt", "local\n") // diverged and not synced
	if _, err := s.PublishRelease(bg, repo, "origin", "dev"); !errors.Is(err, ErrPublishRejected) {
		t.Fatalf("diverged push err = %v", err)
	}
	for _, b := range []string{"main", "master", "agentflow/effort-1"} {
		if _, err := s.PublishRelease(bg, repo, "origin", b); !errors.Is(err, ErrForbiddenRef) {
			t.Fatalf("publish %s err = %v", b, err)
		}
		if _, err := s.SyncRelease(bg, repo, "origin", b); !errors.Is(err, ErrForbiddenRef) {
			t.Fatalf("sync %s err = %v", b, err)
		}
	}
	for _, bad := range []string{"--upload-pack=x", "ssh://evil/x", "a b"} {
		if _, err := s.PublishRelease(bg, repo, bad, "dev"); !errors.Is(err, ErrInvalidName) {
			t.Fatalf("remote %q err = %v", bad, err)
		}
	}
}

func TestPublishRefusedByHookIsNotARejection(t *testing.T) {
	s, repo, remote, _ := pubFixture(t)
	write(t, remote, filepath.Join("hooks", "pre-receive"), "#!/bin/sh\necho 'pre-receive policy: push refused'\nexit 1\n")
	if err := os.Chmod(filepath.Join(remote, "hooks", "pre-receive"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := s.PublishRelease(bg, repo, "origin", "dev")
	if errors.Is(err, ErrPublishRejected) {
		t.Fatalf("a hook refusal must not look like a moved-ahead remote: %v", err)
	}
	if !errors.Is(err, ErrPublishRefused) {
		t.Fatalf("err = %v, want ErrPublishRefused", err)
	}
	if !strings.Contains(err.Error(), "pre-receive policy: push refused") {
		t.Fatalf("error does not carry the remote message: %v", err)
	}
}

func TestRetireMergedDeletesOnlyWhatIsMergedAndPublished(t *testing.T) {
	s, repo, remote, _ := pubFixture(t)
	mk := func(branch, file string) {
		tgit(t, repo, "branch", branch, "main")
		commitOn(t, repo, branch, file, file+"\n")
		tgit(t, repo, "push", "-q", "origin", branch)
	}
	mk("agentflow/effort-1", "e1.txt")
	tgit(t, repo, "branch", "agentflow-task/1/T001", "agentflow/effort-1") // a task branch is never a release source; it rides along
	tgit(t, repo, "push", "-q", "origin", "agentflow-task/1/T001")
	mk("agentflow/effort-2", "e2.txt") // never merged
	tgit(t, repo, "branch", "feature/mine", "main")
	commitOn(t, repo, "feature/mine", "m.txt", "mine\n")
	tgit(t, repo, "push", "-q", "origin", "feature/mine")
	c, err := s.PrepareRelease(bg, repo, "dev", "agentflow/effort-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceRelease(bg, repo, "dev", "agentflow/effort-1", c); err != nil {
		t.Fatal(err)
	}
	all := []string{"agentflow/effort-1", "agentflow-task/1/T001", "agentflow/effort-2", "feature/mine", "main", "dev"}

	// dev is not published yet: the local branches go, the remote copies stay.
	got, err := s.RetireMerged(bg, repo, "dev", "origin", all)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Local, ",") != "agentflow-task/1/T001,agentflow/effort-1" || len(got.Remote) != 0 {
		t.Fatalf("unpublished: %+v", got)
	}
	if !strings.Contains(got.Skipped["remote:agentflow/effort-1"], "not published") {
		t.Fatalf("remote copy was not held back: %+v", got.Skipped)
	}
	if tgit(t, remote, "rev-parse", "--verify", "agentflow/effort-1") == "" {
		t.Fatal("remote branch should still exist")
	}
	// Publish dev, then the remote copies of what is already gone locally can be retired.
	if _, err := s.PublishRelease(bg, repo, "origin", "dev"); err != nil {
		t.Fatal(err)
	}
	got, err = s.RetireMerged(bg, repo, "dev", "origin", all)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Remote, ",") != "agentflow-task/1/T001,agentflow/effort-1" {
		t.Fatalf("published: %+v", got)
	}
	// Left alone: unmerged, not agentflow's, protected.
	for _, b := range []string{"agentflow/effort-2", "feature/mine", "main", "dev"} {
		if got.Skipped[b] == "" && b != "agentflow/effort-2" && b != "feature/mine" {
			t.Fatalf("%s should have been skipped: %+v", b, got.Skipped)
		}
		tgit(t, repo, "rev-parse", "--verify", b)
		tgit(t, remote, "rev-parse", "--verify", b)
	}
	if !strings.Contains(got.Skipped["agentflow/effort-2"], "not merged") || !strings.Contains(got.Skipped["feature/mine"], "not created") {
		t.Fatalf("reasons: %+v", got.Skipped)
	}
	if out := tgit(t, remote, "for-each-ref", "--format=%(refname:short)", "refs/heads/agentflow"); strings.Contains(out, "effort-1") {
		t.Fatalf("remote still has effort-1: %s", out)
	}
}

func TestAdoptBranchLetsAgentflowWorkOnAndRetireAnExistingBranch(t *testing.T) {
	s, repo, remote, other := pubFixture(t)
	tgit(t, repo, "branch", "feature/audio", "main")
	commitOn(t, repo, "feature/audio", "music.txt", "tune\n")
	if _, err := s.EnsureIntegrationBranch(bg, repo, "7", "main", "feature/audio"); !errors.Is(err, ErrForeignBranch) {
		t.Fatalf("a foreign branch must be refused until adopted, got %v", err)
	}
	tip, err := s.AdoptBranch(bg, repo, "feature/audio", "")
	if err != nil || tip != tgit(t, repo, "rev-parse", "feature/audio") {
		t.Fatalf("adopt = %s, %v", tip, err)
	}
	if b, err := s.EnsureIntegrationBranch(bg, repo, "7", "main", "feature/audio"); err != nil || b != "feature/audio" {
		t.Fatalf("after adopting: %q, %v", b, err)
	}
	for _, b := range []string{"main", "dev", "master", "dev/x", "-x"} {
		if _, err := s.AdoptBranch(bg, repo, b, ""); err == nil {
			t.Fatalf("adopting %q must be refused", b)
		}
	}
	// A branch that exists only on the remote is fetched, then adopted.
	tgit(t, other, "checkout", "-q", "-b", "feature/sfx", "origin/main")
	write(t, other, "sfx.txt", "boom\n")
	tgit(t, other, "add", "-A")
	tgit(t, other, "commit", "-q", "-m", "sfx")
	tgit(t, other, "push", "-q", "origin", "feature/sfx")
	if _, err := s.AdoptBranch(bg, repo, "feature/sfx", ""); err == nil {
		t.Fatal("a remote-only branch needs a remote named")
	}
	if tip, err = s.AdoptBranch(bg, repo, "feature/sfx", "origin"); err != nil || tip != tgit(t, remote, "rev-parse", "feature/sfx") {
		t.Fatalf("adopt from remote = %s, %v", tip, err)
	}
	// Once merged into dev, an adopted branch retires like any other.
	c, err := s.PrepareRelease(bg, repo, "dev", "feature/audio")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceRelease(bg, repo, "dev", "feature/audio", c); err != nil {
		t.Fatal(err)
	}
	got, err := s.RetireMerged(bg, repo, "dev", "", []string{"feature/audio", "feature/sfx"})
	if err != nil || strings.Join(got.Local, ",") != "feature/audio" || got.Skipped["feature/sfx"] == "" {
		t.Fatalf("retire adopted = %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git", "refs", "agentflow", "owned", "feature", "audio")); err == nil {
		t.Fatal("the ownership marker should go with the branch")
	}
	if s.IsAdopted(bg, repo, "feature/audio") {
		t.Fatal("the adoption marker should go with the branch")
	}
	// Letting go of an adopted branch leaves the branch and its commits alone.
	sfx := tgit(t, repo, "rev-parse", "feature/sfx")
	if !s.IsAdopted(bg, repo, "feature/sfx") {
		t.Fatal("feature/sfx should still be adopted")
	}
	if err := s.ReleaseAdoption(bg, repo, "feature/sfx"); err != nil {
		t.Fatal(err)
	}
	if s.IsAdopted(bg, repo, "feature/sfx") || tgit(t, repo, "rev-parse", "feature/sfx") != sfx {
		t.Fatal("ReleaseAdoption must forget the marker and keep the branch")
	}
	if _, err := s.RetireMerged(bg, repo, "dev", "", []string{"feature/sfx"}); err != nil {
		t.Fatal(err)
	}
	tgit(t, repo, "rev-parse", "--verify", "feature/sfx")
}

// The release branch is checked out in the repository's own working copy, as it is for a project whose clone is also
// somebody's checkout. A sync that only fast-forwards must move the branch and the files together, not refuse.
func TestSyncFastForwardsACheckedOutReleaseBranch(t *testing.T) {
	s, repo, _, other := pubFixture(t)
	if _, err := s.PublishRelease(bg, repo, "origin", "dev"); err != nil {
		t.Fatal(err)
	}
	tgit(t, repo, "checkout", "-q", "dev")
	write(t, repo, "untracked.txt", "kept\n")
	theirs := otherPush(t, other, "r.txt", "remote\n")
	r, err := s.SyncRelease(bg, repo, "origin", "dev")
	if err != nil || r.Action != "fast-forward" {
		t.Fatalf("sync = %+v, %v", r, err)
	}
	if got := tgit(t, repo, "rev-parse", "dev"); got != theirs {
		t.Fatalf("dev at %s, want %s", got, theirs)
	}
	if got := tgit(t, repo, "rev-parse", "HEAD"); got != theirs {
		t.Fatalf("checkout at %s, want %s", got, theirs)
	}
	if _, err := os.Stat(filepath.Join(repo, "r.txt")); err != nil {
		t.Fatalf("files not updated: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "untracked.txt")); err != nil {
		t.Fatal("untracked file lost")
	}
}

// An edited tracked file in that working copy stops the sync, says so and names the edit, and moves nothing.
func TestSyncRefusesACheckedOutReleaseBranchWithEditsAndSaysWhy(t *testing.T) {
	s, repo, _, other := pubFixture(t)
	if _, err := s.PublishRelease(bg, repo, "origin", "dev"); err != nil {
		t.Fatal(err)
	}
	tgit(t, repo, "checkout", "-q", "dev")
	otherPush(t, other, "r.txt", "remote\n")
	before := tgit(t, repo, "rev-parse", "dev")
	write(t, repo, "a.txt", "edited\n")
	_, err := s.SyncRelease(bg, repo, "origin", "dev")
	if !errors.Is(err, ErrReleaseCheckoutUnclean) || !errors.Is(err, ErrReleaseCheckedOut) {
		t.Fatalf("err = %v, want an unclean checkout", err)
	}
	if !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("reason missing: %v", err)
	}
	if tgit(t, repo, "rev-parse", "dev") != before || tgit(t, repo, "rev-parse", "HEAD") != before {
		t.Fatal("a refused sync moved something")
	}
}
