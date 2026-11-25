package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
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

func TestVerificationContractCompilerPreservesApprovedProof(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	f.approvedPlan()
	plan := strings.Replace(planReply, `"tasks_description":"t"`, `"tasks_description":"Write the beaker regression. It fails on base and passes on head."`, 1)
	doc, err := f.st.SaveDoc(ctx, "t", f.effort, model.DocPlan, []byte(plan))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.ApproveDoc(ctx, "alice", f.effort, model.DocPlan, doc.Revision); err != nil {
		t.Fatal(err)
	}
	const ordinary = `{"tasks":[{"id":"T001","phase":"P1","title":"Fix beakers","prompt":"Fix commerce.go and write a regression in commerce_test.go.","acceptance":["R1: disorder reduces beakers"],"files_touched":["commerce.go","commerce_test.go"]}]}`
	f.fake.Script("compiler", runner.Step{Reply: ordinary}, runner.Step{Reply: strings.Replace(ordinary, "R1: ", "R1: [regression:go] ", 1)})
	f.startEngine()
	if err := f.eng.Compile(ctx, "alice", f.effort); err != nil {
		t.Fatal(err)
	}
	f.waitStatus(model.EffortQueueDraft)
	calls := f.fake.CallsFor("compiler")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "phase P1 requires runner-owned") {
		t.Fatalf("compiler calls = %d, want a correction preserving approved proof", len(calls))
	}
}

func TestVerificationContractCompilerAcceptsNonGoLegacyEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		mixed      bool
	}{
		{"C sharp", "CommerceTests.cs", false},
		{"Python", "test_commerce.py", false},
		{"web", "commerce.test.ts", false},
		{"mixed phase", "commerce.test.ts", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f := newPlanFix(t, false)
			f.standardPool()
			f.approvedPlan()
			const paired = "The named non-Go regression fails on base and passes on head."
			plan := strings.Replace(planReply, `"tasks_description":"t"`, `"tasks_description":"`+paired+`"`, 1)
			plan = strings.TrimSuffix(plan, "}") + `,"test_plan":["` + paired + `"]}`
			doc, err := f.st.SaveDoc(ctx, "t", f.effort, model.DocPlan, []byte(plan))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.st.ApproveDoc(ctx, "alice", f.effort, model.DocPlan, doc.Revision); err != nil {
				t.Fatal(err)
			}
			frd := `{"id":"FRD-T","title":"Commerce","objective":"Guard regressions","requirements":[{"id":"R1","description":"` + paired +
				`"},{"id":"R2","description":"Go helper has coverage"}],"acceptance_criteria":[{"id":"AC1","criterion":"` + paired + `"}]}`
			if _, err := f.st.SaveDoc(ctx, "t", f.effort, model.DocFRD, []byte(frd)); err != nil {
				t.Fatal(err)
			}
			tasks := []schema.CompileTask{{
				ID: "T001", Phase: "P1", Title: "Write the regression", Prompt: "Write the test in " + tc.file + ". " + paired,
				Acceptance: []string{"R1: " + paired, "AC1: " + paired}, FilesTouched: []string{tc.file},
			}}
			if tc.mixed {
				tasks = append(tasks, schema.CompileTask{
					ID: "T002", Phase: "P1", Title: "Cover the Go helper", Prompt: "Add a test in helper_test.go.",
					Acceptance: []string{"R2: helper is covered"}, FilesTouched: []string{"helper_test.go"},
				})
			}
			reply, err := json.Marshal(schema.CompileOut{Tasks: tasks})
			if err != nil {
				t.Fatal(err)
			}
			f.fake.Script("compiler", runner.Step{Reply: string(reply)})
			f.startEngine()
			if err := f.eng.Compile(ctx, "alice", f.effort); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "compiler to finish", func() bool {
				return f.status() == model.EffortQueueDraft || len(f.fake.CallsFor("compiler")) > 1
			})
			q, err := f.st.GetQueue(ctx, f.effort)
			if err != nil || len(f.fake.CallsFor("compiler")) != 1 || len(q.Tasks) != len(tasks) || q.Tasks[0].Acceptance[0] != tasks[0].Acceptance[0] {
				t.Fatalf("want the unqualified criterion in the first queue draft, got %+v, %v", q, err)
			}
		})
	}
}
