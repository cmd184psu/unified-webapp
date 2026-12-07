// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"
)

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

func removeStageHomeDir(ctx context.Context, parent *os.Root, name string, volume os.FileInfo, mount uint64, expected os.FileInfo) error {
	dir, info, err := openStageHomeChild(parent, name, volume, mount)
	if err != nil {
		return err
	}
	defer dir.Close()
	if expected != nil && !os.SameFile(expected, info) {
		return errStageHomeProtected
	}
	// Go makes its module cache read-only (dirs 0555); entries cannot be
	// removed from such a directory until the owner may write to it.
	if info.Mode().Perm()&0o200 == 0 {
		if err := parent.Chmod(name, info.Mode().Perm()|0o700); err != nil {
			return err
		}
	}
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
				err = removeStageHomeDir(ctx, dir, entry.Name(), volume, mount, entry)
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
