// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// Where a tracked command belongs: which build and task. A runner knows its project and task key; task keys repeat
// from one build to the next, so the build is found by the task's open attempt.

// memoryWhere is a task a tracked command runs for.
type memoryWhere struct {
	build string
	task  int64
}

// memoryTask finds the task c runs for. A command that names its build is looked for only there. Otherwise a
// running build is preferred, because task keys repeat from one build to the next.
func (e *Engine) memoryTask(c TrackedCommand) (memoryWhere, bool) {
	ctx := context.Background()
	efforts, err := e.deps.Store.ListEfforts(ctx, c.Project)
	if err != nil {
		return memoryWhere{}, false
	}
	var where memoryWhere
	found := false
	for _, ef := range efforts {
		if c.Build != "" && ef.Title != c.Build {
			continue
		}
		tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
		if err != nil {
			continue
		}
		i := slices.IndexFunc(tasks, hasKey(c.Task).match)
		if i >= 0 && (!found || ef.Status == model.EffortRunning) {
			where, found = memoryWhere{build: ef.Title, task: tasks[i].ID}, true
		}
	}
	return where, found
}

// hasKey matches the task with one key.
type hasKey string

func (k hasKey) match(t model.Task) bool { return t.Key == string(k) }

// SeatWork says what the seat with this backend is working on now: the project, build, task and role of the
// running stage it holds. ok is false when it holds none.
func (e *Engine) SeatWork(ctx context.Context, backend string) (TrackedCommand, bool) {
	stages, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return TrackedCommand{}, false
	}
	i := slices.IndexFunc(stages, runningOn(backend).match)
	if i < 0 {
		return TrackedCommand{}, false
	}
	work := TrackedCommand{Role: stages[i].Role}
	effort, task, ok := e.stageWork(ctx, stages[i])
	if !ok {
		return work, false
	}
	work.Project, work.Build, work.Task = effort.Project, effort.Title, task
	return work, true
}

// runningOn matches the running stage of one backend.
type runningOn string

func (b runningOn) match(s model.Stage) bool {
	return s.Backend == string(b) && s.State == model.StageRunning
}

// stageWork finds the effort of a stage, and the key of its task when it has one.
func (e *Engine) stageWork(ctx context.Context, st model.Stage) (model.Effort, string, bool) {
	s := e.deps.Store
	if st.Attempt == 0 {
		ef, err := s.GetEffort(ctx, st.Effort)
		return ef, "", err == nil
	}
	att, err := s.GetAttempt(ctx, st.Attempt)
	if err != nil {
		return model.Effort{}, "", false
	}
	task, err := s.GetTask(ctx, att.Task)
	if err != nil {
		return model.Effort{}, "", false
	}
	efforts, err := s.ListRunningEfforts(ctx)
	if err != nil {
		return model.Effort{}, "", false
	}
	for _, ef := range efforts {
		tasks, err := s.ListTasks(ctx, ef.ID)
		if err != nil {
			continue
		}
		if slices.ContainsFunc(tasks, hasID(task.ID).match) {
			return ef, task.Key, true
		}
	}
	return model.Effort{}, "", false
}

// hasID matches the task with one id.
type hasID int64

func (id hasID) match(t model.Task) bool { return t.ID == int64(id) }

// Agent programs are tracked too, but the limit is on a command: an agent is measured after its commands, so a
// command that is over is ended first and the agent stays.
const (
	agentRunnerKind = "runner"
	agentModelKind  = "model"
)

// IsAgentProgram says c is a worker's agent program, not a command it ran.
func IsAgentProgram(c TrackedCommand) bool {
	return c.Kind == agentRunnerKind || c.Kind == agentModelKind
}

// commandsFirst orders the tracked commands with the agent programs last.
func commandsFirst(cs []TrackedCommand) []TrackedCommand {
	slices.SortStableFunc(cs, agentsLast)
	return cs
}

func agentsLast(a, b TrackedCommand) int {
	switch {
	case IsAgentProgram(a) == IsAgentProgram(b):
		return 0
	case IsAgentProgram(a):
		return 1
	}
	return -1
}

// biggestCommand is the tracked command using the most memory. An agent program is chosen only when no command runs.
func biggestCommand(cs []TrackedCommand, memoryOf func(pid int) uint64) (TrackedCommand, uint64, bool) {
	var biggest TrackedCommand
	var biggestUsed uint64
	found := false
	for _, c := range commandsFirst(cs) {
		if found && IsAgentProgram(c) && !IsAgentProgram(biggest) {
			break
		}
		if used := memoryOf(c.PID); !found || used > biggestUsed {
			biggest, biggestUsed, found = c, used, true
		}
	}
	return biggest, biggestUsed, found
}
