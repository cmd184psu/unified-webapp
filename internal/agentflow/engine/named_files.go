package engine

import (
	"context"
	"path/filepath"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// Only the files a task names are checked and committed (T2, T9).

func (c *chain) trailers() gitsvc.Trailers {
	return gitsvc.Trailers{Task: taskName(c.task), Attempt: c.att.N}
}

// commitTask commits the task's own files in its copy.
func (e *Engine) commitTask(ctx context.Context, c *chain, msg string) error {
	_, err := e.deps.Git.CommitNamed(ctx, c.proj.RepoPath, c.att.Worktree, msg, c.trailers(), model.WritableFiles(c.task.TaskDef))
	return err
}

// setAsideUnnamed moves what the task does not name out of its copy, into the folder aside. A task that
// names no files, as in an imported queue, keeps all it wrote.
func (e *Engine) setAsideUnnamed(ctx context.Context, c *chain, aside string) ([]string, error) {
	files := model.WritableFiles(c.task.TaskDef)
	if len(files) == 0 {
		return nil, nil
	}
	return e.deps.Git.SetAsideUnnamed(ctx, c.proj.RepoPath, c.att.Worktree, files, aside)
}

// catchUpAside is where files go that are taken out before a new try, when no check stage has run yet.
func (e *Engine) catchUpAside(c *chain) string {
	return filepath.Join(filepath.Dir(e.baseCommitFile(c.task.ID)), "left-out-"+strconv.FormatInt(c.att.ID, 10))
}

// leftOutWarnings tell the worker and the work reviewer what was taken out before the checks ran.
func leftOutWarnings(files []string) []string {
	var out []string
	for _, f := range files {
		out = append(out, "took out "+f+": this task does not name it, so the change was not checked and will not be committed. If the task cannot be done without it, ask for it in needs_files.")
	}
	return out
}
