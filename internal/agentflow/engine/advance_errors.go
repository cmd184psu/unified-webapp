// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"log"
	"sync"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

var advanceErrLog struct {
	sync.Mutex
	last string
}

// logAdvanceError writes an Advance error to the service log once per distinct
// message, so a failing pass is findable without flooding the log every tick.
func (e *Engine) logAdvanceError(err error) {
	msg := err.Error()
	advanceErrLog.Lock()
	same := advanceErrLog.last == msg
	advanceErrLog.last = msg
	advanceErrLog.Unlock()
	if !same {
		log.Printf("agentflow: advance: %s", clip(msg, 600))
	}
}

// blockFailedRelease turns an error from the final step of an effort whose
// tasks are all done into a visible blocked release with the reason. Before this
// a failing release step stalled the effort with nothing shown anywhere. The
// release resumes by itself on the next pass once the cause is gone. A busy computer is no failure.
func (e *Engine) blockFailedRelease(ctx context.Context, p store.Project, ef model.Effort, cause error) {
	if p.ReleaseBranch == "" || errors.Is(cause, errBusyComputer) {
		return
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	if err != nil {
		return
	}
	status, err := e.deps.Store.TaskStatuses(ctx, ef.ID, e.limitsFor(set))
	if err != nil || !model.AllDone(status) {
		return
	}
	_, _ = e.releaseBlocked(ctx, ef.ID, p.ReleaseBranch, "The release step failed: "+clip(cause.Error(), 300))
}

// releaseGapRepairs adds repair tasks (keys R<round>-<n>) for the gaps a release
// review found, up to the project's acceptance rounds. It reports whether tasks
// were added; false means the rounds are used up and the release stays blocked.
func (e *Engine) releaseGapRepairs(ctx context.Context, p store.Project, ef model.Effort, reviewed model.Stage, gaps []schema.Gap) (bool, error) {
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	if err != nil {
		return false, err
	}
	prior, err := e.effortEvents(ctx, ef.ID, eventReleaseGaps)
	if err != nil {
		return false, err
	}
	round := len(prior)
	if round >= set.AcceptanceRounds {
		return false, nil
	}
	if len(gaps) > maxAcceptanceGaps {
		gaps = gaps[:maxAcceptanceGaps]
	}
	defs := e.gapTasks(ctx, p, ef, "R", round+1, gaps)
	detail := map[string]any{"round": round + 1, "stage": reviewed.ID, "gaps": gaps}
	if err := e.deps.Store.AddTasks(ctx, SystemActor, ef.ID, defs, eventReleaseGaps, detail); err != nil {
		return false, err
	}
	e.changed()
	return true, nil
}
