package api

import (
	"context"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// AF was updated under a hold. Lifting the hold left the build standing until somebody started it (UNIFIED-273).
func TestLiftingAHoldAfterARestartStartsTheBuild(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.approvedProject("p1")
	e.approvedProject("p2")
	ctx := context.Background()
	if _, err := e.st.HoldService(ctx, "t", "updating", []string{"p1", "p2"}, false); err != nil {
		t.Fatal(err)
	}
	e.api.ResumeAfterRestart(ctx) // the new process
	if st := e.eng.Runs().State("p1"); st != model.RunPaused {
		t.Fatalf("p1 is %s under the hold, want paused", st)
	}
	e.ok("POST", "/api/projects/p2/run/stop", nil, http.StatusOK)
	e.ok("DELETE", "/api/service/hold", nil, http.StatusOK)
	if st := e.eng.Runs().State("p1"); st != model.RunRunning {
		t.Fatalf("p1 is %s after the hold, want running", st)
	}
	if st := e.eng.Runs().State("p2"); st != model.RunStopped {
		t.Fatalf("p2 was stopped by a person and is %s", st)
	}
}
