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
		got := "not retried"
		err := (&Engine{}).effortInfra(context.Background(), store.Project{}, []model.Stage{last}, last,
			func(avoid string) error { got = avoid; return nil }, func(string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		want := avoidKey("fb-9a", "m")
		if outcome == OutcomeInfraCancel {
			want = "" // somebody stopped it: nothing was wrong with the seat
		}
		if got != want {
			t.Errorf("%s: retried avoiding %q, want %q", outcome, got, want)
		}
	}
}
