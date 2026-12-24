package engine

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// The owner may press "Try again" while AF is about to hold the same task. The owner's word counts.
func TestATaskTriedAgainIsNotHeldForItsOldTry(t *testing.T) {
	c := haltedRun(t, chainDefs()[:1])
	tries := c.attempts(0)
	effort, err := c.st.GetEffort(t.Context(), c.effort)
	if err != nil {
		t.Fatal(err)
	}
	old := &judgment{eff: effort, task: c.tasks[0], last: tries[len(tries)-1]}
	if err := c.eng.Retry(t.Context(), "alice", c.tasks[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.hold(t.Context(), old, "no planner"); err != nil {
		t.Fatal(err)
	}
	if reason := c.task0().WaitingReason; reason != "" || c.taskStatus() != model.StatusReady {
		t.Fatalf("after the owner tried it again the task is %s: %q", c.taskStatus(), reason)
	}
}
