package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// Stopping the planner of an effort that is being abandoned looks like a failure outside the work, which the planning
// loop answers with another planner. None may be left running.
func TestAnAbandonedEffortIsNotPlannedOn(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.fake.Script("planner", runner.Step{Block: true}, runner.Step{Block: true}, runner.Step{Block: true})
	f.plan()
	waitFor(t, "the planner to start", func() bool { return len(f.fake.CallsFor("planner")) == 1 })
	if err := f.eng.AbandonEffort(context.Background(), "alice", f.effort); err != nil {
		t.Fatal(err)
	}
	if got := f.status(); got != model.EffortAbandoned {
		t.Errorf("status = %s", got)
	}
	for _, st := range f.effortStages("") {
		if st.State != model.StageDone {
			t.Errorf("stage %d (%s) is still %s", st.ID, st.Role, st.State)
		}
	}
}
