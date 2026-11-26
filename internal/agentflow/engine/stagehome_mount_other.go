//go:build !darwin && !linux

// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import "os"

func stageHomeMountID(int) (uint64, error) { return 0, errStageHomeProtected }

func stageHomeRename(int, string, string) error { return errStageHomeProtected }

func lockStageHomeRetirement(*os.Root) (*os.File, error) { return nil, errStageHomeProtected }
