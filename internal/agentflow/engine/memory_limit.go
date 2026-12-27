// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"fmt"
	"time"
)

// TrackedCommand is one command the seat runs that AF watches for memory use.
type TrackedCommand struct {
	PID     int                     `json:"pid"`
	Kind    string                  `json:"kind"`
	Project string                  `json:"project"`
	Task    string                  `json:"task"`
	Role    string                  `json:"role"`
	Command string                  `json:"command"`
	Build   string                  `json:"build"`
	Started time.Time               `json:"started"`
	Place   any                     `json:"-"`
	Cancel  context.CancelCauseFunc `json:"-"`
}

// MemoryStopped is the error a command gets when it goes over the limit.
type MemoryStopped struct {
	Amount uint64
	Limit  uint64
}

// Error says how much memory the command used and what the limit was.
func (m MemoryStopped) Error() string {
	return fmt.Sprintf("stopped: used %d bytes (limit %d bytes)", m.Amount, m.Limit)
}

// MemoryLimitNotice is one report of a command that went over the limit.
type MemoryLimitNotice struct {
	Time    int64  `json:"time"`
	Amount  uint64 `json:"amount"`
	Limit   uint64 `json:"limit"`
	Project string `json:"project"`
	Build   string `json:"build"`
	Task    string `json:"task"`
	Role    string `json:"role"`
	Command string `json:"command"`
}

// TrackCommand starts watching one command for memory use.
func (e *Engine) TrackCommand(c TrackedCommand) {}

// TrackedCommands lists the commands AF watches now.
func (e *Engine) TrackedCommands() []TrackedCommand { return nil }

// UntrackCommand stops watching the command with this pid.
func (e *Engine) UntrackCommand(pid int) {}

// MemoryNotices lists the memory limit notices for the web page.
func (e *Engine) MemoryNotices() []MemoryLimitNotice {
	return []MemoryLimitNotice{}
}

// EnforceMemory stops the commands that went over the limit at this time.
func (e *Engine) EnforceMemory(now time.Time) {}
