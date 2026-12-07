package engine

import (
	"context"
	"os"
	"path/filepath"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/store"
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
	if _, err := os.Stat(e.CleanSummaryPath(effort)); err == nil {
		return true
	}
	for _, p := range []string{
		filepath.Join(e.deps.DataDir, "clean-summary-"+strconv.FormatInt(effort, 10)+".json"),
		filepath.Join(e.deps.DataDir, "effort-"+strconv.FormatInt(effort, 10)+"-clean-summary.json"),
		filepath.Join(e.deps.DataDir, "summaries", "clean-"+strconv.FormatInt(effort, 10)+".json"),
	} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	_ = store.ErrNotFound
	return false
}
