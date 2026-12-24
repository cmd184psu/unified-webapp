package gitsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrCandidateMoved reports that creating a read-only candidate checkout would have
// changed a branch; the checkout is abandoned instead.
var ErrCandidateMoved = errors.New("gitsvc: read-only candidate checkout moved a branch")

// ReadOnlyCandidate is a detached working copy of a release candidate. It has no
// branch of its own, so reading the candidate can never advance the release.
type ReadOnlyCandidate struct {
	Path   string
	Commit string
}

// branchTips snapshots every local branch tip, sorted by refname, for a before and
// after comparison around a read-only operation.
func (s *Service) branchTips(ctx context.Context, repo string) (string, error) {
	return s.releaseGit(ctx, repo, nil, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/")
}

// CheckoutCandidate checks the candidate's exact commit out detached under
// <worktree_root>/<project>/_candidates/<name>, reusing an existing clean checkout of
// the same commit. Nothing is written back: no branch is created, attached or moved,
// and the call refuses the work if a branch tip differs afterwards. The commit is
// resolved with releaseGit, so replacement refs and implicit fetches cannot change
// what is checked out.
func (s *Service) CheckoutCandidate(ctx context.Context, repo, project, name string, c ReleaseCandidate) (ReadOnlyCandidate, error) {
	if !peerObjectID(c.Base) || !peerObjectID(c.Source) || !peerObjectID(c.Commit) {
		return ReadOnlyCandidate{}, ErrInvalidName
	}
	if err := validName("project", project); err != nil {
		return ReadOnlyCandidate{}, err
	}
	if err := validName("candidate", name); err != nil {
		return ReadOnlyCandidate{}, err
	}
	path := filepath.Join(s.WorktreeRoot(), project, "_candidates", name)
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	if resolve(path) != path || !s.underRoot(path) {
		return ReadOnlyCandidate{}, ErrOutsideDataDir
	}
	before, err := s.branchTips(ctx, repo)
	if err != nil {
		return ReadOnlyCandidate{}, err
	}
	commit, err := s.releaseGit(ctx, repo, nil, "rev-parse", "--verify", "--end-of-options", c.Commit+"^{commit}")
	if err != nil {
		return ReadOnlyCandidate{}, err
	}
	if commit != c.Commit {
		return ReadOnlyCandidate{}, ErrReleaseStale
	}
	if _, err := os.Lstat(path); err == nil {
		if _, err := s.reuseReleaseCheckout(ctx, repo, path, commit); err != nil {
			return ReadOnlyCandidate{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return ReadOnlyCandidate{}, err
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return ReadOnlyCandidate{}, err
		}
		if _, err := s.releaseGit(ctx, repo, nil, "worktree", "add", "--detach", "--end-of-options", path, commit); err != nil {
			return ReadOnlyCandidate{}, err
		}
	}
	head, err := s.releaseGitIn(ctx, repo, path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return ReadOnlyCandidate{}, err
	}
	if head != commit {
		return ReadOnlyCandidate{}, ErrReleaseStale
	}
	after, err := s.branchTips(ctx, repo)
	if err != nil {
		return ReadOnlyCandidate{}, err
	}
	if before != after {
		return ReadOnlyCandidate{}, ErrCandidateMoved
	}
	return ReadOnlyCandidate{Path: path, Commit: commit}, nil
}

// humanCheckout returns the working copy that has branch checked out when it is not one of Agentflow's own
// worktrees, or "" when there is none. Agentflow's worktrees live under WorktreeRoot; a release reservation there
// is busy, not a person's checkout, and keeps its own handling.
func (s *Service) humanCheckout(ctx context.Context, repo, branch string) (string, error) {
	list, err := s.listWorktrees(ctx, repo)
	if err != nil {
		return "", err
	}
	root := resolve(s.WorktreeRoot())
	for _, entry := range list {
		if entry.Branch != branch || entry.Prunable {
			continue
		}
		path := resolve(entry.Path)
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			continue
		}
		return path, nil
	}
	return "", nil
}

// releaseGitIn is releaseGit for a working copy of repo.
func (s *Service) releaseGitIn(ctx context.Context, repo, dir string, args ...string) (string, error) {
	h, err := s.Hardened(ctx, repo)
	if err != nil {
		return "", err
	}
	env := append(h.Env, "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1")
	return s.exec(ctx, h.Args, env, dir, nil, nil, args)
}

// advanceCheckedOut moves a release branch that a person has checked out. The move is a fast-forward only merge in
// that working copy, which updates the branch, the index and the files together. It is refused unless the working
// copy is exactly at the candidate's base with no tracked changes, no staged changes and no operation in progress.
// Untracked files are left alone; Git itself refuses the merge if one would be overwritten.
func (s *Service) advanceCheckedOut(ctx context.Context, repo, path, branch, source string, c ReleaseCandidate) error {
	if err := s.checkedOutReady(ctx, repo, path, c.Base); err != nil {
		return err
	}
	// The source must still be the commit the candidate was built from.
	live, err := s.releaseGit(ctx, repo, nil, "show-ref", "--verify", "--hash", "refs/heads/"+source)
	if err != nil {
		return err
	}
	if live != c.Source {
		return ErrReleaseStale
	}
	if _, err := s.releaseGitIn(ctx, repo, path, "merge", "--ff-only", "--no-edit", "--no-verify", c.Commit); err != nil {
		return errors.Join(ErrReleaseCheckedOut, err)
	}
	return nil
}

// fastForwardCheckedOut moves a checked-out branch from old to next, a descendant, under the same rules as
// advanceCheckedOut. A sync that finds the remote ahead uses it instead of a bare ref move, which Git would leave out of
// step with the working copy.
func (s *Service) fastForwardCheckedOut(ctx context.Context, repo, path, old, next string) error {
	if err := s.checkedOutReady(ctx, repo, path, old); err != nil {
		return err
	}
	if _, err := s.releaseGitIn(ctx, repo, path, "merge", "--ff-only", "--no-edit", "--no-verify", next); err != nil {
		return errors.Join(ErrReleaseCheckedOut, err)
	}
	return nil
}

// checkedOutReady is nil when the working copy at path is exactly at base with no tracked changes, no staged changes and
// no operation in progress: nothing a fast-forward could disturb.
func (s *Service) checkedOutReady(ctx context.Context, repo, path, base string) error {
	unclean := func(why string) error { return fmt.Errorf("%w: %s", ErrReleaseCheckoutUnclean, why) }
	head, err := s.releaseGitIn(ctx, repo, path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if head != base {
		return ErrReleaseStale
	}
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG", "rebase-merge", "rebase-apply", "sequencer"} {
		p, err := s.releaseGitIn(ctx, repo, path, "rev-parse", "--path-format=absolute", "--git-path", name)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(p); err == nil {
			return unclean("a " + name + " operation is in progress in " + path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// Skip-worktree and assume-unchanged entries can hide modified files from status.
	entries, err := s.releaseGitIn(ctx, repo, path, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	for _, entry := range strings.Split(entries, "\x00") {
		if entry != "" && !strings.HasPrefix(entry, "H ") {
			return unclean("a file is marked skip-worktree or assume-unchanged in " + path)
		}
	}
	status, err := s.releaseGitIn(ctx, repo, path, "status", "--porcelain=v1", "-z", "--untracked-files=no", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if status != "" {
		return unclean("it has uncommitted changes in " + path)
	}
	return nil
}
