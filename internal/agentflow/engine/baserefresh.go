package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// refreshBase brings a task whose base is behind the effort tip up to date before it is verified: the
// effort tip is merged into the task branch and the base commit rewritten. A conflict leaves the merge
// in progress with markers for the model to resolve by editing files only; the engine completes the merge
// on the next verify once no marker remains. It returns a stage result only when the stage ends here.
func (e *Engine) refreshBase(ctx context.Context, c *chain, st model.Stage, p StagePayload, admin string) (*StageResult, error) {
	release, err := e.releaseToBringIn(ctx, c.eff.ID, c.task.Key)
	if err != nil {
		return nil, err
	}
	tip := e.newerTip(ctx, c, p.Effort)
	if tip == "" && (release == "" || !mergeInProgress(admin)) {
		return nil, nil
	}
	if c.task.ClosesCluster() { // nobody writes in its copy, so no clash is left there to solve
		if err := e.mergeEffortInto(ctx, c.proj, c.eff, c.task, place{gitsvc.TaskBranch(effortName(c.eff.ID), c.task.Key), c.att.Worktree}); err != nil {
			return nil, err
		}
		return nil, e.recordTree(ctx, p.Project, st)
	}
	var res *StageResult
	if mergeInProgress(admin) {
		res, err = e.finishEarlierRefresh(ctx, c, admin)
	} else {
		res, err = e.mergeTipIntoTask(ctx, c, tip)
	}
	if err != nil || res != nil {
		return res, err
	}
	return nil, e.recordTree(ctx, p.Project, st)
}

// recordTree records the hash of the tree a stage really checks, after AF itself changed the copy, so that
// the staleness check afterwards does not discard the stage. A hash that cannot be made is left as it was.
func (e *Engine) recordTree(ctx context.Context, project string, st model.Stage) error {
	ih, err := e.stageInputHash(ctx, project, st)
	if err != nil {
		return nil
	}
	return e.deps.Store.SetStageInputHash(ctx, st.ID, ih)
}

// catchUp brings a task's copy up to date before a try that reuses it: what the task wrote stays, and the
// newest finished code is merged in. A clash stays in the copy with its marks, and the worker is told.
func (e *Engine) catchUp(ctx context.Context, p StagePayload) error {
	c, err := e.loadChain(ctx, p)
	if err != nil {
		return err
	}
	admin, err := e.deps.Git.AdminGitDir(ctx, c.proj.RepoPath, c.att.Worktree)
	if err != nil || mergeInProgress(admin) {
		return err // a merge in progress is the worker's to finish; the next verify completes it
	}
	tip := e.newerTip(ctx, c, p.Effort)
	if tip == "" {
		return nil
	}
	if _, err := e.setAsideUnnamed(ctx, c, e.catchUpAside(c)); err != nil {
		return err
	}
	clash, err := e.mergeTipIntoTask(ctx, c, tip)
	if err != nil || clash == nil {
		return err
	}
	note := clash.Raw + ". Finished work of other tasks was merged into your copy, and these files now hold both versions between conflict marks (<<<<<<<, =======, >>>>>>>). Keep what both sides need and take the marks out."
	return e.deps.Store.AppendProgress(ctx, c.task.ID, c.att.ID, note)
}

// newerTip is the newest accepted commit of the branch the task joins, when it is ahead of the one the task
// started from. An empty tip means there is nothing to bring in.
func (e *Engine) newerTip(ctx context.Context, c *chain, effort int64) string {
	branch := joinBranch(c.eff, c.task)
	if branch == "" {
		b, _, err := e.ensureIntegration(ctx, c.proj, effort)
		if err != nil {
			return ""
		}
		branch = b
	}
	tip, err := e.acceptedCommit(ctx, c.proj.RepoPath, branch)
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(e.baseCommitFile(c.task.ID))
	base := strings.TrimSpace(string(b))
	if err != nil || base == "" || base == tip {
		return ""
	}
	if mb, err := e.deps.Git.MergeBase(ctx, c.proj.RepoPath, base, tip); err != nil || mb != base {
		return ""
	}
	return tip
}

// finishEarlierRefresh completes a refresh a previous verify left to the model, once no marker remains. The
// branch can be further on by now; the task starts from the commit that was merged in.
func (e *Engine) finishEarlierRefresh(ctx context.Context, c *chain, admin string) (*StageResult, error) {
	if marked := conflictMarkers(c.att.Worktree, c.touchedFiles()); len(marked) > 0 {
		return e.refreshRepair(ctx, c, "task base refresh conflict: "+strings.Join(marked, ", "))
	}
	merged, err := mergedCommit(admin)
	if err != nil {
		return nil, err
	}
	return e.completeBaseRefresh(ctx, c, merged)
}

// mergeTipIntoTask commits the worker's pending edits, so that git does not refuse the merge for them,
// and merges the tip into the task branch. It merges that commit and not the branch, which can move on meanwhile.
func (e *Engine) mergeTipIntoTask(ctx context.Context, c *chain, tip string) (*StageResult, error) {
	// An error here (nothing to commit included) is harmless: the merge below says what is wrong.
	_ = e.commitTask(ctx, c, c.task.Key+": pending work before base refresh")
	conflicts, err := e.deps.Git.PrepareMerge(ctx, c.proj.RepoPath, c.att.Worktree, tip)
	if len(conflicts) > 0 {
		return e.refreshRepair(ctx, c, "task base refresh conflict: "+strings.Join(conflicts, ", "))
	}
	if err != nil {
		_ = e.deps.Git.AbortMerge(ctx, c.proj.RepoPath, c.att.Worktree)
		return e.refreshRepair(ctx, c, "task base refresh failed: "+err.Error())
	}
	return e.completeBaseRefresh(ctx, c, tip)
}

// refreshRepair ends the verify stage as a repair with the reason, which is also put on the task.
func (e *Engine) refreshRepair(ctx context.Context, c *chain, reason string) (*StageResult, error) {
	if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, reason); err != nil {
		return nil, err
	}
	return &StageResult{Outcome: OutcomeRepair, Raw: reason}, nil
}

// mergeInProgress reports whether wt's git dir carries an in-progress merge.
func mergeInProgress(admin string) bool {
	_, err := os.Stat(filepath.Join(admin, "MERGE_HEAD"))
	return err == nil
}

// abortStaleBaseRefresh ends an engine-owned base-refresh merge left in a
// halted task's worktree while the task's recorded base is still behind the
// integration tip. retryClean calls it before rebuilding the worktree; an
// arbitrary merge marker with no pending base refresh is left alone so
// retryClean keeps refusing it.
func (e *Engine) abortStaleBaseRefresh(ctx context.Context, proj store.Project, taskID int64, wt, tip string) error {
	admin, err := e.deps.Git.AdminGitDir(ctx, proj.RepoPath, wt)
	if err != nil || !mergeInProgress(admin) {
		return nil
	}
	b, err := os.ReadFile(e.baseCommitFile(taskID))
	if err != nil {
		return nil
	}
	base := strings.TrimSpace(string(b))
	if base == "" || base == tip {
		return nil
	}
	mb, err := e.deps.Git.MergeBase(ctx, proj.RepoPath, base, tip)
	if err != nil || mb != base {
		return nil
	}
	return e.deps.Git.AbortMerge(ctx, proj.RepoPath, wt)
}

// completeBaseRefresh finishes a prepared merge (clean, or resolved by the
// model in a previous repair attempt) and refreshes the task's base commit.
// It returns a stage result to return when the merge could not be completed,
// and a real error only for a storage failure.
func (e *Engine) completeBaseRefresh(ctx context.Context, c *chain, tip string) (*StageResult, error) {
	if err := e.deps.Git.CompleteMerge(ctx, c.proj.RepoPath, c.att.Worktree); err != nil {
		_ = e.deps.Git.AbortMerge(ctx, c.proj.RepoPath, c.att.Worktree)
		return e.refreshRepair(ctx, c, "task base refresh failed: "+err.Error())
	}
	if err := e.writeBaseCommit(c.task.ID, tip); err != nil {
		return nil, err
	}
	// The conflict (if any) is resolved now; drop any stale waiting reason.
	_ = e.deps.Store.SetWaitingReason(ctx, c.task.ID, "")
	return nil, nil
}
