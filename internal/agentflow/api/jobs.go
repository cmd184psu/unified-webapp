package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
)

// JobRunner is the engine's a-la-carte job service.
type JobRunner interface {
	StartJob(ctx context.Context, sp engine.JobSpec) (engine.JobStatus, error)
	GetJob(ctx context.Context, id string) (engine.JobStatus, error)
	ListJobs(ctx context.Context) []engine.JobStatus
	CancelJob(ctx context.Context, id string) error
	WaitJob(ctx context.Context, id string, wait time.Duration) (engine.JobStatus, error)
}

func (a *API) registerJobs(mux muxer) {
	mux.HandleFunc("GET /api/jobs", a.listJobs)
	mux.HandleFunc("GET /api/jobs/{id}", a.getJob)
	mux.HandleFunc("POST /api/jobs", a.createJob)
	mux.HandleFunc("POST /api/jobs/{id}/cancel", a.cancelJob)
}

func (a *API) jobs() JobRunner {
	if a.deps.Jobs != nil {
		return a.deps.Jobs
	}
	if a.deps.Engine != nil {
		return a.deps.Engine
	}
	return nil
}

// createJob is POST /api/jobs: it records one a-la-carte job and returns at once; the caller reads
// GET /api/jobs/{id}?wait=SECONDS, which returns when the job finishes or the wait ends.
func (a *API) createJob(w http.ResponseWriter, r *http.Request) {
	jr := a.jobs()
	if jr == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "the engine is not configured"})
		return
	}
	var sp engine.JobSpec
	if !decodeBody(w, r, &sp, false) {
		return
	}
	st, err := jr.StartJob(r.Context(), sp)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, st)
}

func (a *API) getJob(w http.ResponseWriter, r *http.Request) {
	jr := a.jobs()
	if jr == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "the engine is not configured"})
		return
	}
	secs, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	secs = min(max(secs, 0), 600)
	st, err := jr.WaitJob(r.Context(), r.PathValue("id"), time.Duration(secs)*time.Second)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (a *API) listJobs(w http.ResponseWriter, r *http.Request) {
	jr := a.jobs()
	if jr == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "the engine is not configured"})
		return
	}
	jobs := jr.ListJobs(r.Context())
	if jobs == nil {
		jobs = []engine.JobStatus{}
	}
	writeJSON(w, http.StatusOK, jobs)
}

func (a *API) cancelJob(w http.ResponseWriter, r *http.Request) {
	jr := a.jobs()
	if jr == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "the engine is not configured"})
		return
	}
	if err := jr.CancelJob(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"id": r.PathValue("id"), "state": "cancelling"})
}
