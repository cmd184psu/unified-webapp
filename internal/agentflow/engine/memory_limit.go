// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"fmt"
	"syscall"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// defaultMemoryPerCommandGB is the memory one command and its programs may use when no limit is set.
const defaultMemoryPerCommandGB = 6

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
func (e *Engine) TrackCommand(c TrackedCommand) {
	e.room.mu.Lock()
	defer e.room.mu.Unlock()
	if e.room.tracked == nil {
		e.room.tracked = map[int]TrackedCommand{}
	}
	e.room.tracked[c.PID] = c
}

// TrackedCommands lists the commands AF watches now.
func (e *Engine) TrackedCommands() []TrackedCommand {
	e.room.mu.Lock()
	defer e.room.mu.Unlock()
	out := make([]TrackedCommand, 0, len(e.room.tracked))
	for _, c := range e.room.tracked {
		out = append(out, c)
	}
	return out
}

// UntrackCommand stops watching the command with this pid.
func (e *Engine) UntrackCommand(pid int) {
	e.room.mu.Lock()
	defer e.room.mu.Unlock()
	delete(e.room.tracked, pid)
}

// MemoryNotices lists the memory limit notices for the web page.
func (e *Engine) MemoryNotices() []MemoryLimitNotice {
	e.room.mu.Lock()
	defer e.room.mu.Unlock()
	return append([]MemoryLimitNotice{}, e.room.notices...)
}

// memoryLimitBytes is the per-command memory limit in bytes.
func (e *Engine) memoryLimitBytes() uint64 {
	gb := defaultMemoryPerCommandGB
	if e.deps.MemoryPerCommand != nil {
		gb = e.deps.MemoryPerCommand()
	}
	if gb < 0 {
		gb = 0
	}
	return uint64(gb) * gib
}

// memoryNotice builds the notice for a stopped command.
func memoryNotice(now time.Time, c TrackedCommand, amount, limit uint64) MemoryLimitNotice {
	return MemoryLimitNotice{
		Time:    now.UnixMilli(),
		Amount:  amount,
		Limit:   limit,
		Project: c.Project,
		Build:   c.Build,
		Task:    c.Task,
		Role:    c.Role,
		Command: c.Command,
	}
}

// memoryStop ends one tracked command: it cancels the command with cause, kills its process group, and records
// the notice. checkTurned selects whether a check's place is set to turnsOut or turned up by one.
func (e *Engine) memoryStop(c TrackedCommand, stopped MemoryStopped, now time.Time, checkTurned bool) {
	if c.Cancel != nil {
		c.Cancel(stopped)
	}
	memoryKillGroup(c.PID)
	e.room.mu.Lock()
	e.room.notices = append(e.room.notices, memoryNotice(now, c, stopped.Amount, stopped.Limit))
	if p, ok := c.Place.(*checkPlace); ok {
		if checkTurned {
			p.turned = turnsOut
		} else {
			p.turned++
		}
	}
	e.room.mu.Unlock()
}

// memoryClaim removes the tracked command with this pid, unless another caller took it first.
func (e *Engine) memoryClaim(pid int) (TrackedCommand, bool) {
	e.room.mu.Lock()
	defer e.room.mu.Unlock()
	c, ok := e.room.tracked[pid]
	if !ok {
		return TrackedCommand{}, false
	}
	delete(e.room.tracked, pid)
	return c, true
}

// memoryKillGroup kills the command and every program it started.
func memoryKillGroup(pid int) {
	if pid <= 0 {
		return
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// memoryHitKey is the limit hit counter key for one task of one project.
func memoryHitKey(project, task string) string {
	return project + "\x00" + task
}

// memoryHit counts one per-command limit hit and reports whether it is the third.
func (e *Engine) memoryHit(project, task string) bool {
	e.room.mu.Lock()
	defer e.room.mu.Unlock()
	if e.room.limitHits == nil {
		e.room.limitHits = map[string]int{}
	}
	key := memoryHitKey(project, task)
	e.room.limitHits[key]++
	return e.room.limitHits[key] == 3
}

// memoryTaskID finds a task by its project slug and task key.
func (e *Engine) memoryTaskID(project, key string) (int64, bool) {
	ctx := context.Background()
	efforts, err := e.deps.Store.ListEfforts(ctx, project)
	if err != nil {
		return 0, false
	}
	for _, effort := range efforts {
		tasks, err := e.deps.Store.ListTasks(ctx, effort.ID)
		if err != nil {
			continue
		}
		for _, t := range tasks {
			if t.Key == key {
				return t.ID, true
			}
		}
	}
	return 0, false
}

// EnforceMemory stops the commands that went over the limit at this time.
func (e *Engine) EnforceMemory(now time.Time) {
	if e.deps.ProcessMemory == nil {
		return
	}
	limit := e.memoryLimitBytes()
	e.memoryEnforcePerCommand(now, limit)
	e.memoryEnforceShortFree(now, limit)
}

// memoryEnforcePerCommand stops every tracked command over the per-command limit.
func (e *Engine) memoryEnforcePerCommand(now time.Time, limit uint64) {
	for _, c := range e.TrackedCommands() {
		used := e.deps.ProcessMemory(c.PID)
		if used <= limit {
			continue
		}
		tracked, ok := e.memoryClaim(c.PID)
		if !ok {
			continue
		}
		stopped := MemoryStopped{Amount: used, Limit: limit}
		e.memoryStop(tracked, stopped, now, true)
		if e.memoryHit(tracked.Project, tracked.Task) {
			if id, ok := e.memoryTaskID(tracked.Project, tracked.Task); ok {
				_ = e.deps.Store.SetNeedsRepair(context.Background(), id, stopped.Error())
			}
		}
	}
}

// memoryEnforceShortFree ends the biggest tracked command when too little memory is free. The stop does not count
// toward a task's limit hits.
func (e *Engine) memoryEnforceShortFree(now time.Time, limit uint64) {
	ctx := context.Background()
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return
	}
	use := e.InUse()
	if !shortOfMemory(set, use, 0) {
		return
	}
	shortfall := uint64(set.Tuned(store.TuneMemoryFree))*gib - use.MemoryFree
	var biggest TrackedCommand
	var biggestUsed uint64
	found := false
	for _, c := range e.TrackedCommands() {
		used := e.deps.ProcessMemory(c.PID)
		if !found || used > biggestUsed {
			biggest, biggestUsed, found = c, used, true
		}
	}
	if !found || biggestUsed < shortfall {
		return
	}
	tracked, ok := e.memoryClaim(biggest.PID)
	if !ok {
		return
	}
	e.memoryStop(tracked, MemoryStopped{Amount: biggestUsed, Limit: limit}, now, false)
}
