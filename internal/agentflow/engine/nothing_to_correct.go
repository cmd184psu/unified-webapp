package engine

import (
	"context"
	"encoding/json"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Work that needs no change (UNIFIED-282). It is never failed for changing nothing: that pushes a writer into making
// something up.

// nothingToCorrect is why a correction without a change is done.
const nothingToCorrect = "nothing had to be corrected"

// mends says whether the task corrects what another one wrote, in a group of the old kind or on one branch.
func mends(t model.Task) bool { return t.Part == model.PartRepair || t.Part == model.PartMend }

// allowNoChange turns the check that fails unchanged work into one that passes. It says whether it did. Any other
// fault in the report stays.
func allowNoChange(rep *verify.VerifyReport, why string) bool {
	if rep.Pass || len(rep.Checks) != 1 || rep.Checks[0].Name != verify.CheckNoChanges {
		return false
	}
	rep.Checks[0] = verify.Check{Name: verify.CheckNoChanges, Pass: true}
	rep.Warnings = append(rep.Warnings, why)
	rep.Finalize()
	return true
}

// correctedNothing says whether a correction's check found it unchanged. The group is checked again after it. When that
// fails the same way, the group's tries are over and the planner decides (judgePass).
func correctedNothing(t model.Task, check model.Stage) bool {
	var rep verify.VerifyReport
	return mends(t) && json.Unmarshal(check.Parsed, &rep) == nil && slices.Contains(rep.Warnings, nothingToCorrect)
}

// onBuildBranch are the files that the effort's branch holds. A writer's copy can be older than that. Without the list
// only the copy counts.
func (e *Engine) onBuildBranch(ctx context.Context, c *chain) []string {
	if c.noChangesReason() == "" {
		return nil
	}
	files, err := e.deps.Git.FilesAt(ctx, c.proj.RepoPath, gitsvc.IntegrationBranch(effortName(c.eff.ID), c.eff.IntegrationBranch))
	if err != nil {
		return nil
	}
	return files
}
