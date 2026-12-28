package engine

import (
	"context"
	"path"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// A new test file beside a file of the task belongs to the task, whatever its name (T36). Some faults cannot be
// shown in the test file that is there, and a test that another task writes before the code can only fail.

// adoptNewTests makes the new tests that the worker wrote the task's own, so that they are checked and committed. It
// comes before the check stage is made: a task that changes while it is checked makes the check worthless.
func (e *Engine) adoptNewTests(ctx context.Context, c *chain) error {
	if len(c.task.FilesTouched) == 0 || c.task.IsResearch() {
		return nil
	}
	written, err := e.deps.Git.NewFiles(ctx, c.proj.RepoPath, c.att.Worktree)
	if err != nil {
		return err
	}
	var tests []schema.NeededFile
	for _, f := range written {
		if besideAFileOf(c.task.TaskDef, f) && !model.Covers(c.task.FilesTouched, f) {
			tests = append(tests, schema.NeededFile{Path: f})
		}
	}
	owners, err := e.unpassedFileOwners(ctx, c.eff, c.task, tests)
	if err != nil {
		return err
	}
	var own []string
	for _, f := range tests {
		if !willBeWritten(owners, f.Path) {
			own = append(own, f.Path)
		}
	}
	if len(own) == 0 {
		return nil
	}
	if err := e.deps.Store.AllowTaskFiles(ctx, SystemActor, c.task.ID, own); err != nil {
		return err
	}
	c.task, err = e.deps.Store.GetTask(ctx, c.task.ID)
	return err
}

// besideAFileOf says whether test is a test in the folder of a file that the task writes. In a cluster the setup task
// has written the tests (C6), so there only a repair may bring one: it shows that the fault is gone.
func besideAFileOf(t model.TaskDef, test string) bool {
	if t.Cluster != "" && t.Part != model.PartRepair && !t.WritesOnBranch() || !model.IsTestFile(test) {
		return false
	}
	for _, f := range t.FilesTouched {
		if path.Dir(path.Clean(f)) == path.Dir(path.Clean(test)) {
			return true
		}
	}
	return false
}

// filesBefore lists the files that were there when the task started; none when that is not known.
func (e *Engine) filesBefore(ctx context.Context, c *chain) ([]string, error) {
	base := e.taskBase(ctx, c.eff.ID, c.task.ID)
	if base == "" {
		return nil, nil
	}
	return e.deps.Git.FilesAt(ctx, c.proj.RepoPath, base)
}
