package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

const twoBeakerTests = financeTestSource + `
func TestBeakersArePositive(t *testing.T) {
	if beakers() < 1 {
		t.Fatal("no beakers")
	}
}
`

const beakersSet = "package finance\nfunc beakers() int { return 1 }\n"

func beakerPlan(writer, keeps string) []schema.PlanTest {
	return []schema.PlanTest{{Requirement: "R1", Task: writer, File: "commerce_test.go", Name: "TestDisorderBeakers"},
		{Requirement: "R2", Task: writer, File: "commerce_test.go", Name: "TestBeakersArePositive/one city", Keeps: keeps}}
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
	c.plannedTests(beakerPlan(writer, "")...)
	return c
}

// A task that only adds a test starts after the change is there. Its tests run on the code from before the build.
func TestATestThatComesAfterTheChangeRunsOnTheCodeBeforeTheBuild(t *testing.T) {
	c := newBeakerRun(t, "T2", []model.TaskDef{
		{Key: "T1", Phase: "P1", Title: "Set beakers", Prompt: "Set beakers.", Acceptance: []string{"R1"}, FilesTouched: []string{"commerce.go"}},
		{Key: "T2", Phase: "P1", Title: "Test beakers", Prompt: "Test beakers.", Acceptance: []string{"R1"}, DependsOn: []string{"T1"}, FilesTouched: []string{"commerce_test.go"}},
	})
	c.work(1, writers{"T1": {"commerce.go": beakersSet}}.write)
	c.work(1, writers{"T2": {"commerce_test.go": twoBeakerTests}}.write)
	c.work(1, writers{"T2": {"commerce_test.go": strings.Replace(twoBeakerTests, "beakers() < 1", "beakers() != 1", 1)}}.write)
	c.review(reviewPass, reviewPass)
	c.run()
	c.waitComplete()
	want := []string{"worker pass", "verify repair", "worker pass", "verify pass", "reviewer pass", "merge pass"}
	if got := c.stagesOf("T2"); !slices.Equal(got, want) {
		t.Errorf("T2 went through %v, want %v", got, want)
	}
}
