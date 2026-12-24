package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A planning stage turned away by a busy seat was handed straight back to it.
func TestBusyPlanningStageIsRetriedAwayFromThatSeat(t *testing.T) {
	for _, outcome := range []string{OutcomeInfraSeatBusy, OutcomeInfraSeatInUse, OutcomeInfraCancel} {
		last := model.Stage{Role: "plan_reviewer", Backend: "fb-9a", Model: "m", Outcome: outcome}
		step, err := (&Engine{}).effortInfra(context.Background(), store.Project{}, []model.Stage{last}, last)
		if err != nil {
			t.Fatal(err)
		}
		want := avoidKey("fb-9a", "m")
		if outcome == OutcomeInfraCancel {
			want = "" // somebody stopped it: nothing was wrong with the seat
		}
		if !step.Retry || step.Avoid != want {
			t.Errorf("%s: step = %+v, want a retry avoiding %q", outcome, step, want)
		}
	}
}
