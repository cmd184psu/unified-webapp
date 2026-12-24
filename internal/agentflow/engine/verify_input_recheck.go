package engine

import (
	"context"
	"errors"
	"os"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A project edit durably requests one probe. Reconciliation can finish it
// after a restart, once the operator starts the project again.
func (e *Engine) recheckVerifierInputs(ctx context.Context) error {
	if !e.verifyInputMu.TryLock() {
		return nil
	}
	defer e.verifyInputMu.Unlock()
	requests, err := e.deps.Store.PendingInputRechecks(ctx)
	if err != nil || len(requests) == 0 {
		return err
	}
	hold, err := e.deps.Store.ServiceHold(ctx)
	if err != nil || hold.Active {
		return err
	}
	for _, r := range requests {
		if e.runs.State(r.Project) != model.RunRunning {
			continue
		}
		p, err := e.deps.Store.GetProject(ctx, r.Project)
		if err != nil {
			return err
		}
		passed := false
		if len(p.RequiredFeedbackEnv) > 0 {
			err = e.probeHaltedInputs(ctx, p, r)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			passed = err == nil
		}
		if e.runs.State(r.Project) != model.RunRunning {
			continue
		}
		if err := e.deps.Store.FinishInputRecheck(ctx, r, passed); err != nil {
			return err
		}
		if passed {
			e.runs.kick()
		}
	}
	return nil
}

func (e *Engine) probeHaltedInputs(ctx context.Context, p store.Project, r store.InputRecheck) error {
	att, err := e.deps.Store.GetAttempt(ctx, r.Attempt)
	if err != nil {
		return err
	}
	stage := StagePayload{Project: p.Slug, Effort: r.Effort, Task: att.Task, Attempt: r.Attempt, Stage: r.Stage}
	// Baseline failure happens before the first task worktree exists. Probe the
	// integration tree in its actual baseline sandbox, then the next worker view.
	root, err := e.deps.Git.IntegrationPath(p.Slug, effortName(r.Effort))
	if err != nil {
		return err
	}
	if _, _, err := e.deps.Store.LatestBaseline(ctx, r.Effort); errors.Is(err, store.ErrNotFound) {
		if err := e.probeFeedbackView(ctx, p, root, stage, p.Toolchains, false); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if _, err := os.Stat(att.Worktree); errors.Is(err, os.ErrNotExist) && r.Role == "worker" {
		att.Worktree = root
	} else if err != nil {
		return err
	}
	return e.preflightWorker(ctx, p, att, stage)
}
