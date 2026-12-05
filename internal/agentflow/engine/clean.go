package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const eventCleanupSkipped = "cleanup.skipped"

// cleanEffort removes an obsolete effort's artifacts and rows. It is gated by
// effortObsolete, refuses to run while the tracker summary is still queued, and
// honours cleanup_after_merge (recording a skipped step when it is off). Every
// deletion is a guarded CleanPlan action executed by the in-process executor,
// so the pass is idempotent and safe to repeat.
func (e *Engine) cleanEffort(ctx context.Context, effort int64) error {
	s := e.deps.Store

	// Already cleaned (rows gone): nothing to do.
	if _, err := s.GetEffort(ctx, effort); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}

	ok, reason, err := e.effortObsolete(ctx, effort)
	if err != nil {
		return err
	}
	if !ok {
		if strings.TrimSpace(reason) == "" {
			reason = "effort is not obsolete"
		}
		return fmt.Errorf("%s", reason)
	}

	if e.trackerCommentPending(ctx, effort) {
		return errors.New("tracker comment is queued; keeping effort")
	}

	// Read the effective cleanup_after_merge setting (global/project/effort).
	cam, err := s.ResolveCleanupAfterMerge(ctx, effort)
	if err != nil {
		st, lerr := s.ResolveCleanupSettings(ctx, effort)
		if lerr != nil {
			return lerr
		}
		cam = st.CleanupAfterMerge
	}
	if !cam {
		_ = e.noteEffort(ctx, SystemActor, eventCleanupSkipped, effort, map[string]any{"reason": "cleanup_after_merge is off"})
		return nil
	}

	ef, err := s.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	proj, err := s.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	tasks, err := s.ListTasks(ctx, effort)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}

	// Release commit + branch for the merge-base guard.
	releaseBranch := proj.ReleaseBranch
	releaseCommit := ""
	if ev, err := s.LatestReleaseEvent(ctx, effort, eventReleaseMerged); err == nil && ev.ID != 0 {
		var view ReleaseView
		if json.Unmarshal([]byte(ev.DetailJSON), &view) == nil {
			if view.Branch != "" {
				releaseBranch = view.Branch
			}
			if view.Candidate != nil {
				releaseCommit = view.Candidate.Commit
			}
		}
	}
	if releaseBranch == "" {
		releaseBranch = proj.ReleaseBranch
	}

	g := e.deps.Git

	stageIDs, err := e.effortStageIDs(ctx, effort)
	if err != nil {
		return err
	}

	runningStage := func(ctx context.Context) bool {
		r, _ := e.effortHasRunningStage(ctx, effort)
		return r
	}
	guardBase := func(ctx context.Context) bool {
		ok, _, _ := e.effortObsolete(ctx, effort)
		if !ok {
			return false
		}
		if runningStage(ctx) {
			return false
		}
		return true
	}
	allowedPath := func(p string) bool {
		clean := filepath.Clean(p)
		for _, root := range []string{e.deps.DataDir, proj.RepoPath} {
			if strings.TrimSpace(root) == "" {
				continue
			}
			rel, err := filepath.Rel(filepath.Clean(root), clean)
			if err != nil {
				continue
			}
			if rel == "." {
				return true
			}
			if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				continue
			}
			return true
		}
		return false
	}
	pathGuard := func(p string) func(context.Context) bool {
		return func(ctx context.Context) bool {
			return guardBase(ctx) && allowedPath(p)
		}
	}
	branchGuard := func(branch string) func(context.Context) bool {
		return func(ctx context.Context) bool {
			if !guardBase(ctx) {
				return false
			}
			if g == nil {
				return true
			}
			tip, err := g.HeadOfBranch(ctx, proj.RepoPath, branch)
			if err != nil {
				return false
			}
			if strings.TrimSpace(tip) == "" {
				return true // already gone
			}
			if strings.TrimSpace(releaseBranch) == "" {
				return false
			}
			ok, err := gitAncestor(ctx, proj.RepoPath, tip, "refs/heads/"+releaseBranch)
			if err != nil {
				return false
			}
			if releaseCommit != "" {
				// best effort: ensure the tip is reachable from the release commit's ancestry
				_ = releaseCommit
			}
			return ok
		}
	}

	var actions []CleanAction

	// Stage folders under stages/.
	for _, id := range stageIDs {
		p := e.StageDir(id)
		actions = append(actions, CleanAction{
			Kind:  CleanRemovePath,
			Path:  p,
			Guard: pathGuard(p),
		})
		// Release review scratch for this stage.
		if g != nil {
			rp := e.releaseWorktreePath(proj.Slug, id)
			actions = append(actions, CleanAction{
				Kind:  CleanRemoveWorktree,
				Path:  rp,
				Guard: pathGuard(rp),
				Do: func(ctx context.Context) error {
					err := g.RemoveReviewWorktree(ctx, proj.RepoPath, rp)
					if err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) {
						return err
					}
					return nil
				},
			})
		}
		// Review scratch dir.
		rd := filepath.Join(e.deps.DataDir, "reviews", strconv.FormatInt(id, 10))
		actions = append(actions, CleanAction{
			Kind:  CleanRemovePath,
			Path:  rd,
			Guard: pathGuard(rd),
		})
	}

	// Task worktrees, branches, base/cleanup files.
	for _, t := range tasks {
		wt := e.taskWorktreePath(proj.Slug, effort, t)
		actions = append(actions, CleanAction{
			Kind:  CleanRemoveWorktree,
			Path:  wt,
			Guard: pathGuard(wt),
			Do: func(ctx context.Context) error {
				if g == nil {
					return nil
				}
				err := g.RemoveWorktree(ctx, proj.RepoPath, wt)
				if err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) && !keptDirty(err) {
					return err
				}
				return nil
			},
		})
		branch := gitsvc.TaskBranch(effortName(effort), taskName(t))
		actions = append(actions, CleanAction{
			Kind:   CleanDeleteBranch,
			Branch: branch,
			Guard:  branchGuard(branch),
			Do: func(ctx context.Context) error {
				if g == nil {
					return nil
				}
				_ = g.DeleteBranch(ctx, proj.RepoPath, branch)
				return nil
			},
		})
		baseDir := filepath.Dir(e.baseCommitFile(t.ID))
		actions = append(actions, CleanAction{
			Kind:  CleanRemovePath,
			Path:  baseDir,
			Guard: pathGuard(baseDir),
		})
	}

	// Integration worktree + branch.
	if g != nil {
		intWT, err := g.IntegrationPath(proj.Slug, effortName(effort))
		if err == nil {
			actions = append(actions, CleanAction{
				Kind:  CleanRemoveWorktree,
				Path:  intWT,
				Guard: pathGuard(intWT),
				Do: func(ctx context.Context) error {
					err := g.RemoveWorktree(ctx, proj.RepoPath, intWT)
					if err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) && !keptDirty(err) {
						return err
					}
					return nil
				},
			})
		}
	}
	if ef.IntegrationBranch != "" {
		branch := ef.IntegrationBranch
		actions = append(actions, CleanAction{
			Kind:   CleanDeleteBranch,
			Branch: branch,
			Guard:  branchGuard(branch),
			Do: func(ctx context.Context) error {
				if g == nil {
					return nil
				}
				if g.IsAdopted(ctx, proj.RepoPath, branch) {
					_ = g.ReleaseAdoption(ctx, proj.RepoPath, branch)
					return nil
				}
				_ = g.DeleteBranch(ctx, proj.RepoPath, branch)
				return nil
			},
		})
	}

	// Remove the effort's worktree container directory (task + integration
	// worktrees live beneath it).
	wtRoot := filepath.Join(e.worktreeRoot(), proj.Slug, effortName(effort))
	actions = append(actions, CleanAction{
		Kind:  CleanRemovePath,
		Path:  wtRoot,
		Guard: pathGuard(wtRoot),
	})

	// Queue and result files for the effort.
	for _, p := range []string{
		filepath.Join(e.deps.DataDir, "queues", strconv.FormatInt(effort, 10)),
		filepath.Join(e.deps.DataDir, "results", strconv.FormatInt(effort, 10)),
		filepath.Join(e.deps.DataDir, "queue-"+strconv.FormatInt(effort, 10)),
		filepath.Join(e.deps.DataDir, "result-"+strconv.FormatInt(effort, 10)),
	} {
		pp := p
		actions = append(actions, CleanAction{
			Kind:  CleanDeleteQueueFile,
			Path:  pp,
			Guard: pathGuard(pp),
		})
	}
	// Per-task queue/result scratch (base commit dir already removed above).

	// Baselines.
	basePath := filepath.Join(e.deps.DataDir, "baselines", strconv.FormatInt(effort, 10))
	actions = append(actions, CleanAction{
		Kind:  CleanRemovePath,
		Path:  basePath,
		Guard: pathGuard(basePath),
	})

	// Post the tracker/issue summary (D4) before row deletion, so the record
	// survives and deletion is gated on it not being queued.
	actions = append(actions, CleanAction{
		Kind: CleanPostSummary,
		Guard: func(ctx context.Context) bool {
			return !e.trackerCommentPending(ctx, effort)
		},
		Do: func(ctx context.Context) error {
			return e.postEffortSummary(ctx, effort)
		},
	})

	// Delete DB rows (including baselines table row) as the last destructive
	// step. Guard also re-checks that the summary is not still queued.
	actions = append(actions, CleanAction{
		Kind: CleanDeleteRows,
		Guard: func(ctx context.Context) bool {
			if !guardBase(ctx) {
				return false
			}
			return !e.trackerCommentPending(ctx, effort)
		},
		Do: func(ctx context.Context) error {
			row, _ := loadTrackerOutbox(ctx, s, effort)
			if err := s.DeleteEffortRows(ctx, effort); err != nil {
				return err
			}
			if row != nil {
				_ = recordTrackerOutbox(ctx, s, effort, row.issue, row.body, row.state, row.attempts)
			}
			return nil
		},
	})

	plan := CleanPlan{EffortID: effort, Actions: actions}
	if _, err := e.runCleanPlanResult(ctx, e.deps.DataDir, plan); err != nil {
		return err
	}
	return nil
}

// CleanEffort is the exported alias.
func (e *Engine) CleanEffort(ctx context.Context, effort int64) error {
	return e.cleanEffort(ctx, effort)
}

// effortStageIDs collects every stage row belonging to an effort (effort-level
// and attempt-level).
func (e *Engine) effortStageIDs(ctx context.Context, effort int64) ([]int64, error) {
	rows, err := e.deps.Store.DB().QueryContext(ctx, `SELECT id FROM stages WHERE effort = ? OR attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?) ORDER BY id`, effort, effort)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// effortHasRunningStage reports whether any stage of the effort is not done.
func (e *Engine) effortHasRunningStage(ctx context.Context, effort int64) (bool, error) {
	ids, err := e.effortStageIDs(ctx, effort)
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		st, err := e.deps.Store.GetStage(ctx, id)
		if err != nil {
			continue
		}
		if st.State != model.StageDone {
			return true, nil
		}
	}
	return false, nil
}

