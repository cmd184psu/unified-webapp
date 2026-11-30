// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import "golang.org/x/sys/unix"

// A bind mount can share the source's st_dev. Check the mount of the opened
// directory itself, including when statx cannot report it.
func stageHomeMountID(fd int) (uint64, error) {
	var st unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &st); err != nil {
		return 0, err
	}
	if st.Mask&unix.STATX_MNT_ID == 0 {
		return 0, errStageHomeProtected
	}
	return st.Mnt_id, nil
}

func stageHomeRename(fd int, from, to string) error {
	return unix.Renameat2(fd, from, fd, to, unix.RENAME_NOREPLACE)
}
