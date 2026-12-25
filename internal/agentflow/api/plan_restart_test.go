package api

import (
	"net/http"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// Requirements that the owner changes and agrees to while the plan is being made count at once: the planner that works
// from the old ones is stopped. Agreeing to the same ones again changes nothing.
func TestRequirementsAgreedWhilePlanningCountAtOnce(t *testing.T) {
	f := newFlow(t, envOpt{})
	f.fake.Script("planner", runner.Step{Block: true}, runner.Step{Reply: planReply})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply})
	f.noWorkers()
	f.ok("PUT", f.base+"/frd", frdBody, http.StatusOK)
	f.ok("POST", f.base+"/frd/approve", nil, http.StatusOK)
	waitFor(t, "the planner to start", func() bool { return len(f.fake.CallsFor("planner")) == 1 })
	f.ok("POST", f.base+"/frd/approve", nil, http.StatusOK)

	f.ok("PUT", f.base+"/frd", strings.Replace(frdBody, `"objective":"o"`, `"objective":"the newer aim"`, 1), http.StatusOK)
	f.ok("POST", f.base+"/frd/approve", nil, http.StatusOK)
	waitFor(t, "a second planner", func() bool { return len(f.fake.CallsFor("planner")) == 2 })
	if p := f.fake.CallsFor("planner")[1].Prompt; !strings.Contains(p, "the newer aim") {
		t.Error("the second planner did not get the new requirements")
	}
	waitFor(t, "the plan to be approved", func() bool {
		ef, err := f.st.GetEffort(t.Context(), f.effort)
		return err == nil && ef.Status != model.EffortPlanning
	})
	if n := len(f.fake.CallsFor("planner")); n != 2 {
		t.Errorf("planners = %d, want the stopped one and the new one", n)
	}
}
