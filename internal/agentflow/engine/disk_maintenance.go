// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

var errDiskPressureAdmission = errors.New("stage admission paused by disk pressure")

type diskPressureStatus struct {
	free          int64
	hasSample     bool
	paused        bool
	warning       bool
	since         int64
	lastBatch     int
	batchRelevant bool
	problem       string
}

// Check at the shared submit boundary so background planner, review and verify
// stages also observe the admission floor. Disabled pressure keeps the legacy
// dispatcher's guard and does not change admission for other stage roles.
func (e *Engine) checkStageDiskAdmission(ctx context.Context) error {
	settings, err := e.deps.Store.GetSettings(ctx)
	if err != nil || !settings.StageHomePressureEnabled {
		return err
	}
	free, err := e.stageHomeFreeSpace()
	if err != nil {
		return fmt.Errorf("%w: %v", errDiskPressureAdmission, err)
	}
	if DiskPressureThresholds(settings.MinFreeSpaceGB, true).AdmissionPaused(free) {
		return errDiskPressureAdmission
	}
	return nil
}

// maintainStageHomePressure looks how full the disk is, for the owner to know, and makes room. In debug mode it only looks.
func (e *Engine) maintainStageHomePressure(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, stageHomePassBudget)
	defer cancel()
	e.mu.Lock()
	previous := e.diskPressure
	e.mu.Unlock()
	s := diskPressureStatus{lastBatch: previous.lastBatch, batchRelevant: previous.batchRelevant}
	settings, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		s.problem, s.paused = err.Error(), true
		e.recordDiskPressure(s)
		return
	}
	policy := DiskPressureThresholds(settings.MinFreeSpaceGB, settings.StageHomePressureEnabled)
	probe := func() (bool, error) {
		free, err := e.stageHomeFreeSpace()
		if err != nil {
			s.problem = err.Error()
			s.hasSample = false
			s.paused = policy.Enabled
			return false, err
		}
		s.free, s.hasSample = free, true
		s.paused = policy.AdmissionPaused(free)
		s.warning = policy.Warning(free) || (!policy.Enabled && s.paused)
		return policy.Reclaiming(free), nil
	}
	needed, _ := probe()
	if needed {
		before := s.free
		s.lastBatch, s.batchRelevant = 0, true
		for needed && ctx.Err() == nil {
			n, inspected, err := e.pruneStageHomeBatch(ctx, e.removableBefore(ctx, e.deps.Clock()).UnixMilli(), "pressure", func() (bool, error) {
				var err error
				needed, err = probe()
				return needed, err
			})
			s.lastBatch += n
			if err != nil {
				s.problem = err.Error()
				break
			}
			if inspected < stageHomeBatchSize {
				break
			}
		}
		if s.lastBatch > 0 || !previous.batchRelevant || previous.problem != s.problem {
			var after *int64
			if s.hasSample {
				after = &s.free
			}
			_ = e.deps.Store.WithTx(ctx, func(tx *sql.Tx) error {
				_, err := store.AppendEvent(tx, SystemActor, "disk.pressure_batch", "service", "disk", map[string]any{
					"free_before": before, "free_after": after, "homes_removed": s.lastBatch, "problem": s.problem,
				})
				return err
			})
		}
	}
	e.recordDiskPressure(s)
}

func (e *Engine) recordDiskPressure(s diskPressureStatus) {
	e.mu.Lock()
	previous := e.diskPressure
	if s.warning || s.problem != "" {
		s.since = previous.since
		if s.since == 0 {
			s.since = e.deps.Clock().UnixMilli()
		}
	}
	e.diskPressure = s
	e.mu.Unlock()
	if previous.paused && !s.paused && e.deps.Kick != nil {
		e.deps.Kick()
	}
}

func (e *Engine) diskLowAttention() []AttentionItem {
	e.mu.Lock()
	s := e.diskPressure
	e.mu.Unlock()
	if !s.warning && s.problem == "" {
		return nil
	}
	message := "The disk is almost full"
	if s.hasSample {
		message = fmt.Sprintf("The disk is almost full: %.1f GB are free", float64(s.free)/float64(giB))
	}
	if s.paused {
		message += ". AF starts nothing new until there is room"
	}
	if s.batchRelevant {
		message += fmt.Sprintf(". AF has removed %d old work folders", s.lastBatch)
	}
	if s.problem != "" {
		message += ". AF could not look or make room: " + s.problem
	}
	return []AttentionItem{{Kind: "disk_low", Message: message, Since: s.since}}
}
