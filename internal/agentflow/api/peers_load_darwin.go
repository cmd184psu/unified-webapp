// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package api

import (
	"context"
	"os/exec"
	"strings"
)

func hostLoad(ctx context.Context) *float64 {
	cmd := exec.CommandContext(ctx, "/usr/bin/uptime")
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	data, err := cmd.Output()
	if err != nil {
		return nil
	}
	_, load, ok := strings.Cut(string(data), "load averages:")
	if !ok {
		return nil
	}
	return parseHostLoad(load)
}
