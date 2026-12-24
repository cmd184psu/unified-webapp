package engine

import (
	"context"
	"errors"
	"fmt"
	"log"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The parts of a group are gathered on a branch of their own (C8). That branch and its copy belong to the task
// that closes the group: when the group is good, the closing task merges them like any other task's work (C9).

// place is where finished work is gathered: a branch, and the copy it is checked out in.
type place struct{ branch, dir string }

// joinBranch is the branch a task's work is merged into. It may be empty before the effort has a branch.
func joinBranch(ef model.Effort, t model.Task) string {
	if t.JoinsCluster() {
		return gitsvc.TaskBranch(effortName(ef.ID), t.Cluster)
	}
	return ef.IntegrationBranch
}

// joinPlace is the place a task's work is merged into. It is made when it is not there yet.
func (e *Engine) joinPlace(ctx context.Context, proj store.Project, effort int64, t model.Task) (place, error) {
	if t.JoinsCluster() {
		return e.clusterPlace(ctx, proj, effort, t.Cluster)
	}
	branch, dir, err := e.ensureIntegration(ctx, proj, effort)
	return place{branch, dir}, err
}

// clusterPlace is the branch and copy of a group. A new one starts from the effort's newest code.
func (e *Engine) clusterPlace(ctx context.Context, proj store.Project, effort int64, cluster string) (place, error) {
	e.clusterMu.Lock()
	defer e.clusterMu.Unlock()
	g, name := e.deps.Git, effortName(effort)
	if wt, err := g.ReuseWorktree(ctx, proj.RepoPath, proj.Slug, name, cluster); err == nil {
		return place{wt.Branch, wt.Path}, nil
	}
	closing, err := e.closingTask(ctx, effort, cluster)
	if err != nil {
		return place{}, err
	}
	_, dir, err := e.ensureIntegration(ctx, proj, effort)
	if err != nil {
		return place{}, err
	}
	head, err := g.Head(ctx, dir)
	if err != nil {
		return place{}, err
	}
	wt, err := g.AddTaskWorktree(ctx, proj.RepoPath, proj.Slug, name, cluster, head.Commit)
	if err != nil {
		return place{}, err
	}
	pl := place{wt.Branch, wt.Path}
	err = e.writeBaseCommit(closing.ID, head.Commit)
	if err == nil {
		err = e.addNamesOfOthers(ctx, proj, effort, closing, pl)
	}
	if err != nil {
		return place{}, errors.Join(err, e.dropPlace(ctx, proj, pl))
	}
	return pl, nil
}

func (e *Engine) dropPlace(ctx context.Context, proj store.Project, pl place) error {
	ctx = context.WithoutCancel(ctx)
	if err := e.deps.Git.RemoveWorktree(ctx, proj.RepoPath, pl.dir); err != nil {
		return err
	}
	return e.deps.Git.DeleteBranch(ctx, proj.RepoPath, pl.branch)
}

// closingTask is the task that closes a group.
func (e *Engine) closingTask(ctx context.Context, effort int64, cluster string) (model.Task, error) {
	tasks, err := e.deps.Store.ListTasks(ctx, effort)
	if err != nil {
		return model.Task{}, err
	}
	for _, t := range tasks {
		if t.Key == cluster && t.ClosesCluster() {
			return t, nil
		}
	}
	return model.Task{}, fmt.Errorf("the group %q has no closing task: %w", cluster, store.ErrNotFound)
}

// addNamesOfOthers merges in the unfinished groups that this one builds on. Their agreed names are there from
// the start, and that is all the parts of this group need (C3).
func (e *Engine) addNamesOfOthers(ctx context.Context, proj store.Project, effort int64, closing model.Task, pl place) error {
	g := e.deps.Git
	for _, key := range closing.DependsOn {
		if _, err := e.closingTask(ctx, effort, key); errors.Is(err, store.ErrNotFound) {
			continue // a task, not a group
		} else if err != nil {
			return err
		}
		branch := gitsvc.TaskBranch(effortName(effort), key)
		if len(g.ExistingBranches(ctx, proj.RepoPath, []string{branch})) == 0 {
			continue // closed already: its code came with the effort's branch
		}
		if _, err := g.Merge(ctx, proj.RepoPath, pl.dir, pl.branch, branch); err != nil {
			return fmt.Errorf("bring in the names of the group %s: %w", key, err)
		}
	}
	return nil
}

// bringInOutside merges the effort's newest code into the group's branch for a part that waited for a task
// outside the group. A clash is left for the merge of the finished group, which can solve one.
func (e *Engine) bringInOutside(ctx context.Context, proj store.Project, effort int64, t model.Task, pl place) error {
	if t.Part != model.PartFile {
		return nil
	}
	tasks, err := e.deps.Store.ListTasks(ctx, effort)
	if err != nil || !waitsOutside(tasks, t) {
		return err
	}
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	closing, err := e.closingTask(ctx, effort, t.Cluster)
	if err != nil {
		return err
	}
	e.clusterMu.Lock()
	defer e.clusterMu.Unlock()
	return e.mergeEffortInto(ctx, proj, ef, closing, pl)
}

func waitsOutside(tasks []model.Task, t model.Task) bool {
	group := map[string]string{}
	for _, o := range tasks {
		group[o.Key] = o.Cluster
	}
	for _, d := range t.DependsOn {
		if group[d] != t.Cluster {
			return true
		}
	}
	return false
}

// mergeEffortInto merges the effort's branch into a group's. A clash changes nothing and is only logged.
func (e *Engine) mergeEffortInto(ctx context.Context, proj store.Project, ef model.Effort, closing model.Task, pl place) error {
	g := e.deps.Git
	tip, err := g.HeadOfBranch(ctx, proj.RepoPath, ef.IntegrationBranch)
	if err != nil {
		return err
	}
	clashes, err := g.PrepareConflictRepair(ctx, proj.RepoPath, pl.dir, ef.IntegrationBranch)
	if err == nil && len(clashes) == 0 {
		err = g.CompleteMerge(ctx, proj.RepoPath, pl.dir)
	}
	if err != nil || len(clashes) > 0 {
		log.Printf("agentflow: effort %d, group %s: the newest code is merged later, with the finished group (%v %v)", ef.ID, closing.Key, clashes, err)
		_ = g.AbortMerge(ctx, proj.RepoPath, pl.dir) // nothing to abort is fine
		return nil
	}
	return e.writeBaseCommit(closing.ID, tip)
}
