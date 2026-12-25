package engine

import (
	"context"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// SeatJob is the work a seat is doing now.
type SeatJob struct {
	Stage      int64  `json:"stage"`
	Project    string `json:"project"`
	Effort     int64  `json:"effort"`
	Task       string `json:"task,omitempty"`
	Name       string `json:"name,omitempty"` // the file it is about
	Role       string `json:"role"`
	For        string `json:"for,omitempty"` // the node whose build it is, empty for a build of this one
	LastOutput int64  `json:"last_output"`   // Unix ms
}

// SeatJobs is the running work of every seat, by backend.
func (e *Engine) SeatJobs(ctx context.Context) (map[string]SeatJob, error) {
	out := e.lent.all()
	if out == nil {
		out = map[string]SeatJob{}
	}
	open, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return nil, err
	}
	for _, st := range open {
		if _, seat := e.seatType(ctx, st); seat && st.Started != 0 {
			out[st.Backend] = e.jobOf(ctx, st)
		}
	}
	return out, nil
}

// ProviderJobs is the running work of every provider without terminals, by backend. Such a provider can do several jobs at once.
func (e *Engine) ProviderJobs(ctx context.Context) (map[string][]SeatJob, error) {
	open, err := e.deps.Store.OpenStages(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]SeatJob{}
	for _, st := range open {
		if _, seat := e.seatType(ctx, st); !seat && st.Started != 0 {
			out[st.Backend] = append(out[st.Backend], e.jobOf(ctx, st))
		}
	}
	return out, nil
}

// jobOf says what a running stage works on.
func (e *Engine) jobOf(ctx context.Context, st model.Stage) SeatJob {
	job := SeatJob{Stage: st.ID, Role: st.Role, Name: e.stageFile(ctx, st), LastOutput: e.pulse.since(st.ID, st.Started)}
	job.Project, job.Effort, job.Task = e.stageWhere(ctx, st)
	return job
}

// stageFile is the first file the stage's task names, empty for work that is not a task's.
func (e *Engine) stageFile(ctx context.Context, st model.Stage) string {
	if st.Attempt == 0 {
		return ""
	}
	att, err := e.deps.Store.GetAttempt(ctx, st.Attempt)
	if err != nil {
		return ""
	}
	t, err := e.deps.Store.GetTask(ctx, att.Task)
	if err != nil || len(t.FilesTouched) == 0 {
		return ""
	}
	return t.FilesTouched[0]
}
