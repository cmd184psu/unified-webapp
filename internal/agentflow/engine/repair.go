package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// needsRepairPrefix marks the reason a task waits in the needs-repair state
// (D9). It stays on the task until the owner resets the task or a later
// retry clean succeeds.
const needsRepairPrefix = "needs repair: "

// gitOperationMarkers name the git state files that mean an operation is still
// in progress. A clean `git status` can hide them, so retry clean checks them
// before it throws the worktree away.
var gitOperationMarkers = []struct {
	path string
	name string
}{
	{"MERGE_HEAD", "merge"},
	{"CHERRY_PICK_HEAD", "cherry-pick"},
	{"REVERT_HEAD", "revert"},
	{"rebase-merge", "rebase"},
	{"rebase-apply", "rebase"},
}

// retryClean rebuilds a halted task's worktree from the current integration
// head (D9). It refuses a worktree that has uncommitted work or that git still
// holds in the middle of a merge, rebase, cherry-pick or revert: instead of
// destroying a half state it puts the task in needs repair with the reason, so
// no seat is run against that state. The reason is stored in the task's
// needs_repair_reason and stays until the owner resets the task or a later
// retry clean succeeds.
//
// On success the worktree is recreated on the task branch from the integration
// head, that head is recorded as the task's base commit, and the recreated
// state is verified clean before the task's waiting reason is cleared.
func (e *Engine) retryClean(ctx context.Context, task int64) error {
	s := e.deps.Store
	proj, ef, t, err := e.locateTask(ctx, task)
	if err != nil {
		return err
	}
	set, err := s.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return err
	}
	status, err := s.TaskStatuses(ctx, ef.ID, e.limitsFor(set))
	if err != nil {
		return err
	}
	if st := status[t.Key]; !st.Halted() {
		return fmt.Errorf("task %d is %s, not halted: %w", task, st, store.ErrConflict)
	}
	g := e.deps.Git
	if g == nil {
		return fmt.Errorf("task %d: retry clean needs the git service", task)
	}

	if t.ClosesCluster() { // its copy holds the finished parts of the group: there is nothing to start over
		return s.ClearNeedsRepair(ctx, task)
	}
	if t.WritesOnBranch() {
		if err := e.freshCopy(ctx, proj, ef.ID, t); err != nil {
			return e.needsRepair(ctx, task, "the task's copy could not be made again: "+err.Error())
		}
		return s.ClearNeedsRepair(ctx, task)
	}
	name, tname := effortName(ef.ID), taskName(t)
	from, err := e.joinPlace(ctx, proj, ef.ID, t)
	if err != nil {
		return e.needsRepair(ctx, task, "the effort's integration worktree could not be prepared: "+err.Error())
	}
	start, err := e.acceptedCommit(ctx, proj.RepoPath, from.branch)
	if err != nil {
		return e.needsRepair(ctx, task, "the integration head could not be read: "+err.Error())
	}
	wt := e.taskWorktreePath(proj.Slug, ef.ID, t)
	if _, err := os.Lstat(wt); err == nil {
		if err := e.abortStaleBaseRefresh(ctx, proj, t.ID, wt, start); err != nil {
			return e.needsRepair(ctx, task, "the task worktree's stale base-refresh merge could not be ended: "+err.Error())
		}
		if err := e.dropReleaseMerge(ctx, proj, ef.ID, t, wt); err != nil {
			return e.needsRepair(ctx, task, "the merge in the task worktree could not be ended: "+err.Error())
		}
		if reason := e.taskWorktreeIssue(ctx, proj, wt); reason != "" {
			return e.needsRepair(ctx, task, reason)
		}
		if err := g.RemoveWorktree(ctx, proj.RepoPath, wt); err != nil {
			return e.needsRepair(ctx, task, "the task worktree could not be removed: "+err.Error())
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return e.needsRepair(ctx, task, "the task worktree could not be read: "+err.Error())
	}
	branch := gitsvc.TaskBranch(name, tname)
	if len(g.ExistingBranches(ctx, proj.RepoPath, []string{branch})) > 0 {
		if err := g.DeleteBranch(ctx, proj.RepoPath, branch); err != nil && !errors.Is(err, gitsvc.ErrForbiddenRef) {
			return e.needsRepair(ctx, task, "the task branch could not be deleted: "+err.Error())
		}
	}
	nwt, err := g.AddTaskWorktree(ctx, proj.RepoPath, proj.Slug, name, tname, start)
	if err != nil {
		return e.needsRepair(ctx, task, "the task worktree could not be recreated: "+err.Error())
	}
	if err := e.writeBaseCommit(t.ID, start); err != nil {
		return e.needsRepair(ctx, task, "the base commit could not be recorded: "+err.Error())
	}
	if reason := e.recreatedWorktreeIssue(ctx, proj, nwt, name, tname, start); reason != "" {
		return e.needsRepair(ctx, task, reason)
	}
	return s.ClearNeedsRepair(ctx, task)
}

// taskWorktreeIssue says why an existing task worktree cannot be thrown away,
// or "" when it is a clean, registered worktree with no git operation in
// progress.
func (e *Engine) taskWorktreeIssue(ctx context.Context, proj store.Project, wt string) string {
	g := e.deps.Git
	admin, err := g.AdminGitDir(ctx, proj.RepoPath, wt)
	if err != nil {
		return "the task worktree is not a registered agentflow worktree: " + err.Error()
	}
	if marker, err := gitOperationMarker(admin); err != nil {
		return "the task worktree's git state could not be read: " + err.Error()
	} else if marker != "" {
		return "the task worktree has " + marker
	}
	h, err := g.Head(ctx, wt)
	if err != nil {
		return "the task worktree's head could not be read: " + err.Error()
	}
	clean, err := g.CleanAt(ctx, proj.RepoPath, wt, h.Commit)
	if err != nil {
		return "the task worktree's state could not be checked: " + err.Error()
	}
	if !clean {
		return "the task worktree has uncommitted work"
	}
	return ""
}

// recreatedWorktreeIssue verifies a worktree retry clean just recreated: it
// must be the task's registered worktree, clean, at the recorded base and free
// of git operation markers.
func (e *Engine) recreatedWorktreeIssue(ctx context.Context, proj store.Project, wt gitsvc.Worktree, effort, task, base string) string {
	g := e.deps.Git
	if _, err := g.ReuseWorktree(ctx, proj.RepoPath, proj.Slug, effort, task); err != nil {
		return "the recreated task worktree is not registered on the task branch: " + err.Error()
	}
	if marker, err := gitOperationMarkerOf(ctx, g, proj.RepoPath, wt.Path); err != nil {
		return "the recreated task worktree's git state could not be read: " + err.Error()
	} else if marker != "" {
		return "the recreated task worktree has " + marker
	}
	clean, err := g.CleanAt(ctx, proj.RepoPath, wt.Path, base)
	if err != nil {
		return "the recreated task worktree's state could not be checked: " + err.Error()
	}
	if !clean {
		return "the recreated task worktree is not clean at the recorded base commit"
	}
	return ""
}

func gitOperationMarkerOf(ctx context.Context, g *gitsvc.Service, repo, wt string) (string, error) {
	admin, err := g.AdminGitDir(ctx, repo, wt)
	if err != nil {
		return "", err
	}
	return gitOperationMarker(admin)
}

// gitOperationMarker returns the operation a worktree's admin git directory
// shows in progress, or "" when none is.
func gitOperationMarker(admin string) (string, error) {
	for _, m := range gitOperationMarkers {
		_, err := os.Lstat(filepath.Join(admin, m.path))
		switch {
		case err == nil:
			return "an unfinished " + m.name + " (" + m.path + " is present)", nil
		case errors.Is(err, os.ErrNotExist):
		default:
			return "", err
		}
	}
	return "", nil
}

// writeBaseCommit records the integration commit a task's worktree was
// recreated from. It lives outside the worktree.
func (e *Engine) writeBaseCommit(task int64, commit string) error {
	f := e.baseCommitFile(task)
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	return os.WriteFile(f, []byte(commit), 0o600)
}

// needsRepair puts the task in needs repair with the reason and returns an
// error naming it (D9). Nothing is started against the state the check
// refused.
func (e *Engine) needsRepair(ctx context.Context, task int64, reason string) error {
	reason = needsRepairPrefix + strings.TrimSpace(reason)
	if err := e.deps.Store.SetNeedsRepair(ctx, task, reason); err != nil {
		return err
	}
	// A refused retry is a conflict from the caller's point of view (the task
	// stays halted), so the HTTP layer answers 409 instead of 500.
	return fmt.Errorf("%s: %w", reason, store.ErrConflict)
}
