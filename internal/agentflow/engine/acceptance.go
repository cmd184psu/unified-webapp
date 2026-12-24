package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The acceptance check (H31). Each task is reviewed alone, so a requirement
// that cuts across tasks (where the arithmetic is done, how every error is
// reported) can be missed by every review and still fail the whole. When the
// last task has passed, a reviewer reads the merged result against the
// approved FRD, requirement by requirement. A gap it finds becomes a follow-up
// task in the same queue, which goes through the usual worker, verify and
// review; when those pass, the check runs again. acceptance_rounds bounds the
// rounds, and the check can never keep an effort from completing: a check that
// cannot run, or gaps left after the last round, are recorded and the effort
// completes.

const (
	acceptanceRef          = "acceptance"
	acceptancePhase        = "acceptance" // the phase of a gap's follow-up task
	eventAcceptanceFound   = "acceptance.found"
	eventAcceptancePassed  = "acceptance.passed"
	eventAcceptanceLeft    = "acceptance.gaps_left"
	eventAcceptanceSkipped = "acceptance.skipped"
	maxAcceptanceGaps      = 6
	// acceptanceStrikes is how many failed runs in a row end the check: it
	// is a safety net, so it gives up sooner than a task does.
	acceptanceStrikes = 2
)

// isAcceptance reports whether st is an acceptance check: a stage of an effort, not of an attempt.
func isAcceptance(st model.Stage) bool {
	return st.Attempt == 0 && st.PromptRef == acceptanceRef
}

// parseAcceptance is parseFinal for an acceptance check.
func parseAcceptance(final string) (json.RawMessage, string, error) {
	raw, err := schema.ExtractFinal(final)
	if err != nil {
		return nil, "", err
	}
	if _, err := schema.Parse[schema.AcceptanceOut](raw); err != nil {
		converted, convErr := acceptanceFromReview(raw)
		if convErr != nil {
			return nil, "", err
		}
		return converted, OutcomePass, nil
	}
	return raw, OutcomePass, nil
}

// acceptancePrompt is the prompt of an acceptance check: the approved FRD.
func (e *Engine) acceptancePrompt(ctx context.Context, st model.Stage) (string, error) {
	text, err := prompts.Load(acceptanceRef)
	if err != nil {
		return "", err
	}
	standards, err := e.houseRules(ctx, nil, false)
	if err != nil {
		return "", err
	}
	frd := "null"
	if d, err := e.deps.Store.GetDoc(ctx, st.Effort, model.DocFRD, 0); err == nil {
		frd = compactJSON(d.JSON)
	}
	rep, ok, err := e.mergedHeadReport(ctx, st.Effort)
	if err != nil {
		return "", err
	}
	text = strings.ReplaceAll(text, "{{STANDARDS}}", standards)
	text = strings.ReplaceAll(text, "{{ENGINE_CHECKS}}", engineChecksSection(rep, ok))
	return strings.ReplaceAll(text, "{{FRD_JSON}}", frd), nil
}

// acceptance runs the check for an effort whose tasks are all done. It reports
// whether the effort may complete now; false means a check is running or
// follow-up tasks were added. Code looks first for planned tests that are missing;
// only then is a model asked.
func (e *Engine) acceptance(ctx context.Context, proj store.Project, ef model.Effort) (bool, error) {
	set, err := e.deps.Store.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return false, err
	}
	if set.AcceptanceRounds == 0 || e.deps.Git == nil {
		return true, nil
	}
	if _, ok, err := e.effortFRD(ctx, ef.ID); err != nil || !ok {
		return true, err
	}
	found, err := e.effortEvents(ctx, ef.ID, eventAcceptanceFound)
	if err != nil {
		return false, err
	}
	check := finalCheck{proj: proj, ef: ef, round: len(found), limit: set.AcceptanceRounds}
	if over, err := e.finalCheckOver(ctx, check); err != nil || over {
		return over, err
	}
	stages, err := e.finalCheckStages(ctx, ef.ID)
	if err != nil {
		return false, err
	}
	if len(stages) == 0 {
		return false, e.startFinalCheck(ctx, check)
	}
	last := stages[len(stages)-1]
	switch {
	case last.State != model.StageDone:
		return false, nil // in flight
	case IsInfra(last.Outcome):
		return e.finalCheckFailed(ctx, check, stages)
	case last.Outcome != OutcomePass:
		return e.skipFinalCheck(ctx, ef.ID, "the check ended "+last.Outcome)
	}
	return e.afterFinalCheck(ctx, check, last)
}

// finalCheck is one effort's check of the finished work: how many rounds found gaps, and how many may.
type finalCheck struct {
	proj         store.Project
	ef           model.Effort
	round, limit int
}

// finalCheckOver says whether the check has already ended, one way or another.
func (e *Engine) finalCheckOver(ctx context.Context, c finalCheck) (bool, error) {
	for _, a := range []string{eventAcceptancePassed, eventAcceptanceLeft, eventAcceptanceSkipped} {
		// Gaps left when the limit was reached are open again once the limit is raised.
		if a == eventAcceptanceLeft && c.round < c.limit {
			continue
		}
		evs, err := e.effortEvents(ctx, c.ef.ID, a)
		if err != nil {
			return false, err
		}
		if len(evs) == 0 {
			continue
		}
		if a == eventAcceptanceSkipped {
			return e.skipHolds(ctx, evs[len(evs)-1])
		}
		return true, nil
	}
	return false, nil
}

// finalCheckStages are the check's stages since the last round that found gaps or was left out, oldest first.
func (e *Engine) finalCheckStages(ctx context.Context, effort int64) ([]model.Stage, error) {
	floor, err := e.eventFloor(ctx, effort, eventAcceptanceFound)
	if err != nil {
		return nil, err
	}
	skipped, err := e.eventFloor(ctx, effort, eventAcceptanceSkipped)
	if err != nil {
		return nil, err
	}
	floor = max(floor, skipped)
	all, err := e.deps.Store.ListEffortStages(ctx, effort)
	if err != nil {
		return nil, err
	}
	var stages []model.Stage
	for _, st := range all {
		if isAcceptance(st) && st.ID > floor {
			stages = append(stages, st)
		}
	}
	return stages, nil
}

// startFinalCheck turns planned tests that are missing into tasks, and asks a model when there are none.
func (e *Engine) startFinalCheck(ctx context.Context, c finalCheck) error {
	if c.round < c.limit {
		gaps, err := e.missingTestGaps(ctx, c.proj, c.ef.ID)
		if err != nil {
			return err
		}
		if len(gaps) > 0 {
			after, err := e.eventFloor(ctx, c.ef.ID, eventAcceptanceFound)
			if err != nil {
				return err
			}
			return e.addGapTasks(ctx, c, gaps, map[string]any{"after_stage": after, "by": "code"})
		}
	}
	return e.askFinalCheck(ctx, c, "")
}

// askFinalCheck starts the model's part. It is the plan reviewer's job until code can do it (F12); a
// project without a plan reviewer leaves it to its work reviewer.
func (e *Engine) askFinalCheck(ctx context.Context, c finalCheck, avoid string) error {
	v, err := e.newView(ctx)
	if err != nil {
		return err
	}
	role := "reviewer"
	if len(v.candidates(rolePlanReviewer, c.proj.Slug)) > 0 {
		role = rolePlanReviewer
	}
	return e.startEffortStageRef(ctx, c.proj, c.ef.ID, role, nil, avoid, acceptanceRef)
}

// skipFinalCheck leaves the check out and tells the owner so. Starting the build again makes it after all.
func (e *Engine) skipFinalCheck(ctx context.Context, effort int64, reason string) (bool, error) {
	last, err := e.maxStageID(ctx, effort)
	if err != nil {
		return false, err
	}
	if err := e.warnOnce(ctx, effort, "The final check of the finished work was not made: "+reason+". Start the build again to have it made."); err != nil {
		return false, err
	}
	return true, e.noteEffort(ctx, SystemActor, eventAcceptanceSkipped, effort, map[string]any{"reason": reason, "after_stage": last})
}

// skipHolds says whether a check that was left out stays left out: until the build is started again.
func (e *Engine) skipHolds(ctx context.Context, skip store.Event) (bool, error) {
	effort, err := strconv.ParseInt(skip.SubjectID, 10, 64)
	if err != nil {
		return false, err
	}
	run, err := e.deps.Store.LatestEffortEvent(ctx, effort, "run.start")
	return run.ID < skip.ID, err
}

// finalCheckFailed repeats a check that could not run, and gives the check up after a few such runs. An
// account that is used up is waited for.
func (e *Engine) finalCheckFailed(ctx context.Context, c finalCheck, stages []model.Stage) (bool, error) {
	last := stages[len(stages)-1]
	if infraRun(stages) >= acceptanceStrikes {
		return e.skipFinalCheck(ctx, c.ef.ID, "the check could not run: "+last.Outcome+" on "+last.Backend)
	}
	step, err := e.effortInfra(ctx, c.proj, stages, last)
	switch {
	case err != nil:
		return false, err
	case step.Halt != "":
		return e.skipFinalCheck(ctx, c.ef.ID, "the check could not run: "+step.Halt)
	case step.Retry:
		return false, e.askFinalCheck(ctx, c, step.Avoid)
	}
	return false, nil
}

// afterFinalCheck acts on the model's answer: the effort completes, or the gaps become tasks.
func (e *Engine) afterFinalCheck(ctx context.Context, c finalCheck, last model.Stage) (bool, error) {
	out, err := schema.Parse[schema.AcceptanceOut](last.Parsed)
	if err != nil {
		return e.skipFinalCheck(ctx, c.ef.ID, err.Error())
	}
	gaps := out.Gaps
	detail := map[string]any{"round": c.round + 1, "stage": last.ID}
	if out.Verdict != "pass" && len(gaps) > 0 {
		rep, ok, err := e.mergedHeadReport(ctx, c.ef.ID)
		if err != nil {
			return false, err
		}
		var covered []schema.Gap
		if gaps, covered = dropCoveredGaps(gaps, rep, ok); len(covered) > 0 {
			detail["covered_by_verify"] = covered
		}
	}
	if out.Verdict == "pass" || len(gaps) == 0 {
		detail["summary"] = out.Summary
		return true, e.noteEffort(ctx, SystemActor, eventAcceptancePassed, c.ef.ID, detail)
	}
	gaps = gaps[:min(len(gaps), maxAcceptanceGaps)]
	if c.round >= c.limit {
		msg := fmt.Sprintf("the finished work still has %d gap(s) against the FRD after %d round(s) of the acceptance check: %s", len(gaps), c.round, gapSummary(gaps))
		if err := e.warnOnce(ctx, c.ef.ID, msg); err != nil {
			return false, err
		}
		detail["gaps"] = gaps
		return true, e.noteEffort(ctx, SystemActor, eventAcceptanceLeft, c.ef.ID, detail)
	}
	detail["after_stage"] = last.ID
	return false, e.addGapTasks(ctx, c, gaps, detail)
}

// addGapTasks adds one task for each gap to the effort's queue.
func (e *Engine) addGapTasks(ctx context.Context, c finalCheck, gaps []schema.Gap, detail map[string]any) error {
	detail["round"], detail["gaps"] = c.round+1, gaps
	defs := followUpTasks(c.round+1, gaps)
	if err := e.deps.Store.AddTasks(ctx, SystemActor, c.ef.ID, e.AutoRiskTasks(ctx, defs), eventAcceptanceFound, detail); err != nil {
		return err
	}
	e.changed()
	return nil
}

func gapSummary(gaps []schema.Gap) string {
	parts := make([]string, len(gaps))
	for i, g := range gaps {
		parts[i] = g.Requirement + ": " + g.Problem
	}
	return strings.Join(parts, "; ")
}

// followUpTasks turns the gaps of one round into tasks, one after another so
// that two fixes never edit the same file in parallel. The criterion names the
// requirement, so the worker and the reviewer are shown its exact wording.
func followUpTasks(round int, gaps []schema.Gap) []model.TaskDef {
	return followUpTasksKeyed("A", round, gaps)
}

// followUpTasksKeyed is followUpTasks with the key prefix chosen by the caller:
// A for acceptance gaps, R for release-review gaps.
func followUpTasksKeyed(prefix string, round int, gaps []schema.Gap) []model.TaskDef {
	defs := make([]model.TaskDef, len(gaps))
	for i, g := range gaps {
		d := model.TaskDef{
			Key:   fmt.Sprintf("%s%d-%d", prefix, round, i+1),
			Phase: acceptancePhase,
			Title: "Close gap in " + g.Requirement + ": " + clip(g.Problem, 80),
			Prompt: fmt.Sprintf("A check of the finished work against the approved requirements found a gap. Close it, and change nothing else: every other task is done and passed.\n\nRequirement: %s\n\nWhat is wrong: %s\n\nEvidence: %s\n\nWhat to change: %s\n\n"+
				"Note: repairs add the asked behaviour only and remove rather than add variants, and wording gaps remove or rename. The follow-up text forbids variants.\n\n"+
				"The engine builds, vets, formats-checks and tests the result itself after you finish; do not stop or ask for input because you cannot run those commands. If the files already meet the requirement, change nothing and say why in no_changes_reason.\n",
				g.Requirement, g.Problem, g.Evidence, g.Fix),
			Acceptance: []string{g.Requirement + ": the gap is closed: " + g.Problem},
		}
		for _, f := range g.Files {
			if f = strings.TrimPrefix(strings.TrimSpace(f), "./"); f != "" && !strings.HasPrefix(f, "/") {
				d.FilesTouched = append(d.FilesTouched, f)
			}
		}
		if i > 0 {
			d.DependsOn = []string{defs[i-1].Key}
		}
		defs[i] = d
	}
	return defs
}

// waitedOutcomes end a stage that only waited: for an account, a seat, or a restart of AF.
var waitedOutcomes = []string{
	OutcomeInfraRateLimit, OutcomeInfraUsageTapped, OutcomeInfraCredential, OutcomeInfraSeatBusy, OutcomeInfraSeatInUse,
	OutcomeInfraCancel, OutcomeInfraLost, OutcomeInfraRerouted,
}

// infraRun counts the infrastructure failures that end the run of stages, without the ones that only waited.
func infraRun(stages []model.Stage) int {
	n := 0
	for i := len(stages) - 1; i >= 0 && IsInfra(stages[i].Outcome); i-- {
		if !slices.Contains(waitedOutcomes, stages[i].Outcome) {
			n++
		}
	}
	return n
}
