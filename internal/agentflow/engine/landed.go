package engine

import (
	"context"
	"encoding/json"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// notLanded says why a released build is not finished yet: the project works from one branch and releases to
// another, and the branch it works from does not have the code. It is "" when the code is where it belongs. Such a
// build used to be called complete while nothing told the owner that its code was still waiting on a side branch.
func (e *Engine) notLanded(ctx context.Context, p store.Project, ef model.Effort) (string, error) {
	if p.BaseBranch == "" || p.BaseBranch == p.ReleaseBranch {
		return "", nil
	}
	ev, err := e.deps.Store.LatestReleaseEvent(ctx, ef.ID, eventReleaseMerged)
	if err != nil || ev.ID == 0 {
		return "", err
	}
	var view ReleaseView
	if err := json.Unmarshal([]byte(ev.DetailJSON), &view); err != nil || view.Candidate == nil {
		return "", err
	}
	in, err := e.deps.Git.HasLanded(ctx, p.RepoPath, p.PublishRemote, p.BaseBranch, view.Candidate.Commit)
	if err != nil {
		return "Cannot tell whether " + p.BaseBranch + " has this build: " + clip(err.Error(), 300), nil
	}
	if in {
		return "", nil
	}
	return "The code is on " + view.Branch + " but not on " + p.BaseBranch + ", the branch this project works from. Merge " + view.Branch + " into " + p.BaseBranch + "; the build then completes by itself.", nil
}

// landedDue spaces out the look at the other branch, which may be on a remote.
func (e *Engine) landedDue(p store.Project) bool {
	return p.BaseBranch == "" || p.BaseBranch == p.ReleaseBranch || e.netDue("landed:"+p.Slug, netEveryDefault)
}
