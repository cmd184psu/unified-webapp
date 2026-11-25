package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestVerificationContractCompilerCorrectsWorkerOwnedProof(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	f.approvedPlan()
	f.fake.Script("compiler",
		runner.Step{Reply: `{"tasks":[{"id":"T001","phase":"P1","title":"Fix beakers","prompt":"Fix commerce.go. Run go test to show the test fails on base and passes on head.","acceptance":["R1: disorder reduces beakers"],"files_touched":["commerce.go","commerce_test.go"]}]}`},
		runner.Step{Reply: `{"tasks":[{"id":"T001","phase":"P1","title":"Fix beakers","prompt":"Fix commerce.go and write a regression in commerce_test.go.","acceptance":["R1: [regression:go] disorder reduces beakers"],"files_touched":["commerce.go","commerce_test.go"]}]}`})
	f.startEngine()
	if err := f.eng.Compile(ctx, "alice", f.effort); err != nil {
		t.Fatal(err)
	}
	f.waitStatus(model.EffortQueueDraft)
	calls := f.fake.CallsFor("compiler")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "runner-owned") {
		t.Fatalf("compiler calls = %d, want correction naming runner-owned evidence", len(calls))
	}
	q, err := f.st.GetQueue(ctx, f.effort)
	if err != nil || len(q.Tasks) != 1 || !strings.Contains(q.Tasks[0].Acceptance[0], "[regression:go]") {
		t.Fatalf("queue did not preserve proof requirement: %+v, %v", q, err)
	}
}
