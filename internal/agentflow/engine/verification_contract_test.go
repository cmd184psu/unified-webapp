package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

func TestVerificationContractPreviouslyApprovedWebTaskSkipsGoProof(t *testing.T) {
	const file = "commerce.test.ts"
	c := newChainRun(t, nil, []model.TaskDef{{
		Key: "T001", Phase: "P1", Title: "Cover the web commerce UI",
		Prompt:     "Write commerce.test.ts. The regression fails on base and passes on head.",
		Acceptance: []string{"R7: red/base and green/head evidence"}, FilesTouched: []string{file},
	}})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(req runner.Request) error {
		return os.WriteFile(filepath.Join(req.Workdir, file), []byte("export const expectedBeakers = 1;\n"), 0o644)
	}})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "web task to pass", func() bool { return c.taskStatus() == model.StatusPassed })
	calls := c.fake.CallsFor("worker")
	if len(calls) != 1 || !strings.Contains(calls[0].Prompt, "## Stage ownership (engine contract)") ||
		strings.Contains(calls[0].Prompt, "This task requires runner-owned Go regression evidence") {
		t.Fatalf("web task should get stage ownership without a Go selector, worker calls = %d", len(calls))
	}
	attempt := c.attempts(0)[0]
	stages, err := c.st.ListAttemptStages(context.Background(), attempt.ID)
	if err != nil || len(stages) < 3 || stages[1].Role != "verify" || stages[1].Outcome != OutcomePass ||
		strings.Contains(string(stages[1].Parsed), goRegressionCheck) {
		t.Fatalf("web task should enter review without Go proof, stages = %+v, err = %v", stages, err)
	}
}

func TestVerificationContractMissingSelectorStopsReview(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{{
		Key: "T001", Phase: "P1", Title: "Cover commerce", Prompt: "Write commerce_test.go.",
		Acceptance: []string{"[regression:go] commerce has coverage"}, FilesTouched: []string{"commerce_test.go"},
	}})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(req runner.Request) error {
		return os.WriteFile(filepath.Join(req.Workdir, "commerce_test.go"), []byte("package commerce\n"), 0o644)
	}})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	var result model.Stage
	waitFor(t, "verifier to complete", func() bool {
		attempts := c.attempts(0)
		if len(attempts) == 0 {
			return false
		}
		stages, err := c.st.ListAttemptStages(context.Background(), attempts[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(stages) < 2 || stages[1].State != model.StageDone {
			return false
		}
		result = stages[1]
		return true
	})
	if result.Role != "verify" || result.Outcome != OutcomeRepair || !strings.Contains(string(result.Parsed), "no regression selector") {
		t.Fatalf("expected verifier repair for a missing selector, got %s %s: %s", result.Role, result.Outcome, result.Parsed)
	}
}
