package engine

import (
	"context"
	"errors"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// phaseOf says where the effort stands. hasQueue is true when it has tasks.
func (e *Engine) phaseOf(ctx context.Context, ef model.Effort, hasQueue bool) (Phase, error) {
	switch ef.Status {
	case model.EffortComplete:
		return PhaseDone, nil
	case model.EffortAbandoned:
		return PhaseStopped, nil
	case model.EffortPlanning:
		return e.planningPhase(ctx, ef.ID)
	case model.EffortDraft, model.EffortQueueDraft:
		if hasQueue {
			return e.runPhase(ctx, ef)
		}
		return e.draftPhase(ctx, ef.ID)
	case model.EffortReady:
		if !hasQueue {
			return e.turnPhase(ctx, ef.ID)
		}
	}
	return e.runPhase(ctx, ef)
}

// runPhase is for an effort that has its tasks: it is building when it is one of the project's active efforts and the project is running.
func (e *Engine) runPhase(ctx context.Context, ef model.Effort) (Phase, error) {
	active, err := e.deps.Store.ActiveEfforts(ctx, ef.Project)
	if err != nil {
		return "", err
	}
	found := false
	for _, a := range active {
		if a.ID == ef.ID {
			found = true
			break
		}
	}
	if !found {
		return PhaseQueued, nil
	}
	switch e.Runs().State(ef.Project) {
	case model.RunRunning:
		return PhaseBuilding, nil
	case model.RunPausing, model.RunPaused:
		return PhasePaused, nil
	}
	started, _, err := e.deps.Store.EffortSpan(ctx, ef.ID)
	if err != nil {
		return "", err
	}
	if started > 0 {
		return PhasePaused, nil // stopped halfway: it goes on from there when it is started again
	}
	return PhaseQueued, nil
}

// draftPhase tells an effort without requirements from one whose planning gave up.
func (e *Engine) draftPhase(ctx context.Context, effort int64) (Phase, error) {
	if _, err := e.deps.Store.GetDoc(ctx, effort, model.DocFRD, 0); errors.Is(err, store.ErrNotFound) {
		return PhaseDocuments, nil
	} else if err != nil {
		return "", err
	}
	halted, err := e.effortEvents(ctx, effort, eventPlanHalted)
	if err != nil {
		return "", err
	}
	if len(halted) > 0 {
		return PhaseStopped, nil
	}
	return PhaseDocuments, nil
}

// planningPhase looks at the questions first, then at which model has the word.
func (e *Engine) planningPhase(ctx context.Context, effort int64) (Phase, error) {
	questions, err := e.deps.Store.ListQuestions(ctx, effort)
	if err != nil {
		return "", err
	}
	for _, q := range questions {
		if q.State == store.QuestionOpen || q.State == store.QuestionRewording {
			return PhaseQuestions, nil
		}
	}
	stages, err := e.deps.Store.ListEffortStages(ctx, effort)
	if err != nil {
		return "", err
	}
	if n := len(stages); n > 0 && stages[n-1].Role == rolePlanReviewer && stages[n-1].State != model.StageDone {
		if isReading(stages[n-1]) {
			return PhaseReading, nil
		}
		return PhaseReview, nil
	}
	if len(questions) == 0 && planned(stages) == 0 {
		return PhaseReading, nil
	}
	return PhasePlanning, nil
}

// planned counts the planner's stages that ended well.
func planned(stages []model.Stage) int {
	n := 0
	for _, st := range stages {
		if st.Role == rolePlanner && st.Outcome == OutcomePass {
			n++
		}
	}
	return n
}

// planTimes fills in the time left and the last sign of life while the requirements are read and planned.
func (e *Engine) planTimes(ctx context.Context, effort int64, v *BuildView) error {
	if v.Phase == PhaseDocuments || v.Phase == PhaseQuestions {
		return nil
	}
	view, err := e.PlanView(ctx, effort)
	if err != nil {
		return err
	}
	v.Waiting = view.Waiting
	stages, err := e.deps.Store.ListEffortStages(ctx, effort)
	if err != nil {
		return err
	}
	return e.stageTimes(ctx, stages, v)
}

// stageTimes fills in who works, the time left and the last sign of life from the stage that runs now.
func (e *Engine) stageTimes(ctx context.Context, stages []model.Stage, v *BuildView) error {
	st, ok := runningStage(stages)
	if !ok {
		return nil
	}
	seats, err := e.terminalBackends(ctx)
	if err != nil {
		return err
	}
	v.Worker = &StepWorker{Stage: st.ID, Role: st.Role, Backend: st.Backend, Model: st.Model, Seat: seats[st.Backend]}
	v.LastProgress = e.pulse.since(st.ID, st.Started)
	usual, err := e.deps.Store.TypicalStage(ctx, st.Role, st.PromptRef)
	if err != nil || usual == 0 {
		return err
	}
	left := usual - e.deps.Clock().Sub(time.UnixMilli(st.Started))
	v.MinutesLeft = max(int(left.Round(time.Minute)/time.Minute), 1)
	return nil
}

// buildTimes are when the first task started, and when the finished effort's last one ended (Unix ms).
func (e *Engine) buildTimes(ctx context.Context, ef model.Effort) (started, finished int64, err error) {
	started, finished, err = e.deps.Store.EffortSpan(ctx, ef.ID)
	if ef.Status != model.EffortComplete {
		finished = 0
	}
	return started, finished, err
}
