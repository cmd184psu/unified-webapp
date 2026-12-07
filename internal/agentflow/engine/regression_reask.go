// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// maxRegressionReasks bounds how often one attempt asks a worker to resend its
// report because the regression proof is missing.
const maxRegressionReasks = 2

// regressionMissingIn reports whether a finished worker stage owes a
// regression proof the task requires and did not give it.
func regressionMissingIn(task model.Task, st model.Stage) bool {
	if !model.RequiresGoRegression(task.Prompt, task.Acceptance, task.FilesTouched) || len(st.Parsed) == 0 {
		return false
	}
	w, err := schema.Parse[schema.WorkerOut](st.Parsed)
	return err == nil && w.Regression == nil && strings.TrimSpace(w.NoChangesReason) == ""
}

// regressionProofMissing is true when the attempt's newest worker stage left
// out a required regression proof and the re-ask budget is not used up.
func (e *Engine) regressionProofMissing(c *chain, last model.Stage) bool {
	if !regressionMissingIn(c.task, last) {
		return false
	}
	asks := 0
	for _, st := range c.stages {
		if st.Role == "worker" && st.ID != last.ID && regressionMissingIn(c.task, st) {
			asks++
		}
	}
	return asks < maxRegressionReasks
}

// reaskRegression asks the same seat to resend its report with the proof, as a
// new worker stage of the same attempt: a missing field is not a failed attempt.
func (e *Engine) reaskRegression(ctx context.Context, c *chain, last model.Stage) error {
	sp := store.StageSpec{Attempt: c.att.ID, Role: "worker", Backend: last.Backend, Model: last.Model, QueueHash: last.QueueHash}
	_, _, err := e.Submit(ctx, BackendLane(last.Backend), sp, c.payload(last.QueueHash))
	return err
}
