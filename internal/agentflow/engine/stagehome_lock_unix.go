//go:build darwin || linux

// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func lockStageHomeRetirement(root *os.Root) (*os.File, error) {
	const name = ".stage-home-retirement.lock"
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	fd, err := openStageHomeLock(int(dir.Fd()), name)
	if err != nil {
		return nil, fmt.Errorf("open stage home retirement lock: %w", err)
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, errStageHomeProtected
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	if current, err := root.Lstat(name); err != nil || !os.SameFile(info, current) {
		f.Close()
		return nil, errStageHomeProtected
	}
	return f, nil
}

func openStageHomeLock(dir int, name string) (int, error) {
	const flags = unix.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	for range 3 {
		fd, err := unix.Openat(dir, name, flags, 0)
		if !errors.Is(err, unix.ENOENT) {
			return fd, err
		}
		fd, err = unix.Openat(dir, name, flags|unix.O_CREAT|unix.O_EXCL, 0o600)
		if !errors.Is(err, unix.EEXIST) && !errors.Is(err, unix.ENOENT) {
			return fd, err
		}
	}
	return -1, errStageHomeProtected
}
