package engine

import (
	"context"
	"fmt"
	"os"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// applyJudgment carries out an answer that was checked, and has the task tried again.
func (e *Engine) applyJudgment(ctx context.Context, j *judgment, st model.Stage, out schema.JudgeOut) error {
	var err error
	switch out.Decision {
	case judgeRewritten:
		if j.task.ClosesCluster() {
			err = e.addRewrittenPart(ctx, j, st, out)
			break
		}
		err = e.deps.Store.RewriteTaskPrompt(ctx, SystemActor, j.task.ID, out.Prompt)
	case judgeOverruled:
		note := fmt.Sprintf("Decided by the planner: this finding is not part of this task and must not fail it: %q. %s", out.Finding, out.Reason)
		err = e.deps.Store.AmendTaskPrompt(ctx, SystemActor, j.task.ID, note)
	case judgeSplit:
		err = e.splitTask(ctx, j, st, out)
	}
	if err != nil {
		return e.hold(ctx, j, fmt.Sprintf("the planner chose to %s, which could not be done: %v", out.Decision, err))
	}
	if err := e.noteEffort(ctx, SystemActor, eventTaskJudged, j.eff.ID, judgmentEvent{
		Task: j.task.Key, Decision: out.Decision, Reason: out.Reason, Finding: out.Finding, Failure: j.last.Fingerprint,
		Stage: st.ID, AfterAttempt: j.last.ID, Model: st.Model, Backend: st.Backend}); err != nil {
		return err
	}
	note := fmt.Sprintf("The planner looked at the failed tries and chose to %s. %s", out.Decision, out.Reason)
	if err := e.deps.Store.AppendProgress(ctx, j.task.ID, j.last.ID, note); err != nil {
		return err
	}
	return e.Retry(ctx, SystemActor, j.task.ID, false)
}

// splitTask adds the parts, each waiting on the one before it, and makes the task wait on the last. The
// task's own failed work is dropped, since the parts write the same files.
func (e *Engine) splitTask(ctx context.Context, j *judgment, st model.Stage, out schema.JudgeOut) error {
	s := e.deps.Store
	defs, err := e.partsOf(ctx, j, out)
	if err != nil {
		return err
	}
	keys := make([]string, len(defs))
	for i, d := range defs {
		keys[i] = d.Key
	}
	if err := s.AddTasks(ctx, SystemActor, j.eff.ID, e.AutoRiskTasks(ctx, defs), "queue.split", map[string]any{"task": j.task.Key, "stage": st.ID}); err != nil {
		return err
	}
	if j.task.ClosesCluster() {
		return nil // the parts went into the group, and its closing task waits for every part
	}
	if err := s.AddTaskDeps(ctx, SystemActor, j.task.ID, keys[len(keys)-1:]); err != nil {
		return err
	}
	note := fmt.Sprintf("This task was split. %s did parts of it, and their work is in your copy. Finish what is left, so that everything this task must achieve holds. If nothing is left, say so and change nothing.", strings.Join(keys, ", "))
	if err := s.AmendTaskPrompt(ctx, SystemActor, j.task.ID, note); err != nil {
		return err
	}
	return e.dropTries(ctx, j)
}

func (e *Engine) partsOf(ctx context.Context, j *judgment, out schema.JudgeOut) ([]model.TaskDef, error) {
	tasks, err := e.deps.Store.ListTasks(ctx, j.eff.ID)
	if err != nil {
		return nil, err
	}
	defs := make([]model.TaskDef, 0, len(out.Tasks))
	for i, part := range out.Tasks {
		d := model.TaskDef{Key: nextTaskKey(tasks, j.task.Key, "S"), Phase: j.task.Phase, Title: part.Title, Prompt: part.Prompt,
			Acceptance: part.Acceptance, FilesTouched: part.FilesTouched, Toolchains: j.task.Toolchains,
			Cluster: j.task.Cluster, Part: addedPart(j.task)}
		if i > 0 && !onOneBranch(j.task) {
			d.DependsOn = []string{defs[i-1].Key}
		}
		defs = append(defs, d)
		tasks = append(tasks, model.Task{TaskDef: d})
	}
	return defs, nil
}

// dropTries puts the task's copy back to where it started, which its next try brings up to date (catchUp).
func (e *Engine) dropTries(ctx context.Context, j *judgment) error {
	base, err := os.ReadFile(e.baseCommitFile(j.task.ID))
	if err != nil {
		return nil // no copy was ever made
	}
	return e.deps.Git.ResetTask(ctx, j.proj.RepoPath, j.last.Worktree, strings.TrimSpace(string(base)))
}
