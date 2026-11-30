// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

type stageHomeRetirement struct {
	root   *os.Root
	lock   *os.File
	volume os.FileInfo
	mount  uint64
}

func openStageHomeRetirement(data string) (*stageHomeRetirement, error) {
	if data == "" {
		return nil, errStageHomeProtected
	}
	path := filepath.Clean(data)
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	root, volume, err := openStageHomeChild(parent, filepath.Base(path), nil, 0)
	if err != nil {
		return nil, err
	}
	mount, err := stageHomeMount(root)
	if err != nil {
		root.Close()
		return nil, err
	}
	lock, err := lockStageHomeRetirement(root)
	if err != nil || lock == nil {
		root.Close()
		return nil, err
	}
	return &stageHomeRetirement{root: root, lock: lock, volume: volume, mount: mount}, nil
}

func (r *stageHomeRetirement) close() {
	r.lock.Close()
	r.root.Close()
}

func (r *stageHomeRetirement) stage(id int64) (*os.Root, os.FileInfo, error) {
	if id <= 0 {
		return nil, nil, errStageHomeProtected
	}
	stages, _, err := openStageHomeChild(r.root, "stages", r.volume, r.mount)
	if err != nil {
		return nil, nil, err
	}
	defer stages.Close()
	return openStageHomeChild(stages, strconv.FormatInt(id, 10), r.volume, r.mount)
}

func (r *stageHomeRetirement) home(dir *os.Root, name string) (os.FileInfo, error) {
	home, info, err := openStageHomeChild(dir, name, r.volume, r.mount)
	if home != nil {
		home.Close()
	}
	return info, err
}

func stageHomeIdentity(info os.FileInfo) store.StageHomeIdentity {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return store.StageHomeIdentity{Device: uint64(stat.Dev), Inode: stat.Ino}
	}
	return store.StageHomeIdentity{}
}

func stageHomeSeatPresent(dir *os.Root) bool {
	for _, marker := range []string{"seat.json", "queue-seat.json", "botchat-seat.json"} {
		if _, err := dir.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func stageHomeQuarantine(c store.StageHomeClaim) string {
	return ".af-retired-home-" + strconv.FormatInt(c.Event, 10)
}

func syncStageHomeDir(dir *os.Root) error {
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (r *stageHomeRetirement) renameHome(dir *os.Root, c store.StageHomeClaim) error {
	if stageHomeSeatPresent(dir) {
		return errStageHomeProtected
	}
	home, err := r.home(dir, "home")
	if err != nil || c.Home != stageHomeIdentity(home) {
		return errStageHomeProtected
	}
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	quarantine := stageHomeQuarantine(c)
	fd := int(f.Fd())
	if err := stageHomeRename(fd, "home", quarantine); err != nil {
		return err
	}
	moved, err := r.home(dir, quarantine)
	if err != nil || c.Home != stageHomeIdentity(moved) {
		_ = stageHomeRename(fd, quarantine, "home")
		return errStageHomeProtected
	}
	return f.Sync()
}

func (e *Engine) retireStageHomeCandidate(ctx context.Context, r *stageHomeRetirement, c store.StageHomeCandidate,
	cutoff int64, reason string) (bool, error) {
	e.stageHomeUseMu.Lock()
	defer e.stageHomeUseMu.Unlock()
	if e.stageHomeUsers[c.ID] != 0 {
		return false, errStageHomeProtected
	}
	dir, directory, err := r.stage(c.ID)
	if errors.Is(err, os.ErrNotExist) {
		return false, e.deps.Store.RetireMissingStageHome(ctx, c, cutoff, reason)
	}
	if err != nil {
		return false, err
	}
	defer dir.Close()
	if stageHomeSeatPresent(dir) {
		return false, errStageHomeProtected
	}
	home, err := r.home(dir, "home")
	if errors.Is(err, os.ErrNotExist) {
		return false, e.deps.Store.RetireMissingStageHome(ctx, c, cutoff, reason)
	}
	if err != nil {
		return false, err
	}
	claim, err := e.deps.Store.ClaimStageHome(ctx, store.StageHomeClaim{
		StageHomeCandidate: c, Reason: reason, Directory: stageHomeIdentity(directory), Home: stageHomeIdentity(home),
	}, cutoff)
	if err != nil || claim.Event == 0 {
		return false, err
	}
	return e.finishStageHomeRetirement(ctx, r, claim)
}

// finishStageHomeRetirement is called with the data-root lock and stage-use
// mutex held. Once detached it only touches the uniquely named old home.
func (e *Engine) finishStageHomeRetirement(ctx context.Context, r *stageHomeRetirement, c store.StageHomeClaim) (bool, error) {
	s := e.deps.Store
	dir, info, err := r.stage(c.ID)
	if errors.Is(err, os.ErrNotExist) || (err == nil && c.Directory != stageHomeIdentity(info)) {
		if dir != nil {
			dir.Close()
		}
		return false, s.CloseStageHomeClaim(ctx, c, true, false)
	}
	if err != nil {
		return false, err
	}
	defer dir.Close()
	name := stageHomeQuarantine(c)
	quarantine, err := r.home(dir, name)
	present := err == nil
	if !present && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if present && c.Home != stageHomeIdentity(quarantine) {
		return false, errStageHomeProtected
	}
	if !c.Detached {
		if !present {
			if stageHomeSeatPresent(dir) {
				return false, s.CloseStageHomeClaim(ctx, c, false, false)
			}
			home, err := r.home(dir, "home")
			if errors.Is(err, os.ErrNotExist) || (err == nil && c.Home != stageHomeIdentity(home)) {
				return false, s.CloseStageHomeClaim(ctx, c, true, false)
			}
			if err != nil {
				return false, err
			}
		}
		moved, err := s.DetachStageHome(ctx, c, present, func() error {
			if present {
				return syncStageHomeDir(dir)
			}
			return r.renameHome(dir, c)
		})
		if err != nil {
			return false, err
		}
		if !moved {
			return false, s.CloseStageHomeClaim(ctx, c, false, false)
		}
		c.Detached = true
		if !present {
			quarantine, err = r.home(dir, name)
			if err != nil || c.Home != stageHomeIdentity(quarantine) {
				return false, errStageHomeProtected
			}
			present = true
		}
	}
	if present {
		if err := removeStageHomeDir(ctx, dir, name, r.volume, r.mount, quarantine); err != nil {
			return false, err
		}
	}
	if err := syncStageHomeDir(dir); err != nil {
		return false, err
	}
	err = s.CloseStageHomeClaim(ctx, c, true, true)
	return err == nil, err
}

func (e *Engine) resumeStageHomeRetirement(ctx context.Context, r *stageHomeRetirement) (int, error) {
	c, err := e.deps.Store.StageHomeClaim(ctx)
	if err != nil || c.Event == 0 {
		return 0, err
	}
	e.stageHomeUseMu.Lock()
	defer e.stageHomeUseMu.Unlock()
	if e.stageHomeUsers[c.ID] != 0 {
		return 0, errStageHomeProtected
	}
	removed, err := e.finishStageHomeRetirement(ctx, r, c)
	if removed {
		return 1, nil
	}
	return 0, err
}

func (e *Engine) recoverStageHomeRetirement(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, stageHomePassBudget)
	defer cancel()
	c, err := e.deps.Store.StageHomeClaim(ctx)
	if err != nil || c.Event == 0 {
		return err
	}
	r, err := openStageHomeRetirement(e.deps.DataDir)
	if err != nil || r == nil {
		return err
	}
	defer r.close()
	_, err = e.resumeStageHomeRetirement(ctx, r)
	return err
}
