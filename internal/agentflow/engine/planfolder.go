package engine

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The models that read requirements and plan get a copy of the code the build starts from. The owner's
// folder may have another branch checked out, without the work AF finished before.

func planFolderName(effort int64) string { return "plan-" + effortName(effort) }

// planFolder is that copy, made or brought up to date. A project without git history has only its folder.
func (e *Engine) planFolder(ctx context.Context, p store.Project, effort int64) (string, error) {
	if e.deps.Git == nil {
		return p.RepoPath, nil
	}
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return "", err
	}
	base := ef.BaseCommit
	if base == "" {
		if base, err = e.deps.Git.BranchTip(ctx, p.RepoPath, p.BaseBranch); err != nil || base == "" {
			return p.RepoPath, nil
		}
	}
	wt, err := e.deps.Git.ReadingCopy(ctx, p.RepoPath, p.Slug, planFolderName(effort), base)
	return wt.Path, err
}

// dropPlanFolder removes the copy once nobody plans with it. One that cannot be removed is reported in the
// log and does not hold up the build.
func (e *Engine) dropPlanFolder(ctx context.Context, p store.Project, effort int64) {
	if e.deps.Git != nil {
		e.dropReadingCopy(ctx, p, planFolderName(effort))
	}
}

// dropReadingCopy removes a copy made with ReadingCopy.
func (e *Engine) dropReadingCopy(ctx context.Context, p store.Project, name string) {
	dir := filepath.Join(e.deps.Git.WorktreeRoot(), p.Slug, "_reviews", name)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return
	}
	if err := e.deps.Git.RemoveReviewWorktree(ctx, p.RepoPath, dir); err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) {
		log.Printf("agentflow: remove the copy %s of %s: %v", name, p.Slug, err)
	}
}
