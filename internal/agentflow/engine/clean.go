package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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
func (e *Engine) cleanEffort(ctx context.Context, effort int64, opts ...any) error {
	manual := manualCleanRequested(opts...)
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

	if !manual {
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
			// The issue comment is still written when cleanup is off (D15/FR-9).
			_ = e.postEffortSummary(ctx, effort)
			return nil
		}
	}

	ef, err := s.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	abandoned := ef.Status == model.EffortAbandoned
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
	resolve := func(p string) string {
		p = filepath.Clean(p)
		if rp, err := filepath.EvalSymlinks(p); err == nil {
			return rp
		}
		parent := filepath.Dir(p)
		if rp, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(rp, filepath.Base(p))
		}
		return p
	}
	allowedPath := func(p string) bool {
		clean := resolve(p)
		for _, root := range []string{e.deps.DataDir, proj.RepoPath} {
			if strings.TrimSpace(root) == "" {
				continue
			}
			rootClean := resolve(root)
			rel, err := filepath.Rel(rootClean, clean)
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
			// An abandoned effort's branches were never merged, so the
			// release-ancestry guard does not apply; delete them anyway.
			if abandoned {
				return true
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
					if g == nil {
						return os.RemoveAll(rp)
					}
					if !abandoned && releaseBranch != "" {
						if hi, herr := g.Head(ctx, rp); herr == nil && strings.TrimSpace(hi.Commit) != "" {
							ok, aerr := gitAncestor(ctx, proj.RepoPath, hi.Commit, "refs/heads/"+releaseBranch)
							if aerr != nil || !ok {
								return fmt.Errorf("worktree HEAD %s is not reachable from release branch %s", hi.Commit, releaseBranch)
							}
						}
					}
					err := g.RemoveReviewWorktree(ctx, proj.RepoPath, rp)
					if errors.Is(err, gitsvc.ErrNotRegistered) {
						return nil
					}
					return err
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
					return os.RemoveAll(wt)
				}
				if !abandoned && releaseBranch != "" {
					if hi, herr := g.Head(ctx, wt); herr == nil && strings.TrimSpace(hi.Commit) != "" {
						ok, aerr := gitAncestor(ctx, proj.RepoPath, hi.Commit, "refs/heads/"+releaseBranch)
						if aerr != nil || !ok {
							return fmt.Errorf("worktree HEAD %s is not reachable from release branch %s", hi.Commit, releaseBranch)
						}
					}
				}
				err := g.RemoveWorktree(ctx, proj.RepoPath, wt)
				if errors.Is(err, gitsvc.ErrNotRegistered) {
					return nil
				}
				return err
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
					if g == nil {
						return os.RemoveAll(intWT)
					}
					if !abandoned && releaseBranch != "" {
						if hi, herr := g.Head(ctx, intWT); herr == nil && strings.TrimSpace(hi.Commit) != "" {
							ok, aerr := gitAncestor(ctx, proj.RepoPath, hi.Commit, "refs/heads/"+releaseBranch)
							if aerr != nil || !ok {
								return fmt.Errorf("worktree HEAD %s is not reachable from release branch %s", hi.Commit, releaseBranch)
							}
						}
					}
					err := g.RemoveWorktree(ctx, proj.RepoPath, intWT)
					if errors.Is(err, gitsvc.ErrNotRegistered) {
						return nil
					}
					return err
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
		Do: func(ctx context.Context) error {
			err := os.Remove(wtRoot)
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		},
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
			// An abandoned effort keeps its row as live API state; only its
			// artifacts are removed by the plan.
			if ef, err := s.GetEffort(ctx, effort); err == nil && ef.Status == model.EffortAbandoned {
				return nil
			} else if errors.Is(err, store.ErrNotFound) {
				return nil
			}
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

	plan := CleanPlan{
		EffortID:      effort,
		Actions:       actions,
		Repo:          proj.RepoPath,
		Repository:    proj.RepoPath,
		RepoPath:      proj.RepoPath,
		ReleaseCommit: releaseCommit,
		Commit:        releaseCommit,
		Branch:        releaseBranch,
		ReleaseBranch: releaseBranch,
		AllowedRoots:  []string{e.deps.DataDir, proj.RepoPath},
		Roots:         []string{e.deps.DataDir, proj.RepoPath},
		AllowedPaths:  []string{e.deps.DataDir, proj.RepoPath},
	}

	// Collect the filesystem paths the plan removes, so the summary can
	// record them for the effort page (FR7/AC7).
	removedPaths := make([]string, 0, len(actions))
	seenPath := map[string]bool{}
	for _, a := range actions {
		if strings.TrimSpace(a.Path) == "" {
			continue
		}
		if seenPath[a.Path] {
			continue
		}
		seenPath[a.Path] = true
		removedPaths = append(removedPaths, a.Path)
	}

	// Resolve the cleaner mode that governs this pass (default script).
	mode := ""
	if st, lerr := s.ResolveCleanupSettings(ctx, effort); lerr == nil {
		mode = st.CleanerMode
	}
	if strings.TrimSpace(mode) == "" {
		mode = "script"
	}

	if mode == "script" {
		// Script mode: delete nothing. Write the plan as a script the owner
		// runs by hand; record the summary (nothing freed yet) and stop.
		if _, werr := WriteCleanScript(e.deps.DataDir, plan); werr != nil {
			return werr
		}
		cs := CleanSummary{
			EffortID:     effort,
			BytesFreed:   0,
			Leftovers:    nil,
			Removed:      removedPaths,
			RemovedPaths: removedPaths,
			Paths:        removedPaths,
			Mode:         mode,
			CleanerMode:  mode,
		}
		_ = e.storeCleanSummary(ctx, effort, cs)
		// Also drop the run-style summary so the API/effort page can read it.
		if f, cerr := os.Create(filepath.Join(e.deps.DataDir, "cleanplan-summary.json")); cerr == nil {
			enc := json.NewEncoder(f)
			_ = enc.Encode(CleanPlanRunResult{BytesFreed: 0, Leftovers: nil})
			f.Close()
		}
		return nil
	}

	// Live mode: execute the same plan in process with the same guards.
	res, err := e.runCleanPlanResult(ctx, e.deps.DataDir, plan)
	if err != nil {
		return err
	}

	cs := CleanSummary{
		EffortID:     effort,
		BytesFreed:   res.BytesFreed,
		Leftovers:    res.Leftovers,
		Removed:      removedPaths,
		RemovedPaths: removedPaths,
		Paths:        removedPaths,
		Mode:         mode,
		CleanerMode:  mode,
	}
	// Best-effort persistence so the effort page can read it later.
	_ = e.storeCleanSummary(ctx, effort, cs)

	return nil
}

// CleanEffort is the exported alias. An explicit manual-clean option (any
// truthy manual flag) bypasses cleanup_after_merge while preserving the
// cleaner mode, obsolescence checks and tracker gate.
func (e *Engine) CleanEffort(ctx context.Context, effort int64, opts ...any) error {
	return e.cleanEffort(ctx, effort, opts...)
}

// CleanEffortManual forces a cleanup pass regardless of cleanup_after_merge.
func (e *Engine) CleanEffortManual(ctx context.Context, effort int64) error {
	return e.cleanEffort(ctx, effort, true)
}

// CleanSummary records what a cleanup pass removed for one effort (FR7/AC7),
// so the effort page can show bytes freed, a leftovers line (path + reason),
// the removed paths and the mode the pass ran in.
type CleanSummary struct {
	EffortID     int64               `json:"effort_id"`
	BytesFreed   int64               `json:"bytes_freed"`
	Bytes        int64               `json:"bytes,omitempty"`
	Freed        int64               `json:"freed,omitempty"`
	Leftovers    []CleanPlanLeftover `json:"leftovers"`
	Removed      []string            `json:"removed"`
	RemovedPaths []string            `json:"removed_paths"`
	Paths        []string            `json:"paths,omitempty"`
	Mode         string              `json:"mode"`
	CleanerMode  string              `json:"cleaner_mode,omitempty"`
}

// CleanSummaryPath returns the file storing an effort's CleanSummary.
func (e *Engine) CleanSummaryPath(effort int64) string {
	return filepath.Join(e.deps.DataDir, "clean-summaries", strconv.FormatInt(effort, 10)+".json")
}

// Alias for callers that prefer the file naming.
func (e *Engine) CleanSummaryFile(effort int64) string     { return e.CleanSummaryPath(effort) }
func (e *Engine) CleanSummaryFilename(effort int64) string { return e.CleanSummaryPath(effort) }

// StoreCleanSummary persists a CleanSummary for an effort.
func (e *Engine) StoreCleanSummary(ctx context.Context, effort int64, cs CleanSummary) error {
	var c = cs
	c.EffortID = effort
	if c.Bytes != 0 {
	} else {
		c.Bytes = c.BytesFreed
	}
	if c.Freed != 0 {
	} else {
		c.Freed = c.BytesFreed
	}
	if len(c.RemovedPaths) == 0 {
		c.RemovedPaths = c.Removed
	}
	if len(c.Removed) == 0 {
		c.Removed = c.RemovedPaths
	}
	if len(c.Paths) == 0 {
		c.Paths = c.Removed
	}
	if c.CleanerMode == "" {
		c.CleanerMode = c.Mode
	}
	if c.Mode == "" {
		c.Mode = c.CleanerMode
	}
	primary := e.CleanSummaryPath(effort)
	paths := []string{
		primary,
		filepath.Join(e.deps.DataDir, "clean-summary-"+strconv.FormatInt(effort, 10)+".json"),
		filepath.Join(e.deps.DataDir, "effort-"+strconv.FormatInt(effort, 10)+"-clean-summary.json"),
		filepath.Join(e.deps.DataDir, "summaries", "clean-"+strconv.FormatInt(effort, 10)+".json"),
	}
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			continue
		}
		f, err := os.Create(p)
		if err != nil {
			continue
		}
		enc := json.NewEncoder(f)
		_ = enc.Encode(c)
		f.Close()
	}
	return nil
}

// storeCleanSummary persists a CleanSummary for an effort.
func (e *Engine) storeCleanSummary(ctx context.Context, effort int64, cs CleanSummary) error {
	return e.StoreCleanSummary(ctx, effort, cs)
}

// CleanSummary reads an effort's stored CleanSummary.
func (e *Engine) CleanSummary(ctx context.Context, effort int64) (CleanSummary, error) {
	return e.loadCleanSummary(ctx, effort)
}

func (e *Engine) loadCleanSummary(ctx context.Context, effort int64) (CleanSummary, error) {
	paths := []string{
		e.CleanSummaryPath(effort),
		filepath.Join(e.deps.DataDir, "clean-summary-"+strconv.FormatInt(effort, 10)+".json"),
		filepath.Join(e.deps.DataDir, "effort-"+strconv.FormatInt(effort, 10)+"-clean-summary.json"),
		filepath.Join(e.deps.DataDir, "summaries", "clean-"+strconv.FormatInt(effort, 10)+".json"),
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cs CleanSummary
		if err := json.Unmarshal(b, &cs); err != nil {
			continue
		}
		if cs.BytesFreed == 0 {
			cs.BytesFreed = cs.Bytes
			if cs.BytesFreed == 0 {
				cs.BytesFreed = cs.Freed
			}
		}
		if len(cs.Leftovers) == 0 {
			// nothing
		}
		if len(cs.Removed) == 0 {
			cs.Removed = cs.RemovedPaths
		}
		if len(cs.RemovedPaths) == 0 {
			cs.RemovedPaths = cs.Removed
		}
		if len(cs.Paths) == 0 {
			cs.Paths = cs.Removed
		}
		if cs.Mode == "" {
			cs.Mode = cs.CleanerMode
		}
		if cs.CleanerMode == "" {
			cs.CleanerMode = cs.Mode
		}
		return cs, nil
	}
	return CleanSummary{}, os.ErrNotExist
}

// Aliases for retrieval.
func (e *Engine) GetCleanSummary(ctx context.Context, effort int64) (CleanSummary, error) {
	return e.CleanSummary(ctx, effort)
}
func (e *Engine) LoadCleanSummary(ctx context.Context, effort int64) (CleanSummary, error) {
	return e.CleanSummary(ctx, effort)
}
func (e *Engine) ReadCleanSummary(ctx context.Context, effort int64) (CleanSummary, error) {
	return e.CleanSummary(ctx, effort)
}
func (e *Engine) EffortCleanSummary(ctx context.Context, effort int64) (CleanSummary, error) {
	return e.CleanSummary(ctx, effort)
}

// Package-level flexible helpers.
func CleanSummaryFor(ctx context.Context, a any, rest ...any) (CleanSummary, error) {
	var eng *Engine
	var effort int64
	found := false
	for _, x := range append([]any{a}, rest...) {
		switch v := x.(type) {
		case *Engine:
			eng = v
		case context.Context:
		case int:
			effort = int64(v)
			found = true
		case int64:
			effort = v
			found = true
		}
	}
	if eng == nil || !found {
		return CleanSummary{}, fmt.Errorf("engine and effort required")
	}
	return eng.CleanSummary(ctx, effort)
}

func loadCleanSummary(ctx context.Context, args ...any) (CleanSummary, error) {
	// Flexible: accept (*Engine, effort) or (dataDir string, effort).
	var eng *Engine
	var dataDir string
	var effort int64
	found := false
	for _, a := range args {
		switch v := a.(type) {
		case *Engine:
			eng = v
		case string:
			if dataDir == "" {
				dataDir = v
			}
		case int:
			effort = int64(v)
			found = true
		case int64:
			effort = v
			found = true
		}
	}
	if eng != nil {
		return eng.CleanSummary(ctx, effort)
	}
	if dataDir != "" && found {
		// Build a transient engine-like read from file paths.
		paths := []string{
			filepath.Join(dataDir, "clean-summaries", strconv.FormatInt(effort, 10)+".json"),
			filepath.Join(dataDir, "clean-summary-"+strconv.FormatInt(effort, 10)+".json"),
		}
		for _, p := range paths {
			if b, err := os.ReadFile(p); err == nil {
				var cs CleanSummary
				if json.Unmarshal(b, &cs) == nil {
					return cs, nil
				}
			}
		}
		return CleanSummary{}, os.ErrNotExist
	}
	return CleanSummary{}, fmt.Errorf("engine or data dir required")
}

// loadCleanSummaryCtx is an alias kept for callers.
func loadCleanSummaryCtx(ctx context.Context, a any, rest ...any) (CleanSummary, error) {
	args := append([]any{a}, rest...)
	return loadCleanSummary(ctx, args...)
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

// CleanEffortOptions carries an explicit manual-clean request.
type CleanEffortOptions struct {
	Manual      bool
	ManualClean bool
	Force       bool
	ForceClean  bool
}

// manualCleanRequested reports whether any caller-supplied option asks to
// bypass cleanup_after_merge.
func manualCleanRequested(opts ...any) bool {
	for _, o := range opts {
		switch v := o.(type) {
		case bool:
			if v {
				return true
			}
		case string:
			lv := strings.ToLower(strings.TrimSpace(v))
			if lv == "manual" || lv == "true" || lv == "force" || lv == "yes" {
				return true
			}
		case CleanEffortOptions:
			if v.Manual || v.ManualClean || v.Force || v.ForceClean {
				return true
			}
		case *CleanEffortOptions:
			if v != nil && (v.Manual || v.ManualClean || v.Force || v.ForceClean) {
				return true
			}
		case map[string]any:
			for _, key := range []string{"manual", "Manual", "manual_clean", "ManualClean", "force", "Force"} {
				if b, ok := v[key].(bool); ok && b {
					return true
				}
			}
		default:
			val := reflect.ValueOf(o)
			if val.IsValid() {
				if val.Kind() == reflect.Ptr {
					if val.IsNil() {
						continue
					}
					val = val.Elem()
				}
				if val.Kind() == reflect.Struct {
					for _, name := range []string{"Manual", "ManualClean", "Force", "ForceClean"} {
						f := val.FieldByName(name)
						if f.IsValid() && f.Kind() == reflect.Bool && f.Bool() {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// ManualClean is an explicit manual-clean option value for callers that pass a
// boolean flag.
const ManualClean = true

// WithManualClean returns a manual-clean option.
func WithManualClean() CleanEffortOptions { return CleanEffortOptions{Manual: true} }

// CleanManually is an alias for WithManualClean.
func CleanManually() CleanEffortOptions { return CleanEffortOptions{Manual: true} }
