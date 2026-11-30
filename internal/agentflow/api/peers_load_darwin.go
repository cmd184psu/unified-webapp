// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package api

import (
	"context"
	"os/exec"
	"strings"

	"golang.org/x/sys/unix"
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

func hostMemory(ctx context.Context) (available, total *uint64, method string) {
	if n, err := unix.SysctlUint64("hw.memsize"); err == nil && n > 0 {
		total = &n
	} else {
		cmd := exec.CommandContext(ctx, "/usr/bin/hostinfo")
		cmd.Env = append(cmd.Environ(), "LC_ALL=C")
		if data, err := cmd.Output(); err == nil {
			total = parseDarwinMemoryTotal(string(data))
		}
	}
	data, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
	if err != nil {
		return nil, total, ""
	}
	available = parseDarwinMemory(string(data))
	if available != nil {
		method = "free and reclaimable pages estimate"
	}
	return available, total, method
}
