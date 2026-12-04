package gitsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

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
	unclean := func(why string) error { return fmt.Errorf("%w: %s", ErrReleaseCheckoutUnclean, why) }
	head, err := s.releaseGitIn(ctx, repo, path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if head != c.Base {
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
