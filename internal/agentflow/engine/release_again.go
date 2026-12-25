package engine

import (
	"context"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// notReleased starts every message about finished work that a check holds back.
const notReleased = "The work is finished, but not released: "

// releaseFault tells the owner which check holds the finished work back.
func releaseFault(st model.Stage, check mergeReport) string {
	if check.Report == nil || len(check.Report.Checks) == 0 || reportOK(*check.Report) {
		return notReleased + "its last checks could not run. " + clip(st.RawOutput, maxEntryDetail)
	}
	if first := check.Report.Checks[0]; first.Name == releaseNotChecked {
		return notReleased + "its last checks could not run. " + clip(strings.Join(first.Details, "; "), maxEntryDetail)
	}
	return notReleased + "a check fails that passes on the release branch. " + clip(failingChecks(*check.Report), maxEntryDetail)
}

// finalCheckFault tells the owner what the final check against the requirements found missing.
func finalCheckFault(st model.Stage, found schema.AcceptanceOut) string {
	if len(found.Gaps) == 0 {
		return notReleased + "the final check against the requirements gave no usable answer. " + clip(st.RawOutput, maxEntryDetail)
	}
	var problems []string
	for _, gap := range found.Gaps {
		problems = append(problems, gap.Requirement+": "+gap.Problem)
	}
	return notReleased + "the final check against the requirements found something missing. " + clip(strings.Join(problems, "; "), maxEntryDetail)
}

// CheckReleaseAgain has finished work that was held back checked anew, for when the cause is gone. It counts as a new
// start of the build.
func (e *Engine) CheckReleaseAgain(ctx context.Context, actor string, effort int64) error {
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return err
	}
	status, err := e.ReleaseStatus(ctx, effort)
	if err != nil {
		return err
	}
	if status == nil || status.State != "blocked" {
		return fmt.Errorf("no check holds this work back: %w", store.ErrConflict)
	}
	if e.runs.State(ef.Project) == model.RunRunning {
		err = e.runs.record(ctx, actor, "run.start", ef.Project, effort, model.RunRunning)
	} else {
		err = e.runs.Start(ctx, actor, ef.Project)
	}
	if err != nil {
		return err
	}
	e.Wake() // at once, not with the next tick
	return nil
}
