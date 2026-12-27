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

// plannedTests saves a plan for the chain's effort that names these tests.
func (c *chainRun) plannedTests(tests ...schema.PlanTest) {
	c.t.Helper()
	b, err := json.Marshal(planDoc{PlanOut: schema.PlanOut{Tasks: []schema.PlanTask{{ID: "T1"}}, Tests: tests}, Round: 1})
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.st.SaveDoc(context.Background(), "t", c.effort, model.DocPlan, b); err != nil {
		c.t.Fatal(err)
	}
}

func writeLoanTest(_ *testing.T, r runner.Request) error {
	return os.WriteFile(filepath.Join(r.Workdir, "loan_test.txt"), []byte("test: a loan ends after 7 days\n"), 0o644)
}

func loanTask() []model.TaskDef {
	defs := chainDefs()[:1]
	defs[0].FilesTouched = []string{"T1.txt", "loan_test.txt"}
	return defs
}

// F12: a task is not done while a test its plan names has not been written, and the next try is told which.
func TestAPlannedTestThatIsMissingSendsTheWorkBack(t *testing.T) {
	c := newChainRun(t, nil, loanTask())
	c.plannedTests(schema.PlanTest{Requirement: "3.1", Task: "T1", File: "loan_test.txt", Name: "a loan ends after 7 days"},
		schema.PlanTest{Requirement: "9.9", Task: "T2", File: "other_test.txt", Name: "someone else's test"},
		schema.PlanTest{Requirement: "11.1", Task: "T1", CannotTest: "it is about taste"})
	c.script(1, reviewPass, nil)
	c.script(1, reviewPass, writeLoanTest)
	c.run()
	c.waitComplete()
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "a loan ends after 7 days") || strings.Contains(calls[1].Prompt, "someone else's test") {
		t.Fatalf("worker calls = %d, want a second one that names the missing test", len(calls))
	}
}

// F12: a planned test that is still missing when every task is done becomes a task, and no model is asked
// to find that out.
func TestAPlannedTestMissingAtTheEndBecomesATask(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	c.plannedTests(schema.PlanTest{Requirement: "R1", Task: "T7", File: "loan_test.txt", Name: "a loan ends after 7 days", Shows: "Seven days."})
	c.script(1, reviewPass, nil)
	c.script(1, reviewPass, writeLoanTest)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK})
	c.run()
	c.waitComplete()
	tasks, _ := c.st.ListTasks(context.Background(), c.effort)
	if len(tasks) != 2 || !strings.Contains(tasks[1].Prompt, "a loan ends after 7 days") || !strings.Contains(strings.Join(tasks[1].FilesTouched, " "), "loan_test.txt") {
		t.Fatalf("tasks = %+v, want one that writes the missing test", tasks)
	}
	if n := acceptStages(c); n != 1 {
		t.Errorf("final checks by a model = %d, want 1, after the test was written", n)
	}
}

// F12, R14: until the final check is code, it is the plan reviewer's job and not the work reviewer's.
func TestThePlanReviewerDoesTheFinalCheck(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("cloud", 1, false, false, "judge")
	c.candidates("global", "", rolePlanReviewer, "cloud/judge")
	c.frd()
	c.script(1, reviewPass, nil)
	c.fake.Script(rolePlanReviewer, runner.Step{Reply: acceptOK})
	c.run()
	c.waitComplete()
	if n := acceptStages(c); n != 1 || len(c.fake.CallsFor(rolePlanReviewer)) != 1 {
		t.Errorf("final checks = %d, calls to the plan reviewer = %d, want 1 and 1", n, len(c.fake.CallsFor(rolePlanReviewer)))
	}
}

// A plan may name a test together with its file. The file's name is not part of what the test is called.
func TestAPlannedNameWithoutItsFile(t *testing.T) {
	const file = "scripts/popup.test.js"
	for planned, want := range map[string]string{
		"keeps both":                        "keeps both",
		"popup.test.js: keeps both":         "keeps both",
		"scripts/popup.test.js::keeps both": "keeps both",
		"scripts/popup.test.js > keeps/one": "keeps/one",
		"popup.test.js":                     "popup.test.js",
		"other.test.js: keeps both":         "other.test.js: keeps both",
		"popup.test.jsx opens":              "popup.test.jsx opens",
	} {
		if got := nameWithoutFile(planned, file); got != want {
			t.Errorf("%q is called %q, want %q", planned, got, want)
		}
	}
}

// A script that is one test goes by the name of its file, and does not have to say its own name.
func TestAScriptIsATestByTheNameOfItsFile(t *testing.T) {
	const file = "scripts/test-click.js"
	for name, c := range map[string]struct {
		text  string
		holds bool
	}{
		file:            {"assert.ok(click())\n", true},
		"test-click.js": {"", false},
		"clicks twice":  {"assert.ok(click())\n", false},
	} {
		if got := holdsTest(c.text, schema.PlanTest{File: file, Name: name}); got != c.holds {
			t.Errorf("%q in %q: %v", name, c.text, got)
		}
	}
}

func TestAPlannedFileWithoutItsFolderIsFoundAmongTheTaskFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "b", "x_test.go"), []byte("func TestThere(t *testing.T) {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []schema.PlanTest{{File: "x_test.go", Name: "TestThere"}, {File: "x_test.go", Name: "TestNotThere"}}
	missing, err := missingTests(dir, tests, []string{"a/b/x_test.go", "x_test.go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0].Name != "TestNotThere" {
		t.Fatalf("missing = %+v", missing)
	}
}
