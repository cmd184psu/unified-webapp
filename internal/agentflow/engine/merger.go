package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The merger (AF-18). A task branch can stop merging cleanly into the effort's
// integration branch. The deterministic merge leaves the conflicted files in
// the task worktree with markers and the engine gives them to a merger stage:
// a strong model that keeps both sides' behaviour, instead of sending the
// conflict back to the worker or to the coordinator. Its output is checked for
// markers and for dropped incoming changes, committed, and the merge is tried
// again. Two merger attempts, then the task fails as before.

const (
	mergerRef      = "merger:"
	mergeReviewRef = "merge-review:"
)

// mergerTryLimit is how many merger models may try one conflicted merge.
const mergerTryLimit = 2

func isMerger(st model.Stage) bool { return st.Role == "merger" }

// mergerOn reports whether the project lists a merger candidate.
func (e *Engine) mergerOn(ctx context.Context, p store.Project) bool {
	v, err := e.newView(ctx)
	return err == nil && len(v.candidates("merger", p.Slug)) > 0
}

// mergerPick chooses the next merger model, skipping the ones this attempt
// already tried.
func (e *Engine) mergerPick(ctx context.Context, p store.Project, tried []string) (Pick, string, bool, error) {
	pk, _, reason, err := e.pickEffortStage(ctx, p, "merger", nil, strings.Join(tried, "\x01"))
	if err != nil || reason != "" {
		return Pick{}, reason, false, err
	}
	return pk, "", true, nil
}

// startMerger queues one merger stage for the first still-unresolved conflicted
// file. The remaining files are queued one at a time by commitMergerResolution
// after each file's review passes, so checks, review and retry stay per file.
func (e *Engine) startMerger(ctx context.Context, c *chain, last model.Stage) (started, waiting bool, err error) {
	return e.startOneMerger(ctx, c, last)
}

// startOneMerger queues a single merger stage for the current (first unresolved)
// conflicted file, skipping models this attempt already tried. It is used for
// retries and infrastructure resubmission, so a failure retries only the file
// that failed.
func (e *Engine) startOneMerger(ctx context.Context, c *chain, last model.Stage) (started, waiting bool, err error) {
	e.syncResolvedStage(c.task.ID, newestConflictMergeStageID(c))
	if c.eff.ID == 0 {
		if nerr := e.noteMergerSkipOnce(ctx, c, "no effort for merger"); nerr != nil {
			return false, false, nerr
		}
		return false, false, nil
	}
	baseline := e.readBaseline(c.task.ID)
	var tried []string
	for i, st := range c.stages {
		if i < baseline {
			continue
		}
		if isMerger(st) {
			tried = append(tried, avoidKey(st.Backend, st.Model))
		}
	}
	if len(tried) >= mergerTryLimit {
		return false, false, nil
	}
	if !e.mergerOn(ctx, c.proj) {
		return false, false, nil
	}
	pk, reason, ok, err := e.mergerPick(ctx, c.proj, tried)
	if err != nil {
		return false, false, err
	}
	if !ok {
		if reason != "" {
			return false, true, e.deps.Store.SetWaitingReason(ctx, c.task.ID, "waiting for a merger: "+reason)
		}
		return false, false, nil
	}
	if err := e.noteEffort(ctx, SystemActor, "merge.merger", c.eff.ID, map[string]any{
		"task": c.task.Key, "attempt": c.att.N, "backend": pk.Backend, "model": pk.Model,
		"files": []string{e.currentConflictFile(c)}, "verdict": "started",
	}); err != nil {
		return false, false, err
	}
	_, _, err = e.Submit(ctx, BackendLane(pk.Backend),
		store.StageSpec{Attempt: c.att.ID, Role: "merger", Backend: pk.Backend, Model: pk.Model, QueueHash: last.QueueHash, PromptRef: mergerRef + c.task.Key},
		c.payload(last.QueueHash))
	return true, false, err
}

// handleMergeConflict starts the merger for a conflicted merge. It reports
// whether the conflict was taken over, so the attempt does not fail as it
// would without a merger.
func (e *Engine) handleMergeConflict(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	e.syncResolvedStage(c.task.ID, newestConflictMergeStageID(c))
	started, waiting, err := e.startMerger(ctx, c, last)
	if err != nil {
		return true, err
	}
	if started || waiting {
		return true, nil
	}
	return false, nil
}

// mergeConflictFiles are the files the newest merge stage reported conflicted.
func mergeConflictFiles(c *chain) []string {
	for i := len(c.stages) - 1; i >= 0; i-- {
		st := c.stages[i]
		if st.Role != "merge" {
			continue
		}
		var m mergeReport
		if json.Unmarshal(st.Parsed, &m) == nil && m.Kind == "conflict" {
			return m.Files
		}
	}
	return nil
}

// newestConflictMergeStageID is the id of the newest merge stage reporting a
// conflict, or 0 when none is known. The resolved set is scoped to it.
func newestConflictMergeStageID(c *chain) int64 {
	for i := len(c.stages) - 1; i >= 0; i-- {
		st := c.stages[i]
		if st.Role != "merge" {
			continue
		}
		var m mergeReport
		if json.Unmarshal(st.Parsed, &m) == nil && m.Kind == "conflict" {
			return st.ID
		}
	}
	return 0
}

// afterMerger judges a finished merger stage. On success it commits the merge
// resolution to the task branch and queues the merge again. A blocked merger,
// a leftover marker or an unreported dropped incoming change is one failed
// merger attempt; after mergerTryLimit the task fails as a merge failure.
func (e *Engine) afterMerger(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	out, err := schema.Parse[schema.MergerOut](last.Parsed)
	if err != nil {
		return true, e.retryMerger(ctx, c, last, "the merger's reply could not be read: "+err.Error())
	}
	if out.Blocked != "" {
		return true, e.retryMerger(ctx, c, last, "the merger stopped: "+out.Blocked)
	}
	current := e.currentConflictFile(c)
	if len(out.Files) == 0 && current != "" {
		out.Files = []string{current}
	}
	checkFiles := []string{}
	if current != "" {
		checkFiles = append(checkFiles, current)
	}
	for _, f := range out.Files {
		if !slices.Contains(checkFiles, f) {
			checkFiles = append(checkFiles, f)
		}
	}
	markers := conflictMarkers(c.att.Worktree, checkFiles)
	if len(markers) > 0 {
		return true, e.retryMerger(ctx, c, last, "conflict markers left in "+strings.Join(markers, ", "))
	}
	if missing := e.noLoss(ctx, c, out); len(missing) > 0 {
		return true, e.retryMerger(ctx, c, last, "incoming changes missing: "+strings.Join(missing, ", "))
	}
	if err := e.noteEffort(ctx, SystemActor, "merge.merger", c.eff.ID, map[string]any{
		"task": c.task.Key, "attempt": c.att.N, "backend": last.Backend, "model": last.Model,
		"files": out.Files, "verdict": "passed",
	}); err != nil {
		return false, err
	}
	return true, e.submitMergerReview(ctx, c, last)
}

// submitMergerReview queues a reviewer that reads the resolution diff before
// the merge is committed. Without an eligible reviewer the merge goes ahead,
// so a repository with no reviewer does not stall on one.
func (e *Engine) submitMergerReview(ctx context.Context, c *chain, last model.Stage) error {
	v, err := e.newView(ctx)
	if err != nil {
		return err
	}
	if len(v.candidates("reviewer", c.proj.Slug)) == 0 {
		return e.commitMergerResolution(ctx, c, last)
	}
	pk, _, reason, err := e.pickEffortStage(ctx, c.proj, "reviewer", nil, "")
	if err != nil {
		return err
	}
	if reason != "" {
		return e.deps.Store.SetWaitingReason(ctx, c.task.ID, "waiting for a reviewer of the merge: "+reason)
	}
	_, _, err = e.Submit(ctx, BackendLane(pk.Backend),
		store.StageSpec{Attempt: c.att.ID, Role: "reviewer", Backend: pk.Backend, Model: pk.Model, QueueHash: last.QueueHash, PromptRef: mergeReviewRef + c.task.Key},
		c.payload(last.QueueHash))
	return err
}

// commitMergerResolution commits the resolved merge on the task branch and
// queues the ordinary merge again, which now fast-forwards. When more
// conflicted files remain, it instead records this file's resolution and
// queues the next per-file merger, deferring the commit to the last file.
func (e *Engine) commitMergerResolution(ctx context.Context, c *chain, last model.Stage) error {
	if e.moreFilesRemain(c) {
		current := e.currentConflictFile(c)
		if current != "" {
			if err := e.markResolved(ctx, c, current); err != nil {
				return err
			}
		}
		started, waiting, err := e.startOneMerger(ctx, c, last)
		if err != nil {
			return err
		}
		if started || waiting {
			return nil
		}
		return e.fail(ctx, c, Failure{Kind: FailMerge, Stage: last})
	}
	msg := fmt.Sprintf("Resolve merge conflict for %s with both sides' behaviour (merger %s)", c.task.Key, last.Model)
	if _, err := e.deps.Git.CommitAll(ctx, c.proj.RepoPath, c.att.Worktree, msg,
		gitsvc.Trailers{Task: taskName(c.task), Attempt: c.att.N}); err != nil && !errors.Is(err, gitsvc.ErrNothingToCommit) {
		return err
	}
	return e.submitMerge(ctx, c, last)
}

func isMergeReview(st model.Stage) bool {
	return st.Role == "reviewer" && strings.HasPrefix(st.PromptRef, mergeReviewRef)
}

// afterMergeReview applies the merge reviewer's verdict. A pass commits the
// resolution; a repair hands the same conflict to the next merger with the
// reviewer's findings.
func (e *Engine) afterMergeReview(ctx context.Context, c *chain, last model.Stage) error {
	out, err := schema.Parse[schema.ReviewOut](last.Parsed)
	if err != nil {
		return e.retryMerger(ctx, c, last, "the merge review could not be read: "+err.Error())
	}
	if out.Verdict != "pass" {
		reason := out.Summary
		if len(out.Issues) > 0 {
			parts := make([]string, 0, len(out.Issues))
			for _, is := range out.Issues {
				parts = append(parts, is.Description)
			}
			reason = strings.Join(parts, "; ")
		}
		return e.retryMerger(ctx, c, last, "the merge reviewer asked for repair: "+reason)
	}
	if err := e.noteEffort(ctx, SystemActor, "merge.review", c.eff.ID, map[string]any{
		"task": c.task.Key, "attempt": c.att.N, "backend": last.Backend, "model": last.Model,
		"files": mergeConflictFiles(c), "verdict": "passed",
	}); err != nil {
		return err
	}
	return e.commitMergerResolution(ctx, c, last)
}

// retryMerger records a failed merger attempt and starts the next candidate,
// or fails the attempt when they are used up.
func (e *Engine) retryMerger(ctx context.Context, c *chain, last model.Stage, why string) error {
	_ = e.noteEffort(ctx, SystemActor, "merge.merger", c.eff.ID, map[string]any{
		"task": c.task.Key, "attempt": c.att.N, "backend": last.Backend, "model": last.Model,
		"files": []string{e.currentConflictFile(c)}, "verdict": "failed", "reason": why,
	})
	baseline := e.readBaseline(c.task.ID)
	n := 0
	for i, st := range c.stages {
		if i < baseline {
			continue
		}
		if isMerger(st) {
			n++
		}
	}
	if n >= mergerTryLimit {
		if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, "merge conflict needs a human: "+why); err != nil {
			return err
		}
		return e.fail(ctx, c, Failure{Kind: FailMerge, Stage: last})
	}
	started, waiting, err := e.startOneMerger(ctx, c, last)
	if err != nil {
		return err
	}
	if started || waiting {
		return nil
	}
	return e.fail(ctx, c, Failure{Kind: FailMerge, Stage: last})
}

// prepareMergerConflict puts the task worktree back on its branch tip and
// re-applies the conflicted merge, so every merger model starts from markers
// rather than from an earlier model's partial edit. Files already resolved by
// earlier per-file mergers are restored from the persisted copies, so they stay
// resolved and serve as read-only context.
func (e *Engine) prepareMergerConflict(ctx context.Context, proj store.Project, att model.Attempt, effort int64) error {
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	if err := e.deps.Git.ResetTask(ctx, proj.RepoPath, att.Worktree, "HEAD"); err != nil {
		return err
	}
	if _, err := e.deps.Git.PrepareConflictRepair(ctx, proj.RepoPath, att.Worktree, ef.IntegrationBranch); err != nil {
		return err
	}
	for _, f := range e.resolvedFiles(att.Task) {
		content, rerr := e.readPersisted(att.Task, f)
		if rerr != nil {
			continue
		}
		p := filepath.Join(att.Worktree, filepath.Clean(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			continue
		}
		_ = os.WriteFile(p, []byte(content), 0o644)
	}
	return nil
}

// conflictMarkers lists the conflicted files still carrying merge markers.
func conflictMarkers(wt string, files []string) []string {
	var out []string
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join(wt, filepath.Clean(rel)))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "<<<<<<< ") || line == "=======" || strings.HasPrefix(line, ">>>>>>> ") {
				out = append(out, rel)
				break
			}
		}
	}
	return out
}

// resolvedDir is the per-task directory that holds resolved merger files and
// the per-merge attempt counter.
func (e *Engine) resolvedDir(task int64) string {
	return filepath.Dir(e.baseCommitFile(task))
}

// syncResolvedStage scopes this task's resolved set to the merge stage that
// reported the current conflict: when the recorded merge stage changes (or is
// recorded for the first time), the stale resolved files and baseline are
// cleared so a new conflicted merge starts with an empty resolved set.
func (e *Engine) syncResolvedStage(task int64, stageID int64) {
	if stageID == 0 {
		return
	}
	dir := e.resolvedDir(task)
	marker := filepath.Join(dir, "resolved_stage")
	var old int64 = -1
	if b, err := os.ReadFile(marker); err == nil {
		if n, perr := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); perr == nil {
			old = n
		}
	}
	if old == stageID {
		return
	}
	_ = os.RemoveAll(filepath.Join(dir, "resolved"))
	_ = os.Remove(filepath.Join(dir, "merger_baseline"))
	_ = os.Remove(filepath.Join(dir, "merger_attempts"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	_ = os.WriteFile(marker, []byte(strconv.FormatInt(stageID, 10)), 0o600)
}

// persistResolved stores a resolved file's content under the task's base-commit
// directory so later per-file mergers can restore it as read-only context.
func (e *Engine) persistResolved(task int64, file, content string) error {
	p := filepath.Join(e.resolvedDir(task), "resolved", filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(content), 0o600)
}

// readPersisted reads a previously persisted resolved file.
func (e *Engine) readPersisted(task int64, file string) (string, error) {
	b, err := os.ReadFile(filepath.Join(e.resolvedDir(task), "resolved", filepath.FromSlash(file)))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// resolvedFiles lists the files already resolved for this task.
func (e *Engine) resolvedFiles(task int64) []string {
	root := filepath.Join(e.resolvedDir(task), "resolved")
	var out []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out
}

// readBaseline returns the stage index recorded when the current file's merger
// sequence began, so retries for one file do not count mergers from earlier
// files.
func (e *Engine) readBaseline(task int64) int {
	b, err := os.ReadFile(filepath.Join(e.resolvedDir(task), "merger_baseline"))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// resolvedSet is resolvedFiles as a set.
func (e *Engine) resolvedSet(task int64) map[string]bool {
	out := map[string]bool{}
	for _, f := range e.resolvedFiles(task) {
		out[f] = true
	}
	return out
}

// currentConflictFile is the first conflicted file not yet resolved.
func (e *Engine) currentConflictFile(c *chain) string {
	e.syncResolvedStage(c.task.ID, newestConflictMergeStageID(c))
	files := mergeConflictFiles(c)
	resolved := e.resolvedSet(c.task.ID)
	for _, f := range files {
		if !resolved[f] {
			return f
		}
	}
	if len(files) > 0 {
		return files[0]
	}
	return ""
}

// moreFilesRemain reports whether at least one conflicted file besides the
// current one is still unresolved.
func (e *Engine) moreFilesRemain(c *chain) bool {
	e.syncResolvedStage(c.task.ID, newestConflictMergeStageID(c))
	files := mergeConflictFiles(c)
	resolved := e.resolvedSet(c.task.ID)
	n := 0
	for _, f := range files {
		if !resolved[f] {
			n++
		}
	}
	return n > 1
}

// markResolved persists the current file's resolution and resets the per-file
// attempt counter.
func (e *Engine) markResolved(ctx context.Context, c *chain, file string) error {
	e.syncResolvedStage(c.task.ID, newestConflictMergeStageID(c))
	content, err := os.ReadFile(filepath.Join(c.att.Worktree, filepath.Clean(file)))
	if err != nil {
		return err
	}
	if ms := conflictMarkers(c.att.Worktree, []string{file}); len(ms) > 0 {
		return fmt.Errorf("cannot mark a file with conflict markers resolved: %s", file)
	}
	if err := e.persistResolved(c.task.ID, file, string(content)); err != nil {
		return err
	}
	if err := os.MkdirAll(e.resolvedDir(c.task.ID), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(e.resolvedDir(c.task.ID), "merger_attempts"), []byte("0"), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(e.resolvedDir(c.task.ID), "merger_baseline"), []byte(strconv.Itoa(len(c.stages))), 0o600)
}

// noLoss checks that every line either side added since the merge base is still
// in the merged file: the task side's and the integration side's. A line
// missing from a file the merger's notes name is allowed (the merger reported
// the deliberate drop).
func (e *Engine) noLoss(ctx context.Context, c *chain, out schema.MergerOut) []string {
	taskBranch := gitsvc.TaskBranch(effortName(c.eff.ID), taskName(c.task))
	base, err := e.deps.Git.MergeBase(ctx, c.proj.RepoPath, c.eff.IntegrationBranch, taskBranch)
	if err != nil {
		return []string{"could not find the merge base: " + err.Error()}
	}
	taskDiff, err := e.deps.Git.DiffRefs(ctx, c.proj.RepoPath, base, taskBranch, 1<<20)
	if err != nil {
		return []string{"could not read the task diff: " + err.Error()}
	}
	integrationDiff, err := e.deps.Git.DiffRefs(ctx, c.proj.RepoPath, base, c.eff.IntegrationBranch, 1<<20)
	if err != nil {
		return []string{"could not read the integration diff: " + err.Error()}
	}
	missing := incomingMissing(taskDiff, integrationDiff, func(file string) (string, error) {
		b, err := os.ReadFile(filepath.Join(c.att.Worktree, filepath.Clean(file)))
		return string(b), err
	}, out.Notes)
	checkSet := []string{}
	if len(out.Files) > 0 {
		checkSet = append(checkSet, out.Files...)
	}
	current := e.currentConflictFile(c)
	if current != "" && !slices.Contains(checkSet, current) {
		checkSet = append(checkSet, current)
	}
	if len(checkSet) > 0 {
		var filtered []string
		for _, m := range missing {
			if slices.Contains(checkSet, m) {
				filtered = append(filtered, m)
			}
		}
		missing = filtered
	}
	return missing
}

// incomingMissing is the no-loss check: every line either side added is still in
// the result. It takes the task diff, the integration diff, a reader for each
// mentioned file, and the merger's notes. Files named in the notes are skipped
// because the drop was reported.
func incomingMissing(taskDiff, integrationDiff string, read func(string) (string, error), notes []string) []string {
	diffs := []string{taskDiff, integrationDiff}
	return missingFromDiffs(diffs, read, notes)
}

func missingFromDiffs(diffs []string, read func(string) (string, error), notes []string) []string {
	var missing []string
	lines := map[string]map[string]bool{}
	for _, diff := range diffs {
		file := ""
		for _, line := range strings.Split(diff, "\n") {
			if strings.HasPrefix(line, "+++ b/") {
				file = strings.TrimPrefix(line, "+++ b/")
				continue
			}
			if !strings.HasPrefix(line, "+") || strings.HasPrefix(line, "+++") {
				continue
			}
			if file == "" || dropped(file, notes) {
				continue
			}
			want := strings.TrimSpace(strings.TrimPrefix(line, "+"))
			if want == "" {
				continue
			}
			body, ok := lines[file]
			if !ok {
				b, err := read(file)
				if err != nil {
					missing = appendOnce(missing, file)
					continue
				}
				body = map[string]bool{}
				for _, l := range strings.Split(b, "\n") {
					body[strings.TrimSpace(l)] = true
				}
				lines[file] = body
			}
			if !body[want] {
				missing = appendOnce(missing, file)
			}
		}
	}
	return missing
}

func appendOnce(list []string, item string) []string {
	if slices.Contains(list, item) {
		return list
	}
	return append(list, item)
}

func dropped(file string, notes []string) bool {
	for _, n := range notes {
		if strings.Contains(n, file) {
			return true
		}
	}
	return false
}

// mergerEffort resolves the effort a merger stage belongs to. Merger stages
// are attempt stages, so st.Effort is always 0; the effort comes from the
// stage's attempt through its task's queue. Reading st.Effort here crashed
// every merger with "effort 0: not found".
func (e *Engine) mergerEffort(ctx context.Context, st model.Stage) (model.Effort, error) {
	if st.Effort != 0 {
		return e.deps.Store.GetEffort(ctx, st.Effort)
	}
	att, err := e.deps.Store.GetAttempt(ctx, st.Attempt)
	if err != nil {
		return model.Effort{}, err
	}
	task, err := e.deps.Store.GetTask(ctx, att.Task)
	if err != nil {
		return model.Effort{}, err
	}
	effortID, err := e.deps.Store.QueueEffort(ctx, task.Queue)
	if err != nil {
		return model.Effort{}, err
	}
	if effortID == 0 {
		return model.Effort{}, fmt.Errorf("merger stage %d: no effort", st.ID)
	}
	return e.deps.Store.GetEffort(ctx, effortID)
}

// noteMergerSkipOnce records why no merger started, the first time only.
func (e *Engine) noteMergerSkipOnce(ctx context.Context, c *chain, reason string) error {
	evs, err := e.effortEvents(ctx, c.eff.ID, "merge.merger.skip")
	if err != nil {
		return err
	}
	for _, ev := range evs {
		if strings.Contains(ev.DetailJSON, reason) {
			return nil
		}
	}
	return e.noteEffort(ctx, SystemActor, "merge.merger.skip", c.eff.ID, map[string]any{
		"task": c.task.Key, "attempt": c.att.N, "reason": reason, "verdict": "skipped",
	})
}

// mergerPrompt fills the merger prompt with the branches, conflict and logs.
func (e *Engine) mergerPrompt(ctx context.Context, project string, st model.Stage) (string, error) {
	text, err := prompts.Load("merger")
	if err != nil {
		return "", err
	}
	ef, err := e.mergerEffort(ctx, st)
	if err != nil {
		return "", err
	}
	key := strings.TrimPrefix(st.PromptRef, mergerRef)
	tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return "", err
	}
	var task model.Task
	for _, t := range tasks {
		if t.Key == key {
			task = t
		}
	}
	if task.ID == 0 {
		return "", fmt.Errorf("merger stage %d: task %s not found", st.ID, key)
	}
	proj, err := e.deps.Store.GetProject(ctx, project)
	if err != nil {
		return "", err
	}
	taskBranch := gitsvc.TaskBranch(effortName(ef.ID), taskName(task))
	tj, _ := json.Marshal(task.TaskDef)
	var allFiles []string
	var conflictStageID int64
	base, _ := e.deps.Git.MergeBase(ctx, proj.RepoPath, ef.IntegrationBranch, taskBranch)
	stages, _ := e.deps.Store.ListAttemptStages(ctx, st.Attempt)
	var prior strings.Builder
	for _, s := range stages {
		var m mergeReport
		if s.Role == "merge" && json.Unmarshal(s.Parsed, &m) == nil && m.Kind == "conflict" {
			allFiles = m.Files
			conflictStageID = s.ID
		}
		if isMerger(s) {
			fmt.Fprintf(&prior, "- %s: %s\n", s.Model, s.RawOutput)
		}
	}
	e.syncResolvedStage(task.ID, conflictStageID)
	resolved := e.resolvedFiles(task.ID)
	resolvedSet := map[string]bool{}
	for _, f := range resolved {
		resolvedSet[f] = true
	}
	var files []string
	for _, f := range allFiles {
		if !resolvedSet[f] {
			files = []string{f}
			break
		}
	}
	if len(files) == 0 && len(allFiles) > 0 {
		files = []string{allFiles[0]}
	}
	incoming, _ := e.deps.Git.LogRange(ctx, proj.RepoPath, base, taskBranch, 16<<10)
	baseLog, _ := e.deps.Git.LogRange(ctx, proj.RepoPath, base, ef.IntegrationBranch, 16<<10)
	rep := strings.NewReplacer(
		"{{TASK_JSON}}", string(tj),
		"{{FRD_SECTION}}", e.frdSection(ctx, task),
		"{{TASK_BRANCH}}", taskBranch,
		"{{BASE_BRANCH}}", ef.IntegrationBranch,
		"{{CONFLICT_FILES}}", bullet(files),
		"{{RESOLVED_FILES}}", bulletOrNone(resolved),
		"{{INCOMING_LOG}}", logOrNone(incoming),
		"{{BASE_LOG}}", logOrNone(baseLog),
		"{{PRIOR_ATTEMPTS}}", logOrNone(prior.String()),
	)
	return rep.Replace(text), nil
}

// mergerReviewPrompt fills the reviewer prompt with the resolution diff and
// the merger's account of it.
func (e *Engine) mergerReviewPrompt(ctx context.Context, project string, st model.Stage) (string, error) {
	text, err := prompts.Load("merger-review")
	if err != nil {
		return "", err
	}
	ef, err := e.mergerEffort(ctx, st)
	if err != nil {
		return "", err
	}
	att, err := e.deps.Store.GetAttempt(ctx, st.Attempt)
	if err != nil {
		return "", err
	}
	task, err := e.deps.Store.GetTask(ctx, att.Task)
	if err != nil {
		return "", err
	}
	taskBranch := gitsvc.TaskBranch(effortName(ef.ID), taskName(task))
	tj, _ := json.Marshal(task.TaskDef)
	var allFiles []string
	var conflictStageID int64
	mergerOut := "(no merger reply)"
	stages, _ := e.deps.Store.ListAttemptStages(ctx, att.ID)
	for _, s := range stages {
		var m mergeReport
		if s.Role == "merge" && json.Unmarshal(s.Parsed, &m) == nil && m.Kind == "conflict" {
			allFiles = m.Files
			conflictStageID = s.ID
		}
		if isMerger(s) && len(s.Parsed) > 0 {
			mergerOut = string(s.Parsed)
		}
	}
	e.syncResolvedStage(task.ID, conflictStageID)
	resolvedSet := map[string]bool{}
	for _, f := range e.resolvedFiles(task.ID) {
		resolvedSet[f] = true
	}
	var files []string
	for _, f := range allFiles {
		if !resolvedSet[f] {
			files = []string{f}
			break
		}
	}
	if len(files) == 0 && len(allFiles) > 0 {
		files = []string{allFiles[0]}
	}
	proj, err := e.deps.Store.GetProject(ctx, project)
	if err != nil {
		return "", err
	}
	diff, _ := e.deps.Git.WorktreeDiff(ctx, proj.RepoPath, att.Worktree, 1<<20)
	rep := strings.NewReplacer(
		"{{TASK_JSON}}", string(tj),
		"{{FRD_SECTION}}", e.frdSection(ctx, task),
		"{{TASK_BRANCH}}", taskBranch,
		"{{BASE_BRANCH}}", ef.IntegrationBranch,
		"{{CONFLICT_FILES}}", bullet(files),
		"{{MERGER_OUT}}", mergerOut,
		"{{RESOLUTION_DIFF}}", diffOrNone(diff),
	)
	return rep.Replace(text), nil
}

func diffOrNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(no diff: the resolution matches the task branch)"
	}
	return s
}

func bulletOrNone(items []string) string {
	if len(items) == 0 {
		return "- (none)"
	}
	var b strings.Builder
	for _, it := range items {
		b.WriteString("- " + it + "\n")
	}
	return b.String()
}

func bullet(items []string) string {
	if len(items) == 0 {
		return "- (none reported)"
	}
	var b strings.Builder
	for _, it := range items {
		b.WriteString("- " + it + "\n")
	}
	return b.String()
}

func logOrNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(no commits)"
	}
	return "```\n" + s + "\n```"
}
