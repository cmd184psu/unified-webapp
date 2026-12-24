// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

const eventReviewWaived = "review.waived"

// reviewRepairsFailed counts the task's earlier attempts that failed on a review
// repair (their fingerprint starts with r:).
func (e *Engine) reviewRepairsFailed(ctx context.Context, c *chain) (int, error) {
	atts, err := e.deps.Store.ListAttempts(ctx, c.task.ID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range atts {
		if a.ID != c.att.ID && a.Outcome == model.OutcomeFailed && strings.HasPrefix(a.Fingerprint, "r:") {
			n++
		}
	}
	return n, nil
}

// waiveReviewRepair settles a task that keeps failing review while its verify
// passes. Once the task has failed review_repair_limit attempts that way, the
// next repair verdict is recorded as follow-up findings (an event, a progress
// note) and the task goes on to commit and merge as if the review had passed.
// A repair verdict whose verify did not pass is never waived. It reports whether
// the attempt moved on.
func (e *Engine) waiveReviewRepair(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	set, err := e.deps.Store.EffectiveSettings(ctx, c.proj.Slug)
	if err != nil {
		return false, err
	}
	if set.ReviewRepairLimit <= 0 || !c.verifyPassedBefore(last) {
		return false, nil
	}
	prior, err := e.reviewRepairsFailed(ctx, c)
	if err != nil {
		return false, err
	}
	if prior < set.ReviewRepairLimit {
		return false, nil
	}
	out, perr := schema.Parse[schema.ReviewOut](last.Parsed)
	var found []string
	if perr == nil {
		for _, is := range out.Issues {
			found = append(found, strings.TrimSpace(is.File+": "+is.Description))
		}
	}
	summary := fmt.Sprintf("review waived after %d repairs with verify passing; findings kept as follow-ups: %s", prior, clip(strings.Join(found, " | "), 1200))
	if err := e.deps.Store.AppendProgress(ctx, c.task.ID, c.att.ID, summary); err != nil {
		return false, err
	}
	if err := e.noteEffort(ctx, SystemActor, eventReviewWaived, c.eff.ID, map[string]any{
		"task": c.task.Key, "attempt": c.att.N, "repairs": prior, "findings": found, "stage": last.ID,
	}); err != nil {
		return false, err
	}
	_, err = e.proceedAfterReview(ctx, c, last)
	return true, err
}

// verifyPassedBefore reports whether the newest verify stage before s passed.
func (c *chain) verifyPassedBefore(s model.Stage) bool {
	for i := len(c.stages) - 1; i >= 0; i-- {
		st := c.stages[i]
		if st.ID < s.ID && st.Role == "verify" {
			return st.Outcome == OutcomePass
		}
	}
	return false
}
