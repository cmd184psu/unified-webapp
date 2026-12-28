package engine

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// A restart that cuts off a review is not somebody cancelling it: the stage ends infra:lost, so the review
// is repeated and the finished work is kept (UNIFIED: every deploy sent checked work back to a worker).
func TestARestartRepeatsTheReviewAndKeepsTheWork(t *testing.T) {
	h := newStageHarness(t)
	h.fake.Script("reviewer", runner.Step{Block: true})
	f := h.attemptStage("alpha", "reviewer")
	h.submitFixture(f)
	waitFor(t, "runner call", func() bool { return len(h.fake.CallsFor("reviewer")) == 1 })
	if err := h.tm.Close(); err != nil {
		t.Fatal(err)
	}
	st := h.waitDone(f.stage.ID)
	if st.Outcome != OutcomeInfraLost {
		t.Fatalf("outcome = %q, want %s", st.Outcome, OutcomeInfraLost)
	}
	if interrupted([]model.Stage{st}) {
		t.Fatal("the attempt counts as interrupted, so its work would be given up")
	}
}
