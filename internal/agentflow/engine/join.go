package engine

import (
	"context"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// A follow-up task may turn out to need what the asking task has already written. Then each passes only together
// with the other (T39): AF gives the follow-up's files to the asker and the follow-up ends there.

// waitingWriter is the task that waits for this one and has begun to write a file this one asks for, or none. The task
// that closes a group names all of its files and writes none of them.
func (e *Engine) waitingWriter(ctx context.Context, c *chain, files []schema.NeededFile) (model.Task, error) {
	owners, err := e.unpassedFileOwners(ctx, c.eff, c.task, files)
	if err != nil {
		return model.Task{}, err
	}
	for _, o := range owners {
		if !o.dependent || o.task.ClosesCluster() {
			continue
		}
		tries, err := e.deps.Store.ListAttempts(ctx, o.task.ID)
		if err != nil || len(tries) > 0 {
			return o.task, err
		}
	}
	return model.Task{}, nil
}

// joinInto hands the task's files and its job to the asker. Nothing of its own is merged.
func (e *Engine) joinInto(ctx context.Context, c *chain, asker model.Task) error {
	s := e.deps.Store
	if err := s.AllowTaskFiles(ctx, SystemActor, asker.ID, c.task.FilesTouched); err != nil {
		return err
	}
	note := fmt.Sprintf("Task %s could not be done on its own, and these files belong to this task now: %s. Do its job here too:\n%s",
		c.task.Key, strings.Join(c.task.FilesTouched, ", "), c.task.Prompt)
	if err := s.AmendTaskPrompt(ctx, SystemActor, asker.ID, note); err != nil {
		return err
	}
	if err := e.appendProgress(ctx, c, "joined to task "+asker.Key); err != nil {
		return err
	}
	return e.finishAttempt(ctx, c, model.OutcomePassed)
}
