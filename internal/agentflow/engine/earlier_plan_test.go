package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// A seat reads a prompt of limited length. A plan that goes back to it is a file it opens, not part of the
// prompt.
func TestASeatOpensItsEarlierPlan(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.saveFRD(loanFRD)
	noTest := strings.Replace(loanPlan, `"requirement":"6.1"`, `"requirement":"3.1"`, 1)
	f.fake.Script("planner", runner.Step{Reply: noTest}, runner.Step{Reply: loanPlan})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the second plan", func() bool { return len(f.fake.CallsFor("planner")) == 2 })
	ctx := context.Background()
	stages, err := f.st.ListEffortStages(ctx, f.effort)
	if err != nil || len(stages) < 2 {
		t.Fatalf("stages = %+v, %v", stages, err)
	}
	st := stages[1]
	text, err := f.eng.buildStagePrompt(ctx, st, f.slug, true)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.eng.StageDir(st.ID), earlierPlanFile)
	if strings.Contains(text, "write loans.go") || !strings.Contains(text, file) || !strings.Contains(text, "Requirement 6.1 has no entry") {
		t.Errorf("the prompt must name the plan's file and the fault, and not quote the plan:\n%s", text[strings.Index(text, "## Your earlier plan"):][:600])
	}
	if kept, _ := os.ReadFile(file); !strings.Contains(string(kept), "write loans.go") {
		t.Errorf("the plan in the file = %.200q", kept)
	}
}
