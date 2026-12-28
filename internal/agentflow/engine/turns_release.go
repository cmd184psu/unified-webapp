package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// mergeWaits starts what the build screen says while a finished build may not merge yet.
const mergeWaits = "It is built, and merges when "

// waitsToMerge says whether a finished build is held back by one in front of it. It holds no slot then.
func (e *Engine) waitsToMerge(effort int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.HasPrefix(e.planWaiting[effort], mergeWaits)
}

// holdMerge keeps a finished build from merging when it changed a file outside its plan that a build in front of it
// also touches. Once that one is finished, the release is prepared on top of it and checked again.
func (e *Engine) holdMerge(ctx context.Context, p store.Project, ef model.Effort) (bool, error) {
	why, err := e.mergeWaitsFor(ctx, p, ef)
	if err != nil {
		return false, err
	}
	if why != "" || e.waitsToMerge(ef.ID) {
		e.setPlanWaiting(ef.ID, why)
	}
	return why != "", nil
}

// mergeWaitsFor is why a finished build may not merge yet, or empty when it may.
func (e *Engine) mergeWaitsFor(ctx context.Context, p store.Project, ef model.Effort) (string, error) {
	inFront, err := e.buildsInFront(ctx, ef)
	if err != nil || len(inFront) == 0 {
		return "", err
	}
	outside, err := e.changedOutsidePlan(ctx, p, ef)
	if err != nil || len(outside) == 0 {
		return "", err
	}
	for _, o := range inFront {
		files, err := e.effortFiles(ctx, o)
		if err != nil {
			return "", err
		}
		changed, err := e.filesChangedBy(ctx, p, o)
		if err != nil {
			return "", err
		}
		if shared := turnsSharedFiles(outside, append(files, changed...)); len(shared) > 0 {
			return fmt.Sprintf("%s“%s” is finished: it changed %s, which was not in its plan and which that build touches too.",
				mergeWaits, o.Title, strings.Join(shared, ", ")), nil
		}
	}
	return "", nil
}

// changedOutsidePlan are the files a build changed that its plan does not name.
func (e *Engine) changedOutsidePlan(ctx context.Context, p store.Project, ef model.Effort) ([]string, error) {
	changed, err := e.filesChangedBy(ctx, p, ef)
	if err != nil {
		return nil, err
	}
	planned, err := e.plannedFiles(ctx, ef.ID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range changed {
		if !slices.Contains(planned, f) {
			out = append(out, f)
		}
	}
	return out, nil
}

// plannedFiles are the files of the newest plan. The queue may hold more by now: tasks are given files while they are
// built, and a later build never saw those.
func (e *Engine) plannedFiles(ctx context.Context, effort int64) ([]string, error) {
	plans, err := e.effortPlans(ctx, effort)
	if err != nil || len(plans) == 0 {
		return nil, err
	}
	return turnsPlanFiles(plans[len(plans)-1]), nil
}

// filesChangedBy are the files a build changed on its own branch so far.
func (e *Engine) filesChangedBy(ctx context.Context, p store.Project, ef model.Effort) ([]string, error) {
	if ef.IntegrationBranch == "" || e.deps.Git == nil {
		return nil, nil
	}
	if _, err := e.deps.Git.HeadOfBranch(ctx, p.RepoPath, ef.IntegrationBranch); err != nil {
		return nil, nil // nothing is built yet
	}
	return e.deps.Git.ChangedOnBranch(ctx, p.RepoPath, p.ReleaseBranch, ef.IntegrationBranch)
}
