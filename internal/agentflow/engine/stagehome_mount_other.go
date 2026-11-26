//go:build !darwin && !linux

// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

func stageHomeMountID(int) (uint64, error) { return 0, errStageHomeProtected }
