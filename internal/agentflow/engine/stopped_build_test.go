package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// The owner's Stop holds: a build that AF started from its plan is not started again behind their back.
func TestAStoppedBuildStaysStopped(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply})
	f.plan()
	f.waitRunStarts()
	if err := f.eng.Runs().Stop(ctx, "owner", f.slug); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := f.eng.AdvancePlans(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if state := f.eng.Runs().State(f.slug); state != model.RunStopped {
		t.Fatalf("the build is %s, want it stopped until the owner starts it", state)
	}
}
