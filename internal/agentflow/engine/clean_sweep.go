package engine

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"
)

// cleanSweep is the catch-up half of the cleanup pass. A pass that records
// release_merged and then stops (or loses the immediate cleanup) leaves an
// obsolete effort's rows in place; this sweep finds those efforts on the
// engine tick and runs the same cleanEffort pass for a few of them, so the
// cleanup is retried rather than lost. An effort that already carries a clean
// record (a tracker outbox row, a recorded cleanup.skipped step, or a stored
// clean summary) is left alone, and a failed or unmerged effort is never
// touched because effortObsolete is the only gate.
func (e *Engine) cleanSweep(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	defer e.pruneOldLogs(ctx)
	s := e.deps.Store
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return
	}
	done := 0
	for _, p := range projects {
		efforts, err := s.ListEfforts(ctx, p.Slug)
		if err != nil {
			continue
		}
		for _, ef := range efforts {
			if done >= sweepBatch {
				return
			}
			if e.debugHolds(ctx, ef.Updated) {
				continue
			}
			ok, _, err := e.effortObsolete(ctx, ef.ID)
			if err != nil || !ok {
				continue
			}
			if e.hasCleanRecord(ctx, ef.ID) {
				continue
			}
			done++
			_ = e.cleanEffort(ctx, ef.ID)
		}
	}
}

// CleanSweep is the exported alias.
func (e *Engine) CleanSweep(ctx context.Context) { e.cleanSweep(ctx) }

// pruneOldLogs removes old clean and archive logs, unless debug mode keeps logs for longer than they would be.
func (e *Engine) pruneOldLogs(ctx context.Context) {
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil || (set.DebugMode && set.LogKeepDays < set.DebugKeepDays) {
		return
	}
	pruneOldDirEntries(ctx, e, filepath.Join(e.deps.DataDir, "clean-log"), "clean-log age prune")
	pruneOldDirEntries(ctx, e, filepath.Join(e.deps.DataDir, "archive"), "archive age prune")
}

// pruneOldDirEntries removes files from dir whose modification time is older
// than log_keep_days, one file at a time, logging each removal with log.Printf.
// A log_keep_days of 0 removes nothing; recent files are left in place.
func pruneOldDirEntries(ctx context.Context, e *Engine, dir string, domain string) {
	if dir == "" || !filepath.IsAbs(dir) {
		return
	}
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	defer d.Close()

	s, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return
	}
	keepDays := s.LogKeepDays
	if keepDays <= 0 {
		return
	}
	cutoff := time.Now().Add(-time.Duration(keepDays) * 24 * time.Hour)

	entries, err := d.Readdir(-1)
	if err != nil {
		return
	}
	base := filepath.Clean(dir)
	for _, ei := range entries {
		if ei.IsDir() {
			continue
		}
		fp := filepath.Join(dir, ei.Name())
		if filepath.Clean(fp) == base {
			continue
		}
		info, err := os.Lstat(fp)
		if err != nil {
			continue
		}
		if !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.Remove(fp); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			log.Printf("%s: remove %s: %v", domain, fp, err)
			continue
		}
		log.Printf("%s: removed %s", domain, fp)
	}
}

// hasCleanRecord reports whether an effort already carries evidence of a
// cleanup pass (or a recorded skip), so the sweep does not repeat it.
func (e *Engine) hasCleanRecord(ctx context.Context, effort int64) bool {
	s := e.deps.Store
	if row, err := loadTrackerOutbox(ctx, s, effort); err == nil && row != nil {
		return true
	}
	if ev, err := s.LatestEffortEvent(ctx, effort, eventCleanupSkipped); err == nil && ev.ID != 0 {
		return true
	}
	if _, err := e.CleanSummary(ctx, effort); err == nil {
		return true
	}
	return false
}
