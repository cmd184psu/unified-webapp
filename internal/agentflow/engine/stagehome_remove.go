// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

func deleteStageHome(ctx context.Context, data string, stage int64) (bool, error) {
	if data == "" || stage <= 0 {
		return false, errStageHomeProtected
	}
	parent, err := os.OpenRoot(filepath.Dir(filepath.Clean(data)))
	if err != nil {
		return false, err
	}
	defer parent.Close()
	root, info, err := openStageHomeChild(parent, filepath.Base(filepath.Clean(data)), nil, 0)
	if err != nil {
		return false, err
	}
	defer root.Close()
	mount, err := stageHomeMount(root)
	if err != nil {
		return false, err
	}
	stages, _, err := openStageHomeChild(root, "stages", info, mount)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer stages.Close()
	dir, _, err := openStageHomeChild(stages, strconv.FormatInt(stage, 10), info, mount)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer dir.Close()
	// Detached native seats can outlive the engine. Retain homes with seat
	// state until their leases can be conclusively reconciled.
	for _, marker := range []string{"seat.json", "queue-seat.json", "botchat-seat.json"} {
		if _, err := dir.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			return false, errStageHomeProtected
		}
	}
	err = removeStageHomeDir(ctx, dir, "home", info, mount)
	if errors.Is(err, os.ErrNotExist) {
		if _, lookupErr := dir.Lstat("home"); errors.Is(lookupErr, os.ErrNotExist) {
			return false, nil
		}
		return false, errStageHomeProtected
	}
	return err == nil, err
}

// Open a directory whose identity we checked without following a symlink.
func openStageHomeChild(parent *os.Root, name string, volume os.FileInfo, mount uint64) (*os.Root, os.FileInfo, error) {
	entry, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !entry.IsDir() || (volume != nil && !sameStageHomeDevice(entry, volume)) {
		return nil, nil, errStageHomeProtected
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, nil, err
	}
	actual, err := child.Stat(".")
	if err != nil || !os.SameFile(entry, actual) {
		child.Close()
		return nil, nil, errStageHomeProtected
	}
	if volume != nil {
		id, err := stageHomeMount(child)
		if err != nil || id != mount {
			child.Close()
			return nil, nil, errStageHomeProtected
		}
	}
	return child, entry, nil
}

func stageHomeMount(root *os.Root) (uint64, error) {
	dir, err := root.Open(".")
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	return stageHomeMountID(int(dir.Fd()))
}

func sameStageHomeDevice(a, b os.FileInfo) bool {
	left, leftOK := a.Sys().(*syscall.Stat_t)
	right, rightOK := b.Sys().(*syscall.Stat_t)
	return leftOK && rightOK && left.Dev == right.Dev
}

func removeStageHomeDir(ctx context.Context, parent *os.Root, name string, volume os.FileInfo, mount uint64) error {
	dir, info, err := openStageHomeChild(parent, name, volume, mount)
	if err != nil {
		return err
	}
	defer dir.Close()
	files, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer files.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, readErr := files.Readdir(64)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !sameStageHomeDevice(entry, volume) {
				return errStageHomeProtected
			}
			if entry.IsDir() {
				err = removeStageHomeDir(ctx, dir, entry.Name(), volume, mount)
			} else {
				err = dir.Remove(entry.Name())
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if actual, err := parent.Lstat(name); err != nil || !os.SameFile(info, actual) {
		return errStageHomeProtected
	}
	return parent.Remove(name)
}
