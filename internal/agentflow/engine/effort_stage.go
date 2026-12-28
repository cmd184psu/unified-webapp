package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// avoidKey names one backend and model, for a retry that must not use the
// pair that just failed. Avoiding the whole backend, as this once did, left a
// backend serving several models (opencode's free ones) with nothing else to
// try, so the same model crashed again until the infrastructure budget ran out.
func avoidKey(backend, model string) string { return backend + "\x00" + model }

// avoidTried names every backend and model the stages of a run already used,
// for a retry after a reply that was read but wrong (a draft or queue that left
// out required strings). Avoiding only the last one let two models trade the
// task back and forth while a third was never asked.
func avoidTried(stages []model.Stage) string {
	keys := make([]string, 0, len(stages))
	for _, s := range stages {
		keys = append(keys, avoidKey(s.Backend, s.Model))
	}
	return strings.Join(keys, "\x01")
}

// repliesRead counts the stages whose reply was read (outcome pass), so a crash
// or a timeout does not use up a try that was meant for a wrong answer.
func repliesRead(stages []model.Stage) int {
	n := 0
	for _, s := range stages {
		if s.Outcome == OutcomePass {
			n++
		}
	}
	return n
}

func avoided(avoid, key string) bool {
	return avoid != "" && slices.Contains(strings.Split(avoid, "\x01"), key)
}

// pickEffortStage chooses the backend and model for a planning-loop or
// compiler stage. Candidates are walked in order (MB4); a model of
// the family another planning role used is skipped unless nothing else is
// eligible, in which case warn says so (F5). When the chosen one is busy, a free place with the
// same model is taken; without one the lane queues the stage. The string reason is empty on success.
func (e *Engine) pickEffortStage(ctx context.Context, p store.Project, role string, others map[string]Pick, avoid string) (pk Pick, warn, reason string, err error) {
	v, err := e.newView(ctx)
	if err != nil {
		return Pick{}, "", "", err
	}
	e.noteSeatWant(v, p, role)
	var reasons []string
	var fallback *Pick
	for _, c := range v.candidates(role, p.Slug) {
		pk, noHours := v.pickOf(c)
		if noHours != "" {
			reasons = append(reasons, noHours)
			continue
		}
		if avoided(avoid, avoidKey(c.Backend, pk.Model)) {
			reasons = append(reasons, "model "+c.Model+" on "+c.Backend+" just failed")
			continue
		}
		if why := skipReason(v, p, c, false); why != "" {
			reasons = append(reasons, why)
			continue
		}
		if v.down[c.Backend] {
			reasons = append(reasons, "backend "+c.Backend+" is down")
			continue
		}
		if until := restTime(v, c); !until.IsZero() {
			reasons = append(reasons, restReason(c, until, restWhy(v, c), v.snap.Settings))
			continue
		}
		if clash := v.sameFamilyAs(c, others); clash != "" {
			if fallback == nil {
				fallback = &pk
				warn = fmt.Sprintf("%s and %s are the same kind of model (%s): no other is available for %s", role, clash, c.Model, role)
			}
			continue
		}
		return e.freePlace(v, p, role, avoid, pk, others), "", "", nil
	}
	if fallback != nil {
		return e.freePlace(v, p, role, avoid, *fallback, others), warn, "", nil
	}
	return Pick{}, "", noEligible(role, reasons), nil
}

// sameFamilyAs names the role, among those already given out, that has a model of the candidate's family.
func (v *view) sameFamilyAs(c store.Candidate, others map[string]Pick) string {
	for role, o := range others {
		if v.families.Of(o.Backend, o.Model) == v.families.Of(c.Backend, c.Model) {
			return role
		}
	}
	return ""
}

// freePlace is where the stage can start now: the chosen place, or when that is busy the first free one with the
// same model. Planning takes long, so a plan goes to the next free model of the list when all of those are busy;
// every other stage waits for its choice.
func (e *Engine) freePlace(v *view, p store.Project, role, avoid string, chosen Pick, others map[string]Pick) Pick {
	if v.free[chosen.Backend] > 0 {
		return chosen
	}
	next := chosen
	for _, c := range v.candidates(role, p.Slug) {
		pk, noHours := v.pickOf(c)
		if noHours != "" || avoided(avoid, avoidKey(c.Backend, pk.Model)) || skipReason(v, p, c, true) != "" {
			continue
		}
		if e.sameModel(v, c, chosen) {
			return pk
		}
		if role == rolePlanner && samePick(next, chosen) && v.sameFamilyAs(c, others) == "" {
			next = pk
		}
	}
	return next
}

// samePick says whether two picks name the same backend and model.
func samePick(a, b Pick) bool {
	return a.Backend == b.Backend && a.Model == b.Model
}

// sameModel says whether a candidate runs the chosen model. A seat of a home has one model for good. One without a home
// is put on the role's model before it gets a job.
func (e *Engine) sameModel(v *view, c store.Candidate, chosen Pick) bool {
	if pk, _ := v.pickOf(c); pk.Model == chosen.Model {
		return true
	}
	if v.seatHome[c.Backend] != "" || v.seatHome[chosen.Backend] != "" {
		return false
	}
	a, b := v.candidateBackend(c.Backend), v.candidateBackend(chosen.Backend)
	return a != nil && b != nil && e.isSeatAPI(a.APIType) && e.isSeatAPI(b.APIType)
}

// startEffortStage submits the next stage of an effort's loop. When no backend
// is eligible it records why (PlanView.Waiting) and submits nothing; the next
// pass tries again.
func (e *Engine) startEffortStage(ctx context.Context, p store.Project, effort int64, role string, others map[string]Pick, avoid string) error {
	return e.startEffortStageRef(ctx, p, effort, role, others, avoid, "")
}

// startEffortStageRef is startEffortStage for a stage that carries a prompt
// reference, which says what the stage is for (an FRD draft, an acceptance
// check).
func (e *Engine) startEffortStageRef(ctx context.Context, p store.Project, effort int64, role string, others map[string]Pick, avoid, ref string) error {
	if h, err := e.deps.Store.ServiceHold(ctx); err != nil {
		return err
	} else if h.Active {
		return fmt.Errorf("the service is held: %s: %w", h.Reason, store.ErrConflict)
	}
	pk, warn, reason, err := e.pickEffortStage(ctx, p, role, others, avoid)
	if err == nil && reason != "" && avoid != "" {
		pk, warn, reason, err = e.pickEffortStage(ctx, p, role, others, "") // nowhere else: the same model again
	}
	if err != nil {
		return err
	}
	if reason != "" {
		e.setPlanWaiting(effort, reason)
		return nil
	}
	if warn != "" {
		if err := e.warnOnce(ctx, effort, warn); err != nil {
			return err
		}
	}
	e.setPlanWaiting(effort, "")
	_, _, err = e.Submit(ctx, BackendLane(pk.Backend),
		store.StageSpec{Effort: effort, Role: role, Backend: pk.Backend, Model: pk.Model, PromptRef: ref},
		StagePayload{Project: p.Slug, Effort: effort})
	switch {
	case errors.Is(err, errBusyComputer):
		e.setPlanWaiting(effort, busyComputer+e.Busy(ctx))
		return nil
	case errors.Is(err, errDiskPressureAdmission):
		e.setPlanWaiting(effort, err.Error())
		return nil
	}
	return err
}

// infraStep is what to do about an effort's stage that ended in an infrastructure failure. The zero value
// means wait: the loop is called again when it is time.
type infraStep struct {
	Retry bool
	// Avoid are the models a retry should not go back to while another can do the work.
	Avoid string
	// Halt is why no other try is made.
	Halt string
}

// effortInfra decides what to do about an effort stage that ended in an
// infrastructure failure (AT7): one that only waited counts nothing and is
// repeated at once; any other failure is a strike, repeated after the
// exponential backoff, and the strike that reaches max_infra_retries halts.
// stages are the failed stage's run of siblings, oldest first.
func (e *Engine) effortInfra(ctx context.Context, p store.Project, stages []model.Stage, last model.Stage) (infraStep, error) {
	failed := avoidTried(failedRun(stages))
	switch last.Outcome {
	case OutcomeInfraNoCommand:
		return infraStep{Retry: e.waitForCommand(last)}, nil
	case OutcomeInfraSeatBusy, OutcomeInfraSeatInUse:
		// No strike, but not the same seat again while another can take it.
		return infraStep{Retry: true, Avoid: failed}, nil
	case OutcomeInfraCancel, OutcomeInfraLost, OutcomeInfraRerouted, OutcomeInfraCredential, OutcomeInfraUsageTapped, OutcomeInfraRateLimit:
		return infraStep{Retry: true}, nil // a limited model rests (noteRest), so this waits for it or takes another candidate
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	if err != nil {
		return infraStep{}, err
	}
	strikes := infraRun(stages)
	if limit := set.MaxInfraRetries; limit > 0 && strikes >= limit {
		return infraStep{Halt: fmt.Sprintf("%d infrastructure failures (limit %d); last: %s on %s: %s",
			strikes, limit, last.Outcome, last.Backend, clip(last.RawOutput, maxEntryDetail))}, nil
	}
	due := time.UnixMilli(last.Finished).Add(infraBackoff(strikes - 1))
	if wait := due.Sub(e.deps.Clock()); wait > 0 {
		e.advanceAfter(last.ID, wait)
		return infraStep{}, nil
	}
	return infraStep{Retry: true, Avoid: failed}, nil
}
