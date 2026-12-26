package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// H25: a service restart waits for the running stages to end and only then ends
// the process; cancelling it leaves the process alone and a second request is
// refused while one is waiting.
func TestH25_RestartWaitsForOpenStagesThenEndsTheProcess(t *testing.T) {
	restartPoll = 20 * time.Millisecond
	t.Cleanup(resetRestartPoll)
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "x"}, http.StatusCreated))
	st, err := e.st.CreateStage(context.Background(), store.StageSpec{Effort: ef.ID, Role: "planner", Backend: "b", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	v := decode[RestartView](t, e.ok("POST", "/api/service/restart", nil, http.StatusAccepted))
	if v.State != "draining" || v.OpenStages != 1 {
		t.Fatalf("view = %+v", v)
	}
	e.ok("POST", "/api/service/restart", nil, http.StatusConflict)
	time.Sleep(200 * time.Millisecond)
	if n := e.terminated.Load(); n != 0 {
		t.Fatalf("the process was ended %d times while a stage was open", n)
	}
	// cancelling lets the work go on; nothing ends the process
	e.ok("DELETE", "/api/service/restart", nil, http.StatusOK)
	if v := decode[RestartView](t, e.ok("GET", "/api/service/restart", nil, http.StatusOK)); v.State != "idle" {
		t.Fatalf("after cancelling: %+v", v)
	}
	// a new request, then the stage ends: the process is ended once
	e.ok("POST", "/api/service/restart", nil, http.StatusAccepted)
	if err := e.st.FinishStage(context.Background(), st.ID, "pass", "", nil); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); e.terminated.Load() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the restart never ended the process after the stage ended")
		}
	}
	if n := e.terminated.Load(); n != 1 {
		t.Fatalf("terminated %d times", n)
	}
}

// H25: the projects a restart paused are started again by the next process,
// once: the request leaves a service.restart event and the resume answers it
// with service.restarted, after which another boot does nothing.
func TestH25_ResumeAfterRestartAnswersTheRequestOnce(t *testing.T) {
	e := newEnv(t, envOpt{})
	ctx := context.Background()
	last := func() string {
		evs, err := e.st.ListEvents(ctx, "service", "restart", 100)
		if err != nil || len(evs) == 0 {
			return ""
		}
		return evs[len(evs)-1].Action
	}
	e.api.ResumeAfterRestart(ctx)
	if got := last(); got != "" {
		t.Fatalf("a boot with no restart request wrote %q", got)
	}
	// a project that cannot start (no such project) is skipped, not fatal
	if err := e.api.noteService(ctx, "service.restart", []string{"gone"}); err != nil {
		t.Fatal(err)
	}
	e.api.ResumeAfterRestart(ctx)
	if got := last(); got != "service.restarted" {
		t.Fatalf("last event = %q, want service.restarted", got)
	}
	e.api.ResumeAfterRestart(ctx)
	if evs, _ := e.st.ListEvents(ctx, "service", "restart", 100); len(evs) != 2 {
		t.Fatalf("a second boot wrote more events: %d", len(evs))
	}
}

// drainEnv is a service with a running project p1 and a step that is still open.
func drainEnv(t *testing.T) (*env, model.Stage) {
	t.Helper()
	restartPoll = 20 * time.Millisecond
	t.Cleanup(resetRestartPoll)
	e := newEnv(t, envOpt{})
	eff := e.approvedProject("p1")
	e.ok("POST", "/api/projects/p1/run/start", nil, http.StatusOK)
	st, err := e.st.CreateStage(context.Background(), store.StageSpec{Effort: eff, Role: "planner", Backend: "b", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	return e, st
}

func resetRestartPoll() { restartPoll = 2 * time.Second }

func (e *env) waitForTheEnd() {
	e.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); e.terminated.Load() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			e.t.Fatal("the process never ended")
		}
	}
}

func (e *env) hold() HoldView {
	e.t.Helper()
	return decode[HoldView](e.t, e.ok("GET", "/api/service/hold", nil, http.StatusOK))
}

// Nothing new starts anywhere while a restart waits, planning included. The next process lifts that hold by itself and
// goes on with the projects that were running.
func TestNothingStartsWhileARestartWaits(t *testing.T) {
	e, st := drainEnv(t)
	ctx := context.Background()
	e.approvedProject("p2")
	e.ok("POST", "/api/service/restart", nil, http.StatusAccepted)
	if h := e.hold(); !h.Active || !h.Restart || strings.Join(h.Paused, ",") != "p1" {
		t.Fatalf("hold = %+v, want one for the restart", h)
	}
	e.ok("POST", "/api/projects/p2/run/start", nil, http.StatusConflict)
	items, err := e.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Kind == "service_hold" {
			t.Errorf("a restart is announced as a hold: %+v", item)
		}
	}
	if err := e.st.FinishStage(ctx, st.ID, "pass", "", nil); err != nil {
		t.Fatal(err)
	}
	e.waitForTheEnd()
	if !e.hold().Active {
		t.Error("the hold ended before the process did: new work can start in between")
	}
	e.api.ResumeAfterRestart(ctx)
	if h := e.hold(); h.Active {
		t.Errorf("the next process is still held: %+v", h)
	}
	if got := e.eng.Runs().State("p1"); got != model.RunRunning {
		t.Errorf("p1 is %s after the restart, want running", got)
	}
}

// Changing one's mind about a restart lifts its hold and starts the projects again.
func TestARestartThatIsCalledOffLetsWorkGoOn(t *testing.T) {
	for _, path := range []string{"/api/service/restart", "/api/service/hold"} {
		e, _ := drainEnv(t)
		e.ok("POST", "/api/service/restart", nil, http.StatusAccepted)
		e.ok("DELETE", path, nil, http.StatusOK)
		if v := decode[RestartView](t, e.ok("GET", "/api/service/restart", nil, http.StatusOK)); v.State != "idle" || e.hold().Active {
			t.Errorf("%s: restart %s, held %v", path, v.State, e.hold().Active)
		}
		if got := e.eng.Runs().State("p1"); got != model.RunRunning {
			t.Errorf("%s: p1 is %s, want running", path, got)
		}
		if n := e.terminated.Load(); n != 0 {
			t.Errorf("%s: the process was ended %d times", path, n)
		}
	}
}

// Projects that a restart stopped, and those it leaves alone.
func TestWhatRunsAgainAfterARestart(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		ask  map[string]any
		want string
	}{
		"running work is stopped":     {map[string]any{"cancel_running": true}, model.RunRunning},
		"nothing is to run afterward": {map[string]any{"resume": false}, model.RunPaused},
	} {
		e, st := drainEnv(t)
		e.ok("POST", "/api/service/restart", c.ask, http.StatusAccepted)
		if err := e.st.FinishStage(ctx, st.ID, "pass", "", nil); err != nil && c.ask["cancel_running"] == nil {
			t.Fatal(err)
		}
		e.waitForTheEnd()
		e.api.ResumeAfterRestart(ctx)
		if got := e.eng.Runs().State("p1"); got != c.want || e.hold().Active {
			t.Errorf("%s: p1 is %s, held %v, want %s", name, got, e.hold().Active, c.want)
		}
	}
}

// A hold that the owner placed is the owner's: a restart leaves it on.
func TestAHoldOfTheOwnerOutlivesARestart(t *testing.T) {
	e, st := drainEnv(t)
	ctx := context.Background()
	e.ok("POST", "/api/service/hold", map[string]any{"reason": "trying something"}, http.StatusOK)
	e.ok("POST", "/api/service/restart", nil, http.StatusAccepted)
	if err := e.st.FinishStage(ctx, st.ID, "pass", "", nil); err != nil {
		t.Fatal(err)
	}
	e.waitForTheEnd()
	e.api.ResumeAfterRestart(ctx)
	if h := e.hold(); !h.Active || h.Reason != "trying something" {
		t.Errorf("hold after the restart = %+v", h)
	}
	if got := e.eng.Runs().State("p1"); got == model.RunRunning {
		t.Error("p1 runs although the owner holds the service")
	}
}
