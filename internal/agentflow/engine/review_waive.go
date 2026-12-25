package engine

import (
	"context"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// AcceptWithoutReview records a human waiver of an attempt's review: the
// operator accepts the work without a reviewer stage. It is only valid while
// the task is waiting for an eligible reviewer backend.
func (e *Engine) AcceptWithoutReview(ctx context.Context, actor string, task int64, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return store.Invalid("reason", "a reason is required")
	}
	_, _, t, err := e.locateTask(ctx, task)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(t.WaitingReason, noOneCan+"reviewer") && !strings.HasPrefix(t.WaitingReason, noOneFree+"reviewer") {
		return fmt.Errorf("task %d is not waiting for a reviewer: %w", task, store.ErrConflict)
	}
	atts, err := e.deps.Store.ListAttempts(ctx, task)
	if err != nil {
		return err
	}
	var chosen *model.Attempt
	for i := len(atts) - 1; i >= 0; i-- {
		if atts[i].Outcome == "" {
			a := atts[i]
			chosen = &a
			break
		}
	}
	if chosen == nil {
		return fmt.Errorf("task %d has no open attempt: %w", task, store.ErrConflict)
	}
	if err := e.deps.Store.WaiveAttemptReview(ctx, actor, chosen.ID, reason); err != nil {
		return err
	}
	e.changed()
	return nil
}

// waivedReview reports whether the attempt's review has been waived by an
// operator (AcceptWithoutReview). When it has, the waiting reason is cleared
// and the attempt proceeds to commit and merge as if the review had passed.
func (e *Engine) waivedReview(ctx context.Context, c *chain, last model.Stage) (bool, bool, error) {
	_, waived, err := e.deps.Store.AttemptReviewWaiver(ctx, c.att.ID)
	if err != nil {
		return false, false, err
	}
	if !waived {
		return false, false, nil
	}
	if c.task.WaitingReason != "" {
		if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, ""); err != nil {
			return false, false, err
		}
	}
	ok, err := e.commitAndMerge(ctx, c, last)
	return true, ok, err
}
