package engine

// The consolidation branch. A project with a release_branch already delivers each finished effort there after a verify and a
// review. These steps close the loop around it: before a release the release branch is synced from the project's remote,
// after it the branch is published, and the branches the release made redundant are retired, locally and on the remote.
//
// Nothing here ever touches main. The only ref pushed is the release branch, without force; a push the remote rejects is
// answered by syncing again, never by overwriting.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const (
	eventReleasePublished = "release.published"
	eventBranchesRetired  = "branches.retired"

	// netEveryDefault spaces the network steps (sync, publish retry, retirement sweep) so the dispatcher's tick never
	// turns into a stream of fetches.
	netEveryDefault = 45 * time.Second
	sweepEvery      = 10 * time.Minute
	sweepBatch      = 5
)

// netDue reports whether the named network step may run now, and records the attempt. A negative netEvery turns the
// spacing off (tests).
func (e *Engine) netDue(key string, every time.Duration) bool {
	if e.netEvery < 0 {
		return true
	}
	if e.netEvery > 0 && every == netEveryDefault {
		every = e.netEvery
	}
	e.netMu.Lock()
	defer e.netMu.Unlock()
	if e.netAt == nil {
		e.netAt = map[string]time.Time{}
	}
	now := e.deps.Clock()
	if last, ok := e.netAt[key]; ok && now.Sub(last) < every {
		return false
	}
	e.netAt[key] = now
	return true
}

// publishStall counts consecutive publish rejections whose sync moved nothing. reset clears the count.
func (e *Engine) publishStall(effort int64, reset bool) int {
	e.netMu.Lock()
	defer e.netMu.Unlock()
	if reset {
		delete(e.pubStall, effort)
		return 0
	}
	if e.pubStall == nil {
		e.pubStall = map[int64]int{}
	}
	e.pubStall[effort]++
	return e.pubStall[effort]
}

// syncRelease takes the remote's release branch into the local one. ok is false when the release is blocked (the reason is
// recorded) or on error; moved is true when the local branch changed, so a candidate prepared against the old tip is stale.
func (e *Engine) syncRelease(ctx context.Context, p store.Project, effort int64, force bool) (ok, moved bool, err error) {
	if p.PublishRemote == "" || p.ReleaseBranch == "" {
		return true, false, nil
	}
	if !force && !e.netDue("sync:"+p.Slug, netEveryDefault) {
		return true, false, nil
	}
	block := func(reason string) (bool, bool, error) {
		_, err := e.releaseBlocked(ctx, effort, p.ReleaseBranch, reason)
		return false, false, err
	}
	res, err := e.deps.Git.SyncRelease(ctx, p.RepoPath, p.PublishRemote, p.ReleaseBranch)
	switch {
	case errors.Is(err, gitsvc.ErrReleaseConflict):
		return block(p.ReleaseBranch + " and " + p.PublishRemote + "/" + p.ReleaseBranch + " have conflicting changes. Merge them by hand; the release resumes by itself.")
	case errors.Is(err, gitsvc.ErrRemoteUnreachable):
		return block("Cannot reach " + p.PublishRemote + " to sync " + p.ReleaseBranch + ": " + clip(err.Error(), 300))
	case errors.Is(err, gitsvc.ErrReleaseCheckedOut):
		return block("Release branch is checked out or busy: " + p.ReleaseBranch + releaseWhy(err))
	case err != nil:
		return block("Could not sync " + p.ReleaseBranch + " from " + p.PublishRemote + ": " + clip(err.Error(), 300))
	}
	// A sync that succeeds after the release was blocked lets it resume.
	if status, serr := e.ReleaseStatus(ctx, effort); serr == nil && status != nil && status.State == "blocked" {
		if rerr := e.noteEffort(ctx, SystemActor, eventReleaseResumed, effort, ReleaseView{Branch: p.ReleaseBranch}); rerr != nil {
			return false, false, rerr
		}
		e.changed()
	}
	switch res.Action {
	case "fast-forward", "merged", "created":
		return true, true, nil
	}
	return true, false, nil
}

// finishRelease runs once an effort's release is merged locally and publishes the release branch. It returns true when
// nothing is left to do, false to be called again on the next pass. Retiring the effort's branches comes later, in
// completeEffort, once the integration worktree that holds the branch checked out is gone.
func (e *Engine) finishRelease(ctx context.Context, p store.Project, ef model.Effort) (bool, error) {
	s, g := e.deps.Store, e.deps.Git
	if p.PublishRemote != "" {
		pub, err := s.LatestReleaseEvent(ctx, ef.ID, eventReleasePublished)
		if err != nil {
			return false, err
		}
		if pub.ID == 0 {
			if !e.netDue("publish:"+p.Slug, netEveryDefault) {
				return false, nil
			}
			tip, err := g.PublishRelease(ctx, p.RepoPath, p.PublishRemote, p.ReleaseBranch)
			switch {
			case errors.Is(err, gitsvc.ErrPublishRefused):
				msg := strings.TrimPrefix(err.Error(), gitsvc.ErrPublishRefused.Error()+": ")
				return e.releaseBlocked(ctx, ef.ID, p.ReleaseBranch, "Could not publish "+p.ReleaseBranch+" to "+p.PublishRemote+": "+clip(msg, 300))
			case errors.Is(err, gitsvc.ErrPublishRejected):
				// The remote moved on. Take its commits in; the next pass publishes the merge.
				ok, moved, serr := e.syncRelease(ctx, p, ef.ID, true)
				if serr != nil || !ok {
					return false, serr
				}
				if moved {
					e.publishStall(ef.ID, true)
					return false, nil
				}
				if n := e.publishStall(ef.ID, false); n >= 3 {
					msg := strings.TrimPrefix(err.Error(), gitsvc.ErrPublishRejected.Error()+": ")
					return e.releaseBlocked(ctx, ef.ID, p.ReleaseBranch, "Could not publish "+p.ReleaseBranch+" to "+p.PublishRemote+": the remote keeps rejecting the push: "+clip(msg, 300))
				}
				return false, nil
			case errors.Is(err, gitsvc.ErrReleaseCheckedOut):
				return e.releaseBlocked(ctx, ef.ID, p.ReleaseBranch, "Could not publish "+p.ReleaseBranch+" to "+p.PublishRemote+": "+p.ReleaseBranch+releaseWhy(err))
			case err != nil:
				return e.releaseBlocked(ctx, ef.ID, p.ReleaseBranch, "Could not publish "+p.ReleaseBranch+" to "+p.PublishRemote+": "+clip(err.Error(), 300))
			}
			if err := e.noteEffort(ctx, SystemActor, eventReleasePublished, ef.ID, struct {
				Branch string `json:"branch"`
				Remote string `json:"remote"`
				Commit string `json:"commit"`
			}{p.ReleaseBranch, p.PublishRemote, tip}); err != nil {
				return false, err
			}
			e.publishStall(ef.ID, true)
			e.changed()
		}
	}
	if !e.landedDue(p) {
		return false, nil
	}
	if why, err := e.notLanded(ctx, p, ef); err != nil {
		return false, err
	} else if why != "" {
		return e.releaseBlocked(ctx, ef.ID, p.ReleaseBranch, why)
	}
	// Publish succeeded (or there is no publish remote): finish the effort and
	// run the full cleanup pass in this same finalization step. Marking the
	// effort complete first lets cleanEffort's obsolete gate pass.
	if _, err := s.GetEffort(ctx, ef.ID); err == nil {
		done := model.EffortComplete
		if _, err := s.UpdateEffort(ctx, SystemActor, ef.ID, store.EffortPatch{Status: &done}); err != nil {
			return false, err
		}
		_ = e.runs.finish(ctx, p.Slug, ef)
	}
	if err := e.cleanEffort(ctx, ef.ID); err != nil {
		return false, err
	}
	return true, nil
}

// retiredDetail is the receipt of one retirement attempt.
type retiredDetail struct {
	Local   []string          `json:"local,omitempty"`
	Remote  []string          `json:"remote,omitempty"`
	Skipped map[string]string `json:"skipped,omitempty"`
}

// effortBranchNames are the branches an effort leaves behind: its integration branch and its task branches.
// Both the new (af/..., af-task/...) and the legacy (agentflow..., agentflow-task/...)
// prefixes are recognised so efforts created before this FRD still clean up.
func (e *Engine) effortBranchNames(ctx context.Context, p store.Project, ef model.Effort) ([]string, error) {
	var names []string
	add := func(b string) {
		if b == "" || b == p.ReleaseBranch {
			return
		}
		for _, n := range names {
			if n == b {
				return
			}
		}
		names = append(names, b)
	}
	if ef.IntegrationBranch != "" {
		add(ef.IntegrationBranch)
	}
	// Discover integration branches under both the new and the legacy prefix even
	// when the stored value is missing.
	for _, b := range []string{"af/" + effortName(ef.ID), "agentflow/" + effortName(ef.ID)} {
		if tip, err := e.deps.Git.HeadOfBranch(ctx, p.RepoPath, b); err == nil && strings.TrimSpace(tip) != "" {
			add(b)
		}
	}
	for _, prefix := range []string{"agentflow-task/", "af-task/"} {
		tasks, err := e.deps.Git.BranchesWithPrefix(ctx, p.RepoPath, prefix+effortName(ef.ID)+"/")
		if err != nil {
			return nil, err
		}
		for _, t := range tasks {
			add(t)
		}
	}
	return names, nil
}

// retireEffortBranches deletes what the release branch already contains and records what it did and what it left.
func (e *Engine) retireEffortBranches(ctx context.Context, p store.Project, ef model.Effort) error {
	names, err := e.effortBranchNames(ctx, p, ef)
	if err != nil {
		return err
	}
	res, err := e.deps.Git.RetireMerged(ctx, p.RepoPath, p.ReleaseBranch, p.PublishRemote, names)
	if err != nil {
		return err
	}
	if len(res.Local)+len(res.Remote) == 0 && len(res.Skipped) == 0 {
		// Nothing was there to retire. Record it once so the sweep does not look again.
		if prev, err := e.deps.Store.LatestEffortEvent(ctx, ef.ID, eventBranchesRetired); err != nil || prev.ID != 0 {
			return err
		}
	}
	e.changed()
	return e.noteEffort(ctx, SystemActor, eventBranchesRetired, ef.ID, retiredDetail{Local: res.Local, Remote: res.Remote, Skipped: res.Skipped})
}

// retrySweep revisits completed efforts whose remote branches were held back (the release was not published yet, or the
// remote was unreachable) and retires them now. It runs on the engine tick, a few efforts at a time.
func (e *Engine) retrySweep(ctx context.Context) {
	if e.deps.Git == nil || !e.netDue("retire-sweep", sweepEvery) {
		return
	}
	s := e.deps.Store
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return
	}
	done := 0
	for _, p := range projects {
		if p.ReleaseBranch == "" || p.KeepMergedBranches {
			continue
		}
		efforts, err := s.ListEfforts(ctx, p.Slug)
		if err != nil {
			continue
		}
		for _, ef := range efforts {
			if done >= sweepBatch {
				return
			}
			if ef.Status != model.EffortComplete {
				continue
			}
			if m, err := s.LatestReleaseEvent(ctx, ef.ID, eventReleaseMerged); err != nil || m.ID == 0 {
				continue
			}
			if p.PublishRemote != "" {
				if pub, err := s.LatestReleaseEvent(ctx, ef.ID, eventReleasePublished); err != nil || pub.ID == 0 {
					continue
				}
			}
			prev, err := s.LatestEffortEvent(ctx, ef.ID, eventBranchesRetired)
			if err != nil {
				continue
			}
			if prev.ID != 0 && !heldBack(prev.DetailJSON) {
				continue
			}
			done++
			_ = e.retireEffortBranches(ctx, p, ef)
		}
	}
}

// heldBack reports whether a retirement receipt left a remote branch for later.
func heldBack(detail string) bool {
	var d retiredDetail
	if json.Unmarshal([]byte(detail), &d) != nil {
		return false
	}
	for k := range d.Skipped {
		if strings.HasPrefix(k, "remote:") {
			return true
		}
	}
	return false
}

// AdoptBranch makes an existing feature branch the effort's integration branch, so agentflow resumes work on it instead of
// starting a fresh one. Everything on the branch counts as the effort's work: the effort's base is where the branch left the
// release branch, so reviews and the release see the whole branch, not just what is added from here. When the release
// branch has merged it, the branch is retired like any other; abandoning the effort gives it back untouched.
func (e *Engine) AdoptBranch(ctx context.Context, actor string, effort int64, branch, remote string) (model.Effort, error) {
	s, g := e.deps.Store, e.deps.Git
	if g == nil {
		return model.Effort{}, errors.New("engine: no git service")
	}
	ef, err := s.GetEffort(ctx, effort)
	if err != nil {
		return model.Effort{}, err
	}
	if !model.IsActiveEffortStatus(ef.Status) || ef.IntegrationBranch != "" {
		return model.Effort{}, store.Invalid("branch", "an effort can adopt a branch only before it has started its own")
	}
	p, err := s.GetProject(ctx, ef.Project)
	if err != nil {
		return model.Effort{}, err
	}
	if p.ReleaseBranch == "" {
		return model.Effort{}, store.Invalid("branch", "set the project's release_branch first: an adopted branch needs somewhere to merge")
	}
	if branch == p.ReleaseBranch || branch == p.BaseBranch {
		return model.Effort{}, store.Invalid("branch", "cannot adopt the project's release or base branch")
	}
	others, err := s.ListEfforts(ctx, p.Slug)
	if err != nil {
		return model.Effort{}, err
	}
	for _, o := range others {
		if o.ID != ef.ID && o.IntegrationBranch == branch && model.IsActiveEffortStatus(o.Status) {
			return model.Effort{}, store.Invalid("branch", "effort "+strconv.FormatInt(o.ID, 10)+" is already working on that branch")
		}
	}
	if remote == "" {
		remote = p.PublishRemote
	}
	tip, err := g.AdoptBranch(ctx, p.RepoPath, branch, remote)
	if err != nil {
		return model.Effort{}, store.Invalid("branch", err.Error())
	}
	base := tip
	if rel, err := g.HeadOfBranch(ctx, p.RepoPath, p.ReleaseBranch); err == nil {
		if mb, err := g.MergeBase(ctx, p.RepoPath, tip, rel); err == nil && mb != "" {
			base = mb
		}
	}
	if _, err := s.UpdateEffort(ctx, actor, effort, store.EffortPatch{IntegrationBranch: &branch, BaseCommit: &base}); err != nil {
		_ = g.ReleaseAdoption(ctx, p.RepoPath, branch)
		return model.Effort{}, err
	}
	if err := e.noteEffort(ctx, actor, "effort.adopt_branch", effort, map[string]string{"branch": branch, "base": base, "tip": tip}); err != nil {
		return model.Effort{}, err
	}
	e.changed()
	return s.GetEffort(ctx, effort)
}
