package engine

import (
	"context"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// What is still to be done when every file is finished.
const (
	stepFinalCheck    = "The finished program is compared with your requirements."
	stepReleaseTests  = "All checks run on the finished program."
	stepReleaseReview = "The finished program gets its last review. After that it is merged."
	stepNext          = "The next check of the finished program is about to start."
)

// almostDone is the most a build shows before the program is merged.
const almostDone = 99

// finishingStep says what happens to a program whose files are all done, or "" while files are open.
func finishingStep(v BuildView, stages []model.Stage) string {
	for _, f := range v.Files {
		if f.State != FileDone {
			return ""
		}
	}
	running, ok := runningStage(stages)
	switch {
	case !ok:
		return stepNext
	case isAcceptance(running):
		return stepFinalCheck
	case running.Role == "verify":
		return stepReleaseTests
	case running.Role == "reviewer":
		return stepReleaseReview
	}
	return stepNext
}

// runningStage is the newest stage that runs now.
func runningStage(stages []model.Stage) (model.Stage, bool) {
	for i := len(stages) - 1; i >= 0; i-- {
		if stages[i].State == model.StageRunning {
			return stages[i], true
		}
	}
	return model.Stage{}, false
}

// buildProgress fills in what a running build shows beside its files.
func (e *Engine) buildProgress(ctx context.Context, effort int64, v *BuildView) error {
	stages, err := e.deps.Store.ListEffortStages(ctx, effort)
	if err != nil {
		return err
	}
	if why := e.gate.shutLately(e.deps.Clock()); why != "" && busyFiles(v.Files) == 0 {
		v.Waiting = busyComputer + why
	}
	if v.Step = finishingStep(*v, stages); v.Step == "" {
		return e.timeLeft(ctx, effort, v)
	}
	v.Percent = min(v.Percent, almostDone)
	if _, running := runningStage(stages); !running && v.Waiting == "" {
		v.Waiting = e.planWaitingFor(effort, nil)
	}
	return e.stageTimes(ctx, stages, v)
}
