package gitsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// An effort has one branch. A writer works in a private copy that is on no branch, and its finished files are put
// onto the effort's branch one commit at a time. Nobody else writes them, so nothing is merged.

// AddCopy makes a task's private copy of a commit. It creates no branch.
func (s *Service) AddCopy(ctx context.Context, repo, project, effort, task, commit string) (Worktree, error) {
	path, err := s.taskPath(project, effort, task)
	if err != nil {
		return Worktree{}, err
	}
	if !s.underRoot(path) {
		return Worktree{}, ErrOutsideDataDir
	}
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	sha, err := s.resolveCommit(ctx, repo, commit)
	if err != nil {
		return Worktree{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Worktree{}, err
	}
	if _, err := s.run(ctx, repo, "worktree", "add", "--detach", "--end-of-options", path, sha); err != nil {
		return Worktree{}, err
	}
	return Worktree{Path: path, Commit: sha}, nil
}

// ReuseCopy is a task's private copy from before. It fails when there is none.
func (s *Service) ReuseCopy(ctx context.Context, repo, project, effort, task string) (Worktree, error) {
	path, err := s.taskPath(project, effort, task)
	if err != nil {
		return Worktree{}, err
	}
	e, err := s.registered(ctx, repo, path)
	if err != nil {
		return Worktree{}, err
	}
	if e.Branch != "" {
		return Worktree{}, fmt.Errorf("gitsvc: the copy %s is on the branch %q", path, e.Branch)
	}
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		return Worktree{}, fmt.Errorf("%w: %s is missing on disk", ErrNotRegistered, path)
	}
	return Worktree{Path: path}, nil
}

// MoveCopy brings a copy in which nobody writes to another commit. Files that a check left behind are kept out of
// the way of the new ones.
func (s *Service) MoveCopy(ctx context.Context, repo, wt, commit string) error {
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	e, err := s.registered(ctx, repo, wt)
	if err != nil {
		return err
	}
	if e.Branch != "" || !s.underRoot(wt) {
		return fmt.Errorf("gitsvc: %s is no private copy", wt)
	}
	_, err = s.run(ctx, wt, "checkout", "--detach", "--force", "--end-of-options", commit)
	return err
}

// PutFiles takes the named files as they are in the commit from, and commits just them onto the branch that is
// checked out in dir. A file that from does not have is removed. It returns the branch's newest commit, which is the
// old one when nothing is different.
func (s *Service) PutFiles(ctx context.Context, repo, dir, branch, from string, files []string, msg string, tr Trailers) (string, error) {
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	e, err := s.registered(ctx, repo, dir)
	if err != nil {
		return "", err
	}
	if e.Branch != branch {
		return "", fmt.Errorf("gitsvc: %s is on %q, not %q", dir, e.Branch, branch)
	}
	text, err := message(msg, tr)
	if err != nil {
		return "", err
	}
	if err := s.commitFiles(ctx, dir, from, files, text); err != nil {
		_, rerr := s.run(context.WithoutCancel(ctx), dir, "reset", "--quiet", "--hard", "HEAD")
		return "", errors.Join(err, rerr)
	}
	return s.resolveCommit(ctx, repo, "refs/heads/"+branch)
}

func (s *Service) commitFiles(ctx context.Context, dir, from string, files []string, text string) error {
	for _, f := range files {
		if err := s.putFile(ctx, dir, from, f); err != nil {
			return err
		}
	}
	staged, err := s.run(ctx, dir, "diff", "--cached", "--name-only")
	if err != nil || strings.TrimSpace(staged) == "" {
		return err
	}
	_, err = s.run(ctx, dir, "-c", "user.name="+engineName, "-c", "user.email="+engineEmail, "commit", "--no-verify", "-m", text)
	return err
}

func (s *Service) putFile(ctx context.Context, dir, from, file string) error {
	if !filepath.IsLocal(file) {
		return fmt.Errorf("gitsvc: %q is not a file of the project", file)
	}
	if _, err := s.run(ctx, dir, "cat-file", "-e", from+":"+file); err == nil {
		_, err := s.run(ctx, dir, "checkout", from, "--", ":(literal)"+file)
		return err
	}
	_, err := s.run(ctx, dir, "rm", "--quiet", "--ignore-unmatch", "--", ":(literal)"+file)
	return err
}

// DiffOfFiles is what changed in the named files between two commits.
func (s *Service) DiffOfFiles(ctx context.Context, repo, from, to string, files []string) (string, error) {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", from, to, "--"}
	for _, f := range files {
		args = append(args, ":(literal)"+f)
	}
	return s.run(ctx, repo, args...)
}
