package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// effortObsolete is the only gate for deleting an effort's artifacts (FR-2,
// D5). It re-checks everything that could have changed since the effort was
// recorded complete: the effort's status, every task's derived status, any
// unresolved attention item, and the reachability of the release commit recorded
// by release_merged from the release branch and, when the project pushes, from
// the publish remote. It performs no writes, so it is safe to repeat.
//
// It returns true with an empty reason when the effort may be cleaned. A false
// result carries the reason nothing may be removed.
// effortObsolete is the public gate; it delegates to a cycle-safe helper so a
// chain of split efforts cannot recurse forever.
func (e *Engine) effortObsolete(ctx context.Context, effort int64) (bool, string, error) {
	return e.effortObsoleteSeen(ctx, effort, map[int64]bool{})
}

func (e *Engine) effortObsoleteSeen(ctx context.Context, effort int64, visiting map[int64]bool) (bool, string, error) {
	s := e.deps.Store

	if visiting[effort] {
		return false, fmt.Sprintf("cyclic dependency among efforts at %d", effort), nil
	}
	visiting[effort] = true
	defer delete(visiting, effort)

	ef, err := s.GetEffort(ctx, effort)
	if err != nil {
		return false, "", err
	}

	// An effort another effort depends on (one of its started child efforts is
	// not yet obsolete) cannot be cleaned; the cleaner retries later.
	children, err := s.StartedChildEfforts(ctx, effort)
	if err != nil {
		return false, "", err
	}
	for _, child := range children {
		obsolete, reason, err := e.effortObsoleteSeen(ctx, child, visiting)
		if err != nil {
			return false, "", err
		}
		if !obsolete {
			return false, fmt.Sprintf("effort %d depends on child effort %d that is not obsolete: %s", effort, child, reason), nil
		}
	}

	// An abandoned effort becomes obsolete the moment its abandon event is
	// recorded (D1). Requiring the event keeps a half-finished abandon from
	// being treated as obsolete.
	if ef.Status == model.EffortAbandoned {
		ev, err := s.LatestEffortEvent(ctx, effort, "effort.abandon")
		if err != nil {
			return false, "", err
		}
		if ev.ID == 0 {
			return false, "effort is abandoned but its abandon event is not recorded", nil
		}
		return true, "", nil
	}

	if ef.Status != model.EffortComplete {
		return false, fmt.Sprintf("effort is %s, not complete", ef.Status), nil
	}

	proj, err := s.GetProject(ctx, ef.Project)
	if err != nil {
		return false, "", err
	}
	set, err := s.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return false, "", err
	}
	lim := e.limitsFor(set)

	statuses, err := s.TaskStatuses(ctx, effort, lim)
	if err != nil {
		return false, "", err
	}
	if len(statuses) == 0 {
		return false, "effort has no tasks", nil
	}
	for key, st := range statuses {
		if st != model.StatusPassed && st != model.StatusOverridden {
			return false, fmt.Sprintf("task %s is %s, not passed", key, st), nil
		}
	}

	// effortAttention is derived, so it can surface an unresolved item even
	// for an effort that has already been marked complete.
	items, err := e.effortAttention(ctx, proj.Slug, ef, lim)
	if err != nil {
		return false, "", err
	}
	if len(items) > 0 {
		return false, "unresolved attention item: " + items[0].Kind + ": " + items[0].Message, nil
	}

	ev, err := s.LatestReleaseEvent(ctx, effort, eventReleaseMerged)
	if err != nil {
		return false, "", err
	}
	if ev.ID == 0 {
		return false, "release has not been merged", nil
	}

	var view ReleaseView
	if err := json.Unmarshal([]byte(ev.DetailJSON), &view); err != nil {
		return false, "", err
	}
	commit := ""
	branch := view.Branch
	if branch == "" {
		branch = proj.ReleaseBranch
	}
	if view.Candidate != nil {
		commit = view.Candidate.Commit
	}
	if commit == "" {
		return false, "release_merged did not record a commit", nil
	}
	if branch == "" {
		return false, "project has no release branch", nil
	}

	ok, err := gitAncestor(ctx, proj.RepoPath, commit, "refs/heads/"+branch)
	if err != nil {
		return false, "", err
	}
	if !ok {
		return false, fmt.Sprintf("release commit %s is not reachable from release branch %s", commit, branch), nil
	}

	if proj.PublishRemote != "" {
		remoteTip, err := e.deps.Git.RemoteBranchTip(ctx, proj.RepoPath, proj.PublishRemote, branch)
		if err != nil {
			return false, "", err
		}
		if remoteTip == "" {
			return false, fmt.Sprintf("release branch %s is not published on %s", branch, proj.PublishRemote), nil
		}
		ok, err := gitAncestor(ctx, proj.RepoPath, commit, remoteTip)
		if err != nil {
			return false, "", err
		}
		if !ok {
			return false, fmt.Sprintf("release commit %s is not reachable from %s/%s", commit, proj.PublishRemote, branch), nil
		}
	}

	return true, "", nil
}

// gitAncestor reports whether commit is an ancestor of ref (a branch ref or a
// commit) in repo. It uses git directly so the check is exact for the named ref
// rather than preferring a remote copy.
func gitAncestor(ctx context.Context, repo, commit, ref string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "merge-base", "--is-ancestor", commit, ref)
	if err := cmd.Run(); err == nil {
		return true, nil
	} else if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
		return false, nil
	} else {
		return false, err
	}
}
