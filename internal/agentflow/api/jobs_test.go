package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

type fakeJobs struct{ got engine.JobSpec }

func (f *fakeJobs) StartJob(_ context.Context, sp engine.JobSpec) (engine.JobStatus, error) {
	f.got = sp
	return engine.JobStatus{ID: "j1", State: "running", Project: sp.Project}, nil
}
func (f *fakeJobs) GetJob(_ context.Context, id string) (engine.JobStatus, error) {
	if id != "j1" {
		return engine.JobStatus{}, store.ErrNotFound
	}
	return engine.JobStatus{ID: "j1", State: "done", Summary: "did it"}, nil
}
func (f *fakeJobs) CancelJob(_ context.Context, id string) error {
	if id != "j1" {
		return store.ErrConflict
	}
	return nil
}
func (f *fakeJobs) ListJobs(context.Context) []engine.JobStatus {
	return []engine.JobStatus{{ID: "j1", State: "done"}}
}
func (f *fakeJobs) WaitJob(_ context.Context, id string, _ time.Duration) (engine.JobStatus, error) {
	return f.GetJob(context.Background(), id)
}

func TestJobsAPIStartsReadsAndWaits(t *testing.T) {
	e := newEnv(t, envOpt{})
	fj := &fakeJobs{}
	e.api.deps.Jobs = fj
	raw := e.ok("POST", "/api/jobs", map[string]any{
		"project": "p", "prompt": "do x", "backend": "fb-1", "model": "deepseek", "kind": "model", "queue": true,
	}, http.StatusAccepted)
	if st := decode[engine.JobStatus](t, raw); st.ID != "j1" || st.State != "running" {
		t.Fatalf("start = %+v", st)
	}
	if !fj.got.Queue {
		t.Fatalf("the queue flag was dropped: %+v", fj.got)
	}
	if fj.got.Backend != "fb-1" || fj.got.Model != "deepseek" || fj.got.Prompt != "do x" {
		t.Fatalf("spec = %+v", fj.got)
	}
	if st := decode[engine.JobStatus](t, e.ok("GET", "/api/jobs/j1?wait=5", nil, http.StatusOK)); st.State != "done" || st.Summary != "did it" {
		t.Fatalf("get = %+v", st)
	}
	if list := decode[[]engine.JobStatus](t, e.ok("GET", "/api/jobs", nil, http.StatusOK)); len(list) != 1 {
		t.Fatalf("list = %+v", list)
	}
	e.ok("GET", "/api/jobs/nope", nil, http.StatusNotFound)
	e.ok("POST", "/api/jobs/j1/cancel", nil, http.StatusAccepted)
	e.ok("POST", "/api/jobs/zz/cancel", nil, http.StatusConflict)
}

type slowJobs struct{ fakeJobs }

func (f *slowJobs) WaitJob(ctx context.Context, id string, d time.Duration) (engine.JobStatus, error) {
	time.Sleep(300 * time.Millisecond)
	return f.GetJob(ctx, id)
}

func TestJobWaitIsNotCutOffByTheReadDeadline(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.api.deps.Jobs = &slowJobs{}
	if err := e.st.UpdateSettings(context.Background(), "test", map[string]string{"api_read_timeout_ms": "100"}); err != nil {
		t.Fatal(err)
	}
	if st := decode[engine.JobStatus](t, e.ok("GET", "/api/jobs/j1?wait=5", nil, http.StatusOK)); st.State != "done" {
		t.Fatalf("get = %+v", st)
	}
}

type nilListJobs struct{ fakeJobs }

func (n *nilListJobs) ListJobs(context.Context) []engine.JobStatus { return nil }

func TestJobsAPIEmptyListReturnsArray(t *testing.T) {
	mux := http.NewServeMux()
	New(Deps{Jobs: &nilListJobs{}}).Register(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Fatalf("expected [] got %s", rec.Body.String())
	}
}
