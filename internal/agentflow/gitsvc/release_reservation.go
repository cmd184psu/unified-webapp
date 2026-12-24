package gitsvc

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Each owning repo and branch has one private coordination directory. Its inode
// stays in place so two processes can never lock different copies. The OS drops
// flock on process death; Git's persisted lock label identifies our checkout.
func (s *Service) reserveRelease(ctx context.Context, repo, branch string, moving bool) (func() error, error) {
	common, err := s.raw(ctx, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(resolve(common)+"\x00"+branch)))
	dir := filepath.Join(s.WorktreeRoot(), ".release-reservations", id)
	if resolve(dir) != dir {
		return nil, ErrOutsideDataDir
	}
	if !moving {
		if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			return func() error { return nil }, nil
		} else if err != nil {
			return nil, err
		}
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.Join(ErrReleaseCheckedOut, err)
	}
	transfer := false
	defer func() {
		if !transfer {
			lock.Close()
		}
	}()
	wt := filepath.Join(dir, "checkout")
	reason := "agentflow-release " + id
	_, err = os.Lstat(wt)
	if errors.Is(err, os.ErrNotExist) {
		if !moving {
			return func() error { return nil }, nil
		}
		_, err = s.releaseGit(ctx, repo, nil, "worktree", "add", "--lock", "--reason", reason, "--no-guess-remote", "--no-checkout", "--", wt, branch)
		if err != nil {
			return nil, errors.Join(ErrReleaseCheckedOut, err)
		}
	} else if err != nil {
		return nil, err
	}
	if err = s.checkReservation(ctx, repo, wt, branch, reason); err != nil {
		return nil, err
	}
	transfer = true
	return func() error {
		defer lock.Close()
		cleanup := context.WithoutCancel(ctx)
		if err := s.checkReservation(cleanup, repo, wt, branch, reason); err != nil {
			return err
		}
		// Two --force options are required to remove Git's explicitly locked
		// worktree. The ownership and empty checkout checks precede removal.
		_, err := s.releaseGit(cleanup, repo, nil, "worktree", "remove", "--force", "--force", "--", wt)
		return err
	}, nil
}

func (s *Service) checkReservation(ctx context.Context, repo, wt, branch, reason string) error {
	if resolve(wt) != wt {
		return ErrReleaseCheckedOut
	}
	admin, err := s.releaseAdmin(ctx, repo, wt)
	if err != nil {
		return errors.Join(ErrReleaseCheckedOut, err)
	}
	locked, err := os.ReadFile(filepath.Join(admin, "locked"))
	if err != nil || strings.TrimSuffix(string(locked), "\n") != reason {
		return ErrReleaseCheckedOut
	}
	// A reservation created with --no-checkout has no index, and its only
	// working-tree entry is Git's registration. Never force-remove user data.
	if _, err = os.Lstat(filepath.Join(admin, "index")); !errors.Is(err, os.ErrNotExist) {
		return ErrReleaseCheckedOut
	}
	entries, err := os.ReadDir(wt)
	if err != nil {
		return err
	}
	if len(entries) != 1 || entries[0].Name() != ".git" {
		return ErrReleaseCheckedOut
	}
	list, err := s.listWorktrees(ctx, repo)
	if err != nil {
		return err
	}
	reserved := false
	for _, entry := range list {
		if entry.Branch == branch {
			if resolve(entry.Path) != wt {
				return ErrReleaseCheckedOut
			}
			reserved = true
		}
	}
	if !reserved {
		return ErrReleaseCheckedOut
	}
	return nil
}
