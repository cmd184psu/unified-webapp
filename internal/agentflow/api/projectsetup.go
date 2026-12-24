package api

import (
	"context"
	"fmt"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// setUpBranch gives a new project the branch its finished work goes into, and makes that branch when the
// folder does not have it. A folder that is no git repository yet is left to CreateProject, which says so.
func (a *API) setUpBranch(ctx context.Context, p *store.Project) error {
	dir, err := a.deps.Store.ValidateRepoDir(p.RepoPath)
	if err != nil {
		return err
	}
	if a.deps.Git == nil || !a.deps.Git.IsRepo(ctx, dir) {
		return nil
	}
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	head, err := a.deps.Git.Head(ctx, dir)
	if err != nil {
		return store.Invalid("repo_path", "the folder's git history has no commit yet; make one first")
	}
	if head.Branch == set.NewProjectBranch {
		return store.Invalid("repo_path", fmt.Sprintf("the branch %s is open in this folder, so AF could not put finished work into it. Switch the folder to another branch first, or change \"Branch for finished work\" in All settings", head.Branch))
	}
	if err := a.deps.Git.EnsureBranch(ctx, dir, set.NewProjectBranch); err != nil {
		return err
	}
	p.BaseBranch, p.ReleaseBranch = set.NewProjectBranch, set.NewProjectBranch
	return nil
}
