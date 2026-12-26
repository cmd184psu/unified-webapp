package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

const twoBeakerTests = financeTestSource + `
func TestBeakersArePositive(t *testing.T) {
	if beakers() < 1 {
		t.Fatal("no beakers")
	}
}
`

func writeTheFix(t *testing.T, r runner.Request) {
	writeFile(t, filepath.Join(r.Workdir, "commerce.go"), "package finance\nfunc beakers() int { return 1 }\n")
}

// newBeakerRun is a build for a project whose beakers() is wrong. Its plan names two tests: one that shows the
// correction and one that the old code passes too.
func newBeakerRun(t *testing.T, writer string, defs []model.TaskDef) *chainRun {
	t.Helper()
	c := newChainRun(t, []string{"true"}, defs)
	c.eng.regressionFeedback = goTestHere
	writeFile(t, filepath.Join(c.repo, "go.mod"), "module example.com/finance\n\ngo 1.26.2\n")
	writeFile(t, filepath.Join(c.repo, "commerce.go"), "package finance\nfunc beakers() int { return 2 }\n")
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-qm", "finance base")
	c.plannedTests(schema.PlanTest{Requirement: "R1", Task: writer, File: "commerce_test.go", Name: "TestDisorderBeakers"},
		schema.PlanTest{Requirement: "R2", Task: writer, File: "commerce_test.go", Name: "TestBeakersArePositive/one city"})
	return c
}

// toldAboutOldCode checks that the work reviewer of the last task hears of the test that proves nothing, and only of it.
func toldAboutOldCode(t *testing.T, c *chainRun) {
	t.Helper()
	calls := c.fake.CallsFor("reviewer")
	if len(calls) == 0 {
		t.Fatal("no work review")
	}
	prompt := calls[len(calls)-1].Prompt
	if !strings.Contains(prompt, "TestBeakersArePositive also passes on the code as it was") {
		t.Error("the work reviewer does not hear that a test passes without the change")
	}
	if strings.Contains(prompt, "TestDisorderBeakers also passes") {
		t.Error("a test that fails on the old code is reported too")
	}
}

// S9: a test that passes on the old code shows no change. The work reviewer is told which one does.
func TestTheWorkReviewerHearsWhichTestPassesOnTheOldCode(t *testing.T) {
	c := newBeakerRun(t, "T1", []model.TaskDef{{Key: "T1", Phase: "P1", Title: "Fix beakers", Prompt: "Fix beakers.", Acceptance: []string{"R1"},
		FilesTouched: []string{"commerce.go", "commerce_test.go"}}})
	c.fake.Script("worker", runner.Step{Reply: `{"summary":"fixed","files_changed":["commerce.go","commerce_test.go"],"learnings":[]}`,
		Edit: func(r runner.Request) error {
			writeTheFix(t, r)
			writeFile(t, filepath.Join(r.Workdir, "commerce_test.go"), twoBeakerTests)
			return nil
		}})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task to pass", func() bool { return c.taskStatus() == model.StatusPassed })
	toldAboutOldCode(t, c)
}

// A task that only adds a test starts after the change is there. Its tests run on the code from before the build.
func TestATestThatComesAfterTheChangeRunsOnTheCodeBeforeTheBuild(t *testing.T) {
	c := newBeakerRun(t, "T2", []model.TaskDef{
		{Key: "T1", Phase: "P1", Title: "Fix beakers", Prompt: "Fix beakers.", Acceptance: []string{"R1"}, FilesTouched: []string{"commerce.go"}},
		{Key: "T2", Phase: "P1", Title: "Test beakers", Prompt: "Test beakers.", Acceptance: []string{"R1"}, DependsOn: []string{"T1"}, FilesTouched: []string{"commerce_test.go"}},
	})
	c.fake.Script("worker",
		runner.Step{Reply: `{"summary":"fixed","files_changed":["commerce.go"],"learnings":[]}`, Edit: func(r runner.Request) error {
			writeTheFix(t, r)
			return nil
		}},
		runner.Step{Reply: `{"summary":"tested","files_changed":["commerce_test.go"],"learnings":[]}`, Edit: func(r runner.Request) error {
			writeFile(t, filepath.Join(r.Workdir, "commerce_test.go"), twoBeakerTests)
			return nil
		}})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "both work reviews", func() bool { return len(c.fake.CallsFor("reviewer")) >= 2 })
	toldAboutOldCode(t, c)
}
