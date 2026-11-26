// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package api

import "golang.org/x/sys/unix"

// hostDisk reports space available to the process on the data filesystem.
func hostDisk(dir string) (available, total *uint64) {
	var st unix.Statfs_t
	if dir == "" || unix.Statfs(dir, &st) != nil || st.Bsize <= 0 {
		return nil, nil
	}
	return bytesForBlocks(uint64(st.Bavail), uint64(st.Bsize)),
		bytesForBlocks(uint64(st.Blocks), uint64(st.Bsize))
}
