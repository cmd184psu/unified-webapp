// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package api

import (
	"context"
	"os"
)

func hostLoad(_ context.Context) *float64 {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return nil
	}
	return parseHostLoad(string(data))
}
