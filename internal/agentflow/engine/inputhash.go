package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// stageInputHash fingerprints the inputs this stage actually depends on. It is
// deliberately narrower than QueueHash: an edit to another task's note must not
// make an unchanged task's reviewed stage stale.
//
// The hash covers the task and its transitive dependency definitions. For a
// stage that only reads the worktree (verify, review, merge), it also covers
// the attempt's current commit and worktree diff, the rulings/policy header
// that applies to the task, and, for a reviewer, the exact review prompt
// (which includes the worker log, verify evidence and dependency files).
// Stages that produce the tree (worker, cleanup, merger) omit the worktree:
// their own output is not an input, and a worker stage is submitted before its
// worktree exists.
func (e *Engine) stageInputHash(ctx context.Context, project string, st model.Stage) (string, error) {
	if st.Attempt == 0 {
		// Effort stages (plan, review, compile) are not task-scoped.
		return "", nil
	}
	att, err := e.deps.Store.GetAttempt(ctx, st.Attempt)
	if err != nil {
		return "", err
	}
	task, err := e.deps.Store.GetTask(ctx, att.Task)
	if err != nil {
		return "", err
	}
	tasks, err := e.deps.Store.ListQueueTasks(ctx, task.Queue)
	if err != nil {
		return "", err
	}
	defs := make([]model.TaskDef, len(tasks))
	for i := range tasks {
		defs[i] = tasks[i].TaskDef
	}
	h := sha256.New()
	fmt.Fprintf(h, "role\x00%s\n", st.Role)
	fmt.Fprintf(h, "task\x00%s\n", model.TaskHash(defs, task.Key))
	if !stageReadsWorktree(st.Role) {
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	if e.deps.Git != nil && att.Worktree != "" {
		if head, err := e.deps.Git.Head(ctx, att.Worktree); err == nil {
			fmt.Fprintf(h, "commit\x00%s\n", head.Commit)
		}
		if proj, err := e.deps.Store.GetProject(ctx, project); err == nil {
			// Diff against HEAD rather than WorktreeDiff so untracked files a worker
			// created are part of the tree input too.
			if head, herr := e.deps.Git.Head(ctx, att.Worktree); herr == nil {
				if diff, derr := e.deps.Git.Diff(ctx, proj.RepoPath, att.Worktree, head.Commit, 1<<20); derr == nil {
					fmt.Fprintf(h, "tree\x00%s\n", diff)
				}
			}
		}
	}
	if header := e.rulingHeader(ctx, st, project, task.FilesTouched); header != "" {
		fmt.Fprintf(h, "policy\x00%s\n", header)
	}
	if st.Role == "reviewer" {
		prompt, err := e.buildPrompt(ctx, st, project)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "review\x00%s\n", prompt)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// stageReadsWorktree reports whether a stage's output depends on the tree it
// finds. A worker, cleanup or merger creates that tree, so hashing it would
// make the stage stale as soon as its own output landed (and a worker's
// worktree does not exist yet when its stage is submitted).
func stageReadsWorktree(role string) bool {
	switch role {
	case "verify", "reviewer", "merge":
		return true
	}
	return false
}
