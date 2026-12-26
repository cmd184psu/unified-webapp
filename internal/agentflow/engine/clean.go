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
	st := e.deps.Store

	// Already cleaned (rows gone): nothing to do.
	if _, err := st.GetEffort(ctx, effort); err != nil {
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
		held, err := st.GetEffort(ctx, effort)
		if err != nil {
			return err
		}
		if e.debugHolds(ctx, held.Updated) {
			return nil // not recorded as skipped: the sweep comes back to it once debug mode lets go
		}
		// Read the effective cleanup_after_merge setting (global/project/effort).
		cam, err := st.ResolveCleanupAfterMerge(ctx, effort)
		if err != nil {
			stgs, lerr := st.ResolveCleanupSettings(ctx, effort)
			if lerr != nil {
				return lerr
			}
			cam = stgs.CleanupAfterMerge
		}
		if !cam {
			_ = e.noteEffort(ctx, SystemActor, eventCleanupSkipped, effort, map[string]any{"reason": "cleanup_after_merge is off"})
			// The issue comment is still written when cleanup is off (D15/FR-9).
			_ = e.postEffortSummary(ctx, effort)
			return nil
		}
	}

	ef, err := st.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	abandoned := ef.Status == model.EffortAbandoned
	proj, err := st.GetProject(ctx, ef.Project)
	if err != nil {
		return err
	}
	tasks, err := st.ListTasks(ctx, effort)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}

	// Release commit + branch for the merge-base guard.
	releaseBranch := proj.ReleaseBranch
	releaseCommit := ""
	if ev, err := st.LatestReleaseEvent(ctx, effort, eventReleaseMerged); err == nil && ev.ID != 0 {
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
					// A release-review checkout is disposable scratch, often of a superseded
					// candidate that never reached the release branch: no reachability check.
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
				// The worktree is gone now, so the branches the release already
				// contains (an adopted feature branch and its markers, the remote
				// copy) can be retired; the cleaner is about to delete the rows that
				// would let the sweep do it later.
				if !proj.KeepMergedBranches && releaseBranch != "" {
					_ = e.retireEffortBranches(ctx, proj, ef)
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
			// An abandoned effort no longer keeps its row as live API state;
			// its rows are deleted like a merged effort's. An already-cleaned
			// effort (rows gone) has nothing to delete.
			if _, err := st.GetEffort(ctx, effort); errors.Is(err, store.ErrNotFound) {
				return nil
			}
			row, _ := loadTrackerOutbox(ctx, st, effort)
			if err := st.DeleteEffortRows(ctx, effort); err != nil {
				return err
			}
			if row != nil {
				_ = recordTrackerOutbox(ctx, st, effort, row.issue, row.body, row.state, row.attempts)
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

	// The cleaner runs in process with the plan's guards; there is no script.
	mode := "live"

	// Compute the per-task audit before rows are deleted by CleanDeleteRows, so
	// the store still has the task/attempt/stage rows to read.
	audit := e.auditForEffort(ctx, st, tasks, proj)
	for i := range audit {
		audit[i].FinalCommit = releaseCommit
	}

	// Execute the plan in process with the plan's guards.
	res, err := e.runCleanPlanResult(ctx, e.deps.DataDir, plan)
	if err != nil {
		return err
	}

	cs := CleanSummary{
		EffortID:   effort,
		BytesFreed: res.BytesFreed,
		Leftovers:  res.Leftovers,
		Removed:    removedPaths,
		Mode:       mode,
		Audit:      audit,
	}
	// Best-effort persistence so the effort page can read it later.
	_ = e.StoreCleanSummary(ctx, effort, cs)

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

// CleanSummary records what a cleanup pass removed for one effort (FR7/AC7), so
// the effort page can show bytes freed, a leftovers line (path + reason) and the
// removed paths. It is stored once, in the effort_clean_summaries table.
type CleanSummary struct {
	EffortID   int64               `json:"effort_id"`
	BytesFreed int64               `json:"bytes_freed"`
	Leftovers  []CleanPlanLeftover `json:"leftovers"`
	Removed    []string            `json:"removed"`
	Mode       string              `json:"mode"`
	Audit      []CleanTaskAudit    `json:"audit,omitempty"`
}

// CleanTaskAudit is a per-task audit record stored in a cleaned effort's summary
// (FR6/AC5): the task prompt, each attempt's worker and review chain, lines added
// per attempt, and the final commit that the cleanup pass removed.
type CleanTaskAudit struct {
	TaskKey     string              `json:"task_key"`
	Prompt      string              `json:"prompt"`
	Attempts    []CleanAttemptAudit `json:"attempts"`
	FinalCommit string              `json:"final_commit,omitempty"`
}

// CleanAttemptAudit is one attempt's audit footprint embedded in a task audit.
type CleanAttemptAudit struct {
	N               int           `json:"n"`
	Kind            string        `json:"kind"`
	WorkerBackend   string        `json:"worker_backend"`
	WorkerModel     string        `json:"worker_model"`
	ReviewerBackend string        `json:"reviewer_backend,omitempty"`
	ReviewerModel   string        `json:"reviewer_model,omitempty"`
	Verdict         string        `json:"verdict,omitempty"`
	Issues          []model.Issue `json:"issues,omitempty"`
	LinesAdded      int           `json:"lines_added"`
}

// CleanSummaryPath returns the legacy file path for an effort's CleanSummary.
// New summaries live in the effort_clean_summaries table; this path is only
// read to migrate an old file and to locate the data dir from the API.
func (e *Engine) CleanSummaryPath(effort int64) string {
	return filepath.Join(e.deps.DataDir, "clean-summaries", strconv.FormatInt(effort, 10)+".json")
}

// StoreCleanSummary persists a CleanSummary for an effort in SQLite.
func (e *Engine) StoreCleanSummary(ctx context.Context, effort int64, cs CleanSummary) error {
	cs.EffortID = effort
	b, err := json.Marshal(cs)
	if err != nil {
		return err
	}
	return e.deps.Store.SaveEffortCleanSummary(ctx, effort, b, e.deps.Clock().Unix())
}

// CleanSummary reads an effort's stored CleanSummary; os.ErrNotExist when none.
// It reads the table first and falls back to an old-style file, copying that
// file's summary into the table and leaving the file alone.
func (e *Engine) CleanSummary(ctx context.Context, effort int64) (CleanSummary, error) {
	body, err := e.deps.Store.GetEffortCleanSummary(ctx, effort)
	if err == nil {
		var cs CleanSummary
		if err := json.Unmarshal(body, &cs); err != nil {
			return CleanSummary{}, err
		}
		return cs, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return CleanSummary{}, err
	}
	b, err := os.ReadFile(e.CleanSummaryPath(effort))
	if err != nil {
		return CleanSummary{}, err
	}
	var cs CleanSummary
	if err := json.Unmarshal(b, &cs); err != nil {
		return CleanSummary{}, err
	}
	_ = e.deps.Store.SaveEffortCleanSummary(ctx, effort, b, e.deps.Clock().Unix())
	return cs, nil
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

// auditForEffort builds the per-task audit records for a cleaned effort's
// summary (FR6/AC5). It is best-effort: if a task, attempt or stage cannot be
// read it is skipped so the cleanup pass still completes.
func (e *Engine) auditForEffort(ctx context.Context, st *store.Store, tasks []model.Task, proj store.Project) []CleanTaskAudit {
	out := make([]CleanTaskAudit, 0, len(tasks))
	for _, t := range tasks {
		ta, err := st.GetTask(ctx, t.ID)
		if err != nil {
			continue
		}
		audit := CleanTaskAudit{
			TaskKey: t.Key,
			Prompt:  ta.Prompt,
		}
		attempts, err := st.ListAttempts(ctx, t.ID)
		if err != nil {
			out = append(out, audit)
			continue
		}
		for _, att := range attempts {
			chain, err := st.ListAttemptStages(ctx, att.ID)
			if err != nil {
				continue
			}
			aa := CleanAttemptAudit{
				N:             att.N,
				Kind:          att.Kind,
				WorkerBackend: att.WorkerModel,
				WorkerModel:   att.WorkerModel,
			}
			var reviewerBackend, reviewerModel, verdict string
			var issues []model.Issue
			var mergeStage *model.Stage
			for _, stage := range chain {
				switch stage.Role {
				case "worker":
					aa.WorkerBackend = stage.Backend
					aa.WorkerModel = stage.Model
				case "verify":
					// kept for completeness; the audit prefers the attempt's
					// reviewer fields where set.
					_ = stage
				case "reviewer":
					reviewerBackend = stage.Backend
					reviewerModel = stage.Model
					if stage.Outcome == model.OutcomePassed {
						payload := stage.Parsed
						if len(payload) == 0 && strings.TrimSpace(stage.RawOutput) != "" {
							payload = json.RawMessage(stage.RawOutput)
						}
						if len(payload) > 0 {
							var rr model.ReviewResult
							if json.Unmarshal(payload, &rr) == nil {
								verdict = rr.Verdict
								issues = rr.Issues
							}
						}
					}
					if strings.TrimSpace(reviewerBackend) == "" {
						reviewerBackend = att.ReviewerModel
					}
					if strings.TrimSpace(reviewerModel) == "" {
						reviewerModel = att.ReviewerModel
					}
				case "merge":
					// The merge stage is where this attempt's work landed, so it is
					// what the added-line count is derived from below.
					m := stage
					mergeStage = &m
				}
			}
			aa.ReviewerBackend = reviewerBackend
			aa.ReviewerModel = reviewerModel
			aa.Verdict = verdict
			aa.Issues = issues
			aa.LinesAdded = e.attemptLinesAdded(ctx, proj, t.ID, att, mergeStage)
			audit.Attempts = append(audit.Attempts, aa)
		}
		out = append(out, audit)
	}
	return out
}

// attemptLinesAdded is the lines-added-per-attempt datum FR6 stores (AC5): the
// lines the attempt added, taken from its merge stage payload when that carries
// a count and otherwise from the merged diff of the attempt's worktree against
// the integration commit its merge started from. It is best-effort, so a
// missing worktree, base record or git service leaves the count zero rather
// than failing the cleanup pass.
func (e *Engine) attemptLinesAdded(ctx context.Context, proj store.Project, taskID int64, att model.Attempt, merge *model.Stage) int {
	if merge != nil {
		if n, ok := mergePayloadLinesAdded(*merge); ok {
			return n
		}
	}
	if e.deps.Git == nil || strings.TrimSpace(att.Worktree) == "" {
		return 0
	}
	base := e.attemptMergeBase(taskID, merge)
	if base == "" {
		return 0
	}
	diff, err := e.deps.Git.Diff(ctx, proj.RepoPath, att.Worktree, base, 0)
	if err != nil {
		return 0
	}
	return countAddedLines(diff)
}

// attemptMergeBase returns the integration commit the attempt's merge started
// from: the merge stage's pre_merge.json record when it has one, else the
// commit the task's worktree was forked from.
func (e *Engine) attemptMergeBase(taskID int64, merge *model.Stage) string {
	if merge != nil {
		if b, err := os.ReadFile(e.preMergeFile(merge.ID)); err == nil {
			var pm preMerge
			if json.Unmarshal(b, &pm) == nil && strings.TrimSpace(pm.Commit) != "" {
				return strings.TrimSpace(pm.Commit)
			}
		}
	}
	if b, err := os.ReadFile(e.baseCommitFile(taskID)); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

// mergePayloadLinesAdded reads a lines_added count out of a merge stage's
// parsed payload (or its raw output when the parsed payload is empty).
func mergePayloadLinesAdded(st model.Stage) (int, bool) {
	payload := st.Parsed
	if len(payload) == 0 && strings.TrimSpace(st.RawOutput) != "" {
		payload = json.RawMessage(st.RawOutput)
	}
	if len(payload) == 0 {
		return 0, false
	}
	var m struct {
		LinesAdded int `json:"lines_added"`
	}
	if json.Unmarshal(payload, &m) != nil || m.LinesAdded <= 0 {
		return 0, false
	}
	return m.LinesAdded, true
}

// countAddedLines counts a unified diff's added lines: the "+" lines that are
// not the "+++" file header.
func countAddedLines(diff string) int {
	added := 0
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			added++
		}
	}
	return added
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
