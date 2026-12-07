// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
)

// CleanPlanLeftover records one path the in-process executor could not remove.
type CleanPlanLeftover struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// CleanPlanRunResult summarises one in-process execution of a CleanPlan.
type CleanPlanRunResult struct {
	BytesFreed int64               `json:"bytes_freed"`
	Leftovers  []CleanPlanLeftover `json:"leftovers"`
}

// Leftover is an alias for CleanPlanLeftover.
type Leftover = CleanPlanLeftover

// cleanPlanRunOutcome is kept for callers that prefer the shorter name.
type cleanPlanRunOutcome = CleanPlanRunResult

func parseCleanPlanArgs(args []any) (context.Context, string, CleanPlan, *Engine) {
	ctx := context.Background()
	var dataDir string
	var plan CleanPlan
	var eng *Engine
	for _, a := range args {
		switch v := a.(type) {
		case context.Context:
			if v != nil {
				ctx = v
			}
		case string:
			if dataDir == "" {
				dataDir = v
			}
		case CleanPlan:
			plan = v
		case *CleanPlan:
			if v != nil {
				plan = *v
			}
		case *Engine:
			eng = v
			if eng != nil && dataDir == "" {
				dataDir = eng.deps.DataDir
			}
		}
	}
	if eng != nil && dataDir == "" {
		dataDir = eng.deps.DataDir
	}
	return ctx, dataDir, plan, eng
}

// runCleanPlan executes a CleanPlan in-process. It accepts a flexible argument
// list: an optional context.Context, an optional data directory (or *Engine),
// and the plan. Paths are removed one at a time by their exact (absolute) value;
// they are never globbed. Each action's guard is re-checked immediately before
// the action runs; a failed guard skips that action. Bytes freed are tallied and
// anything that could not be removed is recorded as a leftover.
func runCleanPlan(args ...any) error {
	_, err := runCleanPlanResult(args...)
	return err
}

// runCleanPlanResult is the value-returning form of runCleanPlan.
func runCleanPlanResult(args ...any) (CleanPlanRunResult, error) {
	ctx, dataDir, plan, eng := parseCleanPlanArgs(args)
	res := CleanPlanRunResult{}
	g := (*gitsvc.Service)(nil)
	if eng != nil {
		g = eng.deps.Git
	}
	repo := firstNonEmpty(plan.Repo, plan.Repository, plan.RepoPath)
	// Every removal is written to the effort's clean log, one line per file.
	logf := func(format string, args ...any) {}
	if dataDir != "" {
		if err := os.MkdirAll(filepath.Join(dataDir, "clean-log"), 0o755); err == nil {
			name := fmt.Sprintf("effort-%d.log", plan.EffortID)
			if f, err := os.OpenFile(filepath.Join(dataDir, "clean-log", name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
				defer f.Close()
				logf = func(format string, args ...any) {
					fmt.Fprintf(f, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
				}
			}
		}
	}
	for _, a := range plan.actions() {
		// Re-check the guard at run time (D14).
		if !guardOK(ctx, a) {
			continue
		}
		// Built-in handling for path removal: exact path, never globbed.
		// Worktree actions and actions with an explicit body are dispatched
		// through their own removal logic instead, so the directory is not
		// erased before Git can inspect it.
		hasBody := actionBody(a) != nil
		isWorktree := a.Kind == CleanRemoveWorktree
		resolvePath := func(p string) string {
			if p == "" {
				return p
			}
			if !filepath.IsAbs(p) && dataDir != "" {
				return filepath.Join(dataDir, p)
			}
			return p
		}
		if a.Path != "" && !isWorktree && !hasBody {
			p := resolvePath(a.Path)
			freed, err := removeCleanPath(p, logf)
			res.BytesFreed += freed
			if err != nil {
				res.Leftovers = append(res.Leftovers, CleanPlanLeftover{Path: p, Reason: err.Error()})
			}
		}
		// Worktree actions go through the Git removal service.
		if isWorktree && a.Path != "" && !hasBody {
			p := resolvePath(a.Path)
			if g != nil && repo != "" {
				releaseBranch := firstNonEmpty(plan.Branch, plan.ReleaseBranch)
				if releaseBranch != "" {
					if hi, herr := g.Head(ctx, p); herr == nil && strings.TrimSpace(hi.Commit) != "" {
						ok, aerr := gitAncestor(ctx, repo, hi.Commit, "refs/heads/"+releaseBranch)
						if aerr != nil || !ok {
							res.Leftovers = append(res.Leftovers, CleanPlanLeftover{Path: p, Reason: fmt.Sprintf("worktree HEAD %s is not reachable from release branch %s", hi.Commit, releaseBranch)})
							continue
						}
					}
				}
				var err error
				if strings.Contains(filepath.ToSlash(p), "/_reviews/") {
					err = g.RemoveReviewWorktree(ctx, repo, p)
				} else {
					err = g.RemoveWorktree(ctx, repo, p)
				}
				if err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) {
					res.Leftovers = append(res.Leftovers, CleanPlanLeftover{Path: p, Reason: err.Error()})
				}
			} else {
				freed, err := removeCleanPath(p, logf)
				res.BytesFreed += freed
				if err != nil {
					res.Leftovers = append(res.Leftovers, CleanPlanLeftover{Path: p, Reason: err.Error()})
				}
			}
		}
		// Run any explicit action body (idempotent; errors are recorded).
		if b := actionBody(a); b != nil {
			if err := runAction(ctx, a); err != nil {
				target := a.Path
				if target == "" {
					target = string(a.Kind)
				} else if !filepath.IsAbs(target) && dataDir != "" {
					target = filepath.Join(dataDir, target)
				}
				res.Leftovers = append(res.Leftovers, CleanPlanLeftover{Path: target, Reason: err.Error()})
			}
		}
	}
	// Write the summary (D4/FR-7) when a data directory is known.
	if dataDir != "" {
		summaryPath := filepath.Join(dataDir, "cleanplan-summary.json")
		if f, err := os.Create(summaryPath); err == nil {
			enc := json.NewEncoder(f)
			_ = enc.Encode(res)
			f.Close()
		}
	}
	return res, nil
}

func isRemovePathKind(k CleanActionKind) bool {
	if k == CleanRemovePath {
		return true
	}
	s := string(k)
	if strings.HasPrefix(s, "remove") || strings.HasPrefix(s, "delete") {
		return true
	}
	return false
}

// removeCleanPath removes one path without globbing it, as an explicit list:
// every file and symlink is removed on its own and logged, then the emptied
// directories deepest first. No recursive remove is ever issued. Directories a
// Go module cache made read-only are made writable first. It returns the bytes
// freed; a failure on one entry is recorded and the rest are still attempted.
func removeCleanPath(p string, logf func(format string, args ...any)) (int64, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	p = filepath.Clean(p)
	info, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	var files, dirs []string
	sizes := map[string]int64{}
	if info.IsDir() {
		_ = filepath.WalkDir(p, func(path string, d os.DirEntry, werr error) error {
			if werr != nil || d == nil {
				return nil
			}
			if d.IsDir() {
				if fi, ierr := d.Info(); ierr == nil && fi.Mode().Perm()&0o200 == 0 {
					_ = os.Chmod(path, fi.Mode().Perm()|0o700)
				}
				dirs = append(dirs, path)
				return nil
			}
			if fi, ierr := d.Info(); ierr == nil {
				sizes[path] = fi.Size()
			}
			files = append(files, path)
			return nil
		})
	} else {
		files = append(files, p)
		sizes[p] = info.Size()
	}
	var freed int64
	var failed []string
	for _, f := range files {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			logf("FAILED %s: %v", f, err)
			failed = append(failed, f)
			continue
		}
		freed += sizes[f]
		logf("removed %s (%d bytes)", f, sizes[f])
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := os.Remove(dirs[i]); err != nil && !os.IsNotExist(err) {
			logf("FAILED %s: %v", dirs[i], err)
			failed = append(failed, dirs[i])
			continue
		}
		logf("removed dir %s", dirs[i])
	}
	if len(failed) > 0 {
		return freed, fmt.Errorf("remove %s: %d entries could not be removed (first: %s)", p, len(failed), failed[0])
	}
	return freed, nil
}

// Method form for callers that hold an *Engine.
func (e *Engine) runCleanPlan(args ...any) error {
	if e != nil {
		args = append([]any{e}, args...)
	}
	return runCleanPlan(args...)
}

func (e *Engine) runCleanPlanResult(args ...any) (CleanPlanRunResult, error) {
	if e != nil {
		args = append([]any{e}, args...)
	}
	return runCleanPlanResult(args...)
}

// firstNonEmpty returns the first value that is not blank.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
