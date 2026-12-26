package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// approvedProject creates a project with one approved task, so it can be run;
// it returns the effort's id.
func (e *env) approvedProject(slug string) int64 {
	e.t.Helper()
	ctx := context.Background()
	e.addProject(slug)
	ef := decode[EffortView](e.t, e.ok("POST", "/api/projects/"+slug+"/efforts", map[string]any{"title": "x"}, http.StatusCreated))
	defs := []model.TaskDef{{Key: "T1", Phase: "P1", Title: "t", Prompt: "do", Acceptance: []string{"ok"}}}
	q, err := e.st.SaveQueue(ctx, "t", ef.ID, defs)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		e.t.Fatal(err)
	}
	return ef.ID
}

// AF-10: a hold pauses the running projects, a run/start is refused with its
// reason while it is set, and lifting it starts again exactly those projects.
func TestAF10_HoldPausesAndLiftsExactlyThePausedProjects(t *testing.T) {
	e := newEnv(t, envOpt{})
	ctx := context.Background()
	for _, slug := range []string{"p1", "p2", "p3"} {
		e.approvedProject(slug)
	}
	e.ok("POST", "/api/projects/p1/run/start", nil, http.StatusOK)
	e.ok("POST", "/api/projects/p2/run/start", nil, http.StatusOK)

	h := decode[HoldView](t, e.ok("POST", "/api/service/hold", map[string]any{"reason": "trying something"}, http.StatusOK))
	if !h.Active || h.Reason != "trying something" || strings.Join(h.Paused, ",") != "p1,p2" {
		t.Fatalf("hold = %+v", h)
	}
	for _, slug := range []string{"p1", "p2"} {
		if st := e.eng.Runs().State(slug); st != model.RunPaused {
			t.Fatalf("%s is %s while held, want paused", slug, st)
		}
	}
	// A run/start names the hold's reason and conflicts.
	code, body := e.call(nil, "POST", "/api/projects/p3/run/start", nil)
	if code != http.StatusConflict || !strings.Contains(string(body), "trying something") {
		t.Fatalf("run/start while held = %d %s", code, body)
	}
	// A second hold keeps the projects it paused and updates the reason.
	if again := decode[HoldView](t, e.ok("POST", "/api/service/hold", map[string]any{"reason": "still trying"}, http.StatusOK)); strings.Join(again.Paused, ",") != "p1,p2" {
		t.Fatalf("placing the hold again = %+v", again)
	}
	if got := decode[HoldView](t, e.ok("GET", "/api/service/hold", nil, http.StatusOK)); !got.Active || got.OpenStages != 0 {
		t.Fatalf("GET hold = %+v", got)
	}
	// One item in the attention list, not one per project.
	items, err := e.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	held := 0
	for _, it := range items {
		if it.Kind == "service_hold" {
			held++
			if !strings.Contains(it.Message, "still trying") || it.Project != "" {
				t.Fatalf("hold item = %+v", it)
			}
		}
	}
	if held != 1 {
		t.Fatalf("attention has %d hold items: %+v", held, items)
	}
	// Lifting starts p1 and p2 again and leaves p3 alone.
	if v := decode[HoldView](t, e.ok("DELETE", "/api/service/hold", nil, http.StatusOK)); v.Active || v.Reason != "" {
		t.Fatalf("after lifting: %+v", v)
	}
	for _, slug := range []string{"p1", "p2"} {
		if st := e.eng.Runs().State(slug); st != model.RunRunning {
			t.Fatalf("%s is %s after lifting the hold, want running", slug, st)
		}
	}
	if st := e.eng.Runs().State("p3"); st != model.RunStopped {
		t.Fatalf("p3 is %s after lifting the hold, want stopped", st)
	}
	// a request without a reason is refused
	e.field("POST", "/api/service/hold", map[string]any{}, "reason")
}

// AF-10: an operator pause or stop during a hold wins over the hold: lifting
// the hold starts again only the projects the hold paused and the operator
// did not take over.
func TestAF10_LiftHoldDoesNotResumeOperatorPausedProject(t *testing.T) {
	e := newEnv(t, envOpt{})
	for _, slug := range []string{"p1", "p2", "p3"} {
		e.approvedProject(slug)
	}
	for _, slug := range []string{"p1", "p2", "p3"} {
		e.ok("POST", "/api/projects/"+slug+"/run/start", nil, http.StatusOK)
	}
	h := decode[HoldView](t, e.ok("POST", "/api/service/hold", map[string]any{"reason": "trying something"}, http.StatusOK))
	if strings.Join(h.Paused, ",") != "p1,p2,p3" {
		t.Fatalf("hold = %+v", h)
	}
	// The operator pauses p2 and stops p3 while the hold is active.
	e.ok("POST", "/api/projects/p2/run/pause", nil, http.StatusOK)
	e.ok("POST", "/api/projects/p3/run/stop", nil, http.StatusOK)
	if st := e.eng.Runs().State("p2"); st != model.RunPaused {
		t.Fatalf("p2 is %s after the operator pause, want paused", st)
	}
	if st := e.eng.Runs().State("p3"); st != model.RunStopped {
		t.Fatalf("p3 is %s after the operator stop, want stopped", st)
	}
	// Lifting the hold resumes p1 only.
	e.ok("DELETE", "/api/service/hold", nil, http.StatusOK)
	if st := e.eng.Runs().State("p1"); st != model.RunRunning {
		t.Fatalf("p1 is %s after lifting the hold, want running", st)
	}
	if st := e.eng.Runs().State("p2"); st != model.RunPaused {
		t.Fatalf("p2 is %s after lifting the hold, want paused", st)
	}
	if st := e.eng.Runs().State("p3"); st != model.RunStopped {
		t.Fatalf("p3 is %s after lifting the hold, want stopped", st)
	}
}
