// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CleanPlanLeftover records one path the in-process executor could not remove.
type CleanPlanLeftover struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// CleanPlanRunResult summarises one in-process execution of a CleanPlan.
type CleanPlanRunResult struct {
	BytesFreed int64              `json:"bytes_freed"`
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
	ctx, dataDir, plan, _ := parseCleanPlanArgs(args)
	res := CleanPlanRunResult{}
	for _, a := range plan.actions() {
		// Re-check the guard at run time (D14).
		if !guardOK(ctx, a) {
			continue
		}
		// Built-in handling for path removal: exact path, never globbed.
		// Any action carrying a Path is treated as a removal, regardless of
		// its Kind, so plans built by different callers behave the same.
		if a.Path != "" {
			p := a.Path
			if !filepath.IsAbs(p) && dataDir != "" {
				p = filepath.Join(dataDir, p)
			}
			freed, err := removeCleanPath(p)
			res.BytesFreed += freed
			if err != nil {
				res.Leftovers = append(res.Leftovers, CleanPlanLeftover{Path: p, Reason: err.Error()})
			}
		}
		// Run any explicit action body (idempotent; errors are recorded).
		if b := actionBody(a); b != nil {
			if err := runAction(ctx, a); err != nil {
				target := a.Path
				if target == "" {
					target = string(a.Kind)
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

// removeCleanPath removes a single path without globbing it. It returns the
// number of bytes freed (best effort, for files and directory trees).
func removeCleanPath(p string) (int64, error) {
	// Never interpret glob metacharacters: operate on the literal path.
	p = filepath.Clean(p)
	info, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	freed := int64(0)
	if info.IsDir() {
		_ = filepath.WalkDir(p, func(path string, d os.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			if d != nil && !d.IsDir() {
				if fi, ierr := d.Info(); ierr == nil {
					freed += fi.Size()
				}
			}
			return nil
		})
	} else {
		freed = info.Size()
	}
	if err := os.RemoveAll(p); err != nil {
		return 0, fmt.Errorf("remove %s: %w", p, err)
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
