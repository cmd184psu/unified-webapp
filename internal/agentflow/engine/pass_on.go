package engine

import (
	"context"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// On one branch a writer never writes another file and never waits for one (C13). What it needs there goes to the task
// of that file: into its text when nobody has begun it, else as another round for it. The asker finishes its own file.

// passOn gives each request of a writer to the file's task.
func (e *Engine) passOn(ctx context.Context, c *chain, files []schema.NeededFile) error {
	tasks, err := e.deps.Store.ListTasks(ctx, c.eff.ID)
	if err != nil {
		return err
	}
	status, err := e.TaskStatuses(ctx, c.eff.Project, c.eff.ID)
	if err != nil {
		return err
	}
	var own, others []string
	for _, f := range files {
		if model.IsTestFile(f.Path) && !anyoneLists(tasks, f.Path) {
			own = append(own, f.Path)
			continue
		}
		others = append(others, f.Path)
		if err := e.passOnFile(ctx, c, f, tasks, status); err != nil {
			return err
		}
	}
	if len(own) > 0 {
		if err := e.deps.Store.AllowTaskFiles(ctx, SystemActor, c.task.ID, own); err != nil {
			return err
		}
	}
	if err := e.noteEffort(ctx, SystemActor, eventTaskFollowUp, c.eff.ID, followUpEvent{Task: c.task.Key, Files: files, Own: own}); err != nil {
		return err
	}
	return e.deps.Store.AppendProgress(ctx, c.task.ID, c.att.ID, passedOnNote(own, others))
}

func anyoneLists(tasks []model.Task, file string) bool {
	for _, t := range tasks {
		if listsFile(t, file) {
			return true
		}
	}
	return false
}

func (e *Engine) passOnFile(ctx context.Context, c *chain, f schema.NeededFile, tasks []model.Task, status map[string]model.Status) error {
	var after []string
	for _, t := range tasks {
		if !t.WritesOnBranch() || status[t.Key].Done() || !listsFile(t, f.Path) {
			continue
		}
		tries, err := e.deps.Store.ListAttempts(ctx, t.ID)
		if err != nil {
			return err
		}
		if len(tries) == 0 {
			note := fmt.Sprintf("Task %s needs this in `%s`: %s", c.task.Key, f.Path, strings.TrimSpace(f.Reason))
			return e.deps.Store.AmendTaskPrompt(ctx, SystemActor, t.ID, note)
		}
		after = append(after, t.Key)
	}
	def, err := e.followUpTask(ctx, c, f)
	if err != nil {
		return err
	}
	def.DependsOn = after // one writer for a file at a time
	detail := map[string]any{"task": c.task.Key, "file": f.Path, "reason": f.Reason}
	return e.deps.Store.AddTasks(ctx, SystemActor, c.eff.ID, e.AutoRiskTasks(ctx, []model.TaskDef{def}), "queue.follow_up", detail)
}

// passedOnNote tells the writer, on its next try, what became of the files it asked for.
func passedOnNote(own, others []string) string {
	var parts []string
	if len(own) > 0 {
		parts = append(parts, fmt.Sprintf("You asked for %s. It belongs to this task now: write it too.", strings.Join(own, ", ")))
	}
	if len(others) > 0 {
		parts = append(parts, fmt.Sprintf("You asked for a change in %s. Its own writer makes it, as you described it. Do not wait for it and do not ask again: write your file as if the change were there.", strings.Join(others, ", ")))
	}
	return strings.Join(append(parts, "What you wrote before is still in your copy. Finish your own file."), " ")
}
