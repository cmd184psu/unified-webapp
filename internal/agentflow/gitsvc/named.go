package gitsvc

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// SetAsideUnnamed takes everything out of the worktree wt that the task may not leave there (T9): a new
// file is moved under aside, a changed or deleted one is put back as it was committed, its changed form
// kept under aside too. It returns those files. While a merge is open only new files are taken, because
// the merge itself has changed files of other tasks. Files git ignores are left alone.
func (s *Service) SetAsideUnnamed(ctx context.Context, repo, wt string, named []string, aside string) ([]string, error) {
	pre, admin, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return nil, err
	}
	merging, err := exists(filepath.Join(admin, "MERGE_HEAD"))
	if err != nil {
		return nil, err
	}
	changed, err := s.unlikeHead(ctx, repo, wt, pre, "HEAD")
	if err != nil {
		return nil, err
	}
	var left []string
	for _, file := range changed {
		if model.Covers(named, file) || model.Covers(toolStateDirs, file) {
			continue
		}
		committed := s.inHead(ctx, repo, wt, pre, file)
		if merging && (committed || s.staged(ctx, repo, wt, pre, file)) {
			continue
		}
		if err := setAside(filepath.Join(wt, file), filepath.Join(aside, file)); err != nil {
			return left, err
		}
		if err := s.putBack(ctx, repo, wt, pre, file, committed); err != nil {
			return left, err
		}
		left = append(left, file)
	}
	slices.Sort(left)
	return left, nil
}

// NewFiles are the files in the worktree wt that its last commit does not hold. While a merge is open there are none:
// the new files are then those of other tasks.
func (s *Service) NewFiles(ctx context.Context, repo, wt string) ([]string, error) {
	pre, admin, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return nil, err
	}
	merging, err := exists(filepath.Join(admin, "MERGE_HEAD"))
	if err != nil || merging {
		return nil, err
	}
	changed, err := s.unlikeHead(ctx, repo, wt, pre, "HEAD")
	if err != nil {
		return nil, err
	}
	var added []string
	for _, file := range changed {
		if !s.inHead(ctx, repo, wt, pre, file) {
			added = append(added, file)
		}
	}
	return added, nil
}

func exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func (s *Service) inHead(ctx context.Context, repo, wt string, pre []string, file string) bool {
	_, err := s.runIn(ctx, repo, wt, pre, nil, "cat-file", "-e", "HEAD:"+file)
	return err == nil
}

func (s *Service) staged(ctx context.Context, repo, wt string, pre []string, file string) bool {
	out, err := s.runIn(ctx, repo, wt, pre, nil, "ls-files", "--", ":(literal)"+file)
	return err == nil && out != ""
}

// putBack makes file what HEAD says: its committed form, or not there and not staged.
func (s *Service) putBack(ctx context.Context, repo, wt string, pre []string, file string, committed bool) error {
	var err error
	if committed {
		_, err = s.runIn(ctx, repo, wt, pre, nil, "checkout", "HEAD", "--", ":(literal)"+file)
	} else {
		_, err = s.runIn(ctx, repo, wt, pre, nil, "reset", "-q", "HEAD", "--", ":(literal)"+file)
	}
	return err
}

// CommitNamed is CommitAll for the named files only (T9). A named file that did not change, or was never
// written, is no fault. Without names it commits everything.
func (s *Service) CommitNamed(ctx context.Context, repo, wt, msg string, tr Trailers, named []string) (string, error) {
	if len(named) == 0 {
		return s.CommitAll(ctx, repo, wt, msg, tr)
	}
	pre, _, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return "", err
	}
	changed, err := s.unlikeHead(ctx, repo, wt, pre, "HEAD")
	if err != nil {
		return "", err
	}
	add := []string{"add", "-A", "--"}
	for _, file := range changed {
		if model.Covers(named, file) {
			add = append(add, ":(literal)"+strings.TrimSuffix(file, "/"))
		}
	}
	if len(add) == 3 {
		return "", ErrNothingToCommit
	}
	return s.stageAndCommit(ctx, repo, wt, msg, tr, add)
}
